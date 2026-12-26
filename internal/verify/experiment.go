package verify

import (
	"context"
	"fmt"
	"io"
	"slices"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/fahrimert/kube-verdict-2/internal/policy"
)

const namespacePrefix = "kube-verdict-2-"

// Experiment tries workloads one after another in a test cluster. It must only
// ever be given a client for a cluster that was created for this purpose.
type Experiment struct {
	Client kubernetes.Interface
	// Owner identifies the run. It is stored on every namespace, and a
	// namespace that carries another owner is never used.
	Owner string
	// Service exposes the workload to the smoke test.
	Service *corev1.Service
	// Smoke asks the application in a namespace to do real work.
	Smoke func(ctx context.Context, namespace string) SmokeResult
	// Target names the policy that the candidates are meant to satisfy. If it is
	// empty, the built-in check for readOnlyRootFilesystem is the target and no
	// policy is evaluated.
	Target string
	// Policies is needed with Target.
	Policies Policies
	// CaseTimeout limits one case, from creating it to the smoke test.
	CaseTimeout time.Duration
	// PollInterval is the pause between two looks at the Pod.
	PollInterval time.Duration
	// Log receives short progress messages.
	Log io.Writer
}

// Policies judges live Pods.
type Policies struct {
	// Set names the tool and the policies that Evaluate uses.
	Set string
	// Evaluate returns one finding for every policy.
	Evaluate func(ctx context.Context, pod *corev1.Pod) ([]policy.Finding, error)
}

// Candidate is a patched workload to compare with the baseline.
type Candidate struct {
	Name       string
	Deployment *appsv1.Deployment
}

// Case is one workload to try in a namespace of its own.
type Case struct {
	Name       string
	Namespace  string
	Deployment *appsv1.Deployment
}

// CaseResult is everything recorded about one case. It is also the only state
// of an unfinished case, so it can be stored between two calls of Step.
type CaseResult struct {
	Name      string    `json:"name"`
	Namespace string    `json:"namespace"`
	StartedAt time.Time `json:"startedAt"`
	// ReadyAt is when the Pod was first seen ready.
	ReadyAt    time.Time `json:"readyAt,omitzero"`
	FinishedAt time.Time `json:"finishedAt,omitzero"`
	// PolicySet names the policies behind the observation. It is empty as long
	// as none were evaluated.
	PolicySet   string      `json:"policySet,omitempty"`
	Observation Observation `json:"observation"`
	Details     Details     `json:"details"`
}

// PolicyResult describes for people what a policy said about the case.
func (r CaseResult) PolicyResult(name string) string {
	switch {
	case r.PolicySet == "":
		return "not checked"
	case slices.Contains(r.Observation.Violations, name):
		return "violated"
	}
	return "passed"
}

// CandidateResult is a candidate's verdict with the evidence for it. Case is
// nil if the candidate was not run.
type CandidateResult struct {
	Name string `json:"name"`
	Decision
	Case *CaseResult `json:"case,omitempty"`
}

// Run tries the baseline first and the candidates only if it is usable. It
// blocks until all cases are finished or ctx ends.
func (e Experiment) Run(ctx context.Context, baseline *appsv1.Deployment, candidates []Candidate) (CaseResult, []CandidateResult) {
	base := e.RunBaseline(ctx, baseline)
	problem := BaselineProblem(base.Observation)
	if problem != "" {
		e.logf("baseline is not usable, skipping the candidates: %s", problem)
	}

	var results []CandidateResult
	for i, candidate := range candidates {
		if problem != "" {
			results = append(results, CandidateResult{Name: candidate.Name, Decision: Decide(base.Observation, Observation{})})
			continue
		}
		results = append(results, e.RunCandidate(ctx, base, i+1, candidate))
	}
	return base, results
}

// RunBaseline tries the unpatched workload.
func (e Experiment) RunBaseline(ctx context.Context, baseline *appsv1.Deployment) CaseResult {
	e.logf("running baseline")
	return e.runCase(ctx, Case{"baseline", namespacePrefix + "baseline", baseline})
}

// RunCandidate tries one candidate and judges it against the finished baseline.
// The number must be new for every candidate, because it names the namespace.
func (e Experiment) RunCandidate(ctx context.Context, base CaseResult, number int, candidate Candidate) CandidateResult {
	e.logf("running %s", candidate.Name)
	return Judge(base, e.runCase(ctx, Case{candidate.Name, fmt.Sprintf("%scandidate-%d", namespacePrefix, number), candidate.Deployment}))
}

// Judge compares a finished candidate with its finished baseline.
func Judge(baseline, candidate CaseResult) CandidateResult {
	if !sameImages(baseline.Details.Pod, candidate.Details.Pod) {
		candidate.Observation.InfraError = "the candidate ran a different image than the baseline"
	}
	// This happens if the operator is updated between the two.
	if candidate.PolicySet != "" && candidate.PolicySet != baseline.PolicySet {
		candidate.Observation.InfraError = "the candidate was judged by other policies than the baseline"
	}
	return CandidateResult{
		Name:     candidate.Name,
		Decision: Decide(baseline.Observation, candidate.Observation),
		Case:     &candidate,
	}
}

func (e Experiment) logf(format string, args ...any) {
	_, _ = fmt.Fprintf(e.Log, format+"\n", args...)
}

func (e Experiment) runCase(ctx context.Context, c Case) CaseResult {
	var result CaseResult
	for !e.Step(ctx, c, &result) {
		select {
		case <-ctx.Done():
		case <-time.After(e.PollInterval):
		}
		if ctx.Err() != nil {
			break
		}
	}
	if ctx.Err() != nil {
		result.Observation.InfraError = "the run was interrupted"
		result.FinishedAt = time.Now().UTC()
	}
	return result
}
