package suggest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	appsv1 "k8s.io/api/apps/v1"

	"github.com/fahrimert/kube-verdict-2/internal/candidate"
	"github.com/fahrimert/kube-verdict-2/internal/verify"
)

const (
	DefaultAttempts = 3
	MaxAttempts     = 5

	answerTimeout = 2 * time.Minute
)

// Status is how a search for a patch ended.
type Status string

const (
	// PatchFound means that one proposal got the verdict PASS.
	PatchFound Status = "PATCH_FOUND"
	// NoPatch means that no proposal passed.
	NoPatch Status = "NO_PATCH"
	// Stopped means that the search ended for a reason that says nothing about
	// the proposals.
	Stopped Status = "INCONCLUSIVE"
)

// Outcome is the record of one search.
type Outcome struct {
	Status      Status    `json:"status"`
	Reason      string    `json:"reason"`
	MaxAttempts int       `json:"maxAttempts"`
	Attempts    []Attempt `json:"attempts"`
	// Patch is the proposal that passed. It is never applied anywhere.
	Patch string `json:"patch,omitempty"`
}

// Loop asks for a patch, has it tried, and asks again with the evidence.
type Loop struct {
	Provider Provider
	// Target is the policy to satisfy.
	Target      string
	MaxAttempts int
	// Try runs a candidate in the test cluster and judges it.
	Try func(ctx context.Context, number int, c verify.Candidate) verify.CandidateResult
	// Save stores what was sent to the model, so that people can check it.
	Save func(name string, data []byte) error
	Log  io.Writer
}

// Run searches until a candidate passes or the attempts are used up. Only a
// verdict of Try can lead to PatchFound; nothing the model says can.
func (l Loop) Run(ctx context.Context, baseline *appsv1.Deployment, base verify.CaseResult) *Outcome {
	out := &Outcome{MaxAttempts: l.MaxAttempts}
	end := func(status Status, format string, args ...any) *Outcome {
		out.Status, out.Reason = status, fmt.Sprintf(format, args...)
		return out
	}
	if problem := verify.BaselineProblem(base.Observation); problem != "" {
		return end(Stopped, "baseline is not usable, so no model was asked: %s", problem)
	}
	message := ""
	for _, finding := range base.Details.Violations {
		if finding.Policy == l.Target {
			message = finding.Message
		}
	}

	for number := 1; number <= l.MaxAttempts; number++ {
		l.logf("asking for proposal %d of at most %d", number, l.MaxAttempts)
		request, err := NewRequest(baseline, l.Target, message, out.Attempts)
		if err != nil {
			return end(Stopped, "%v", err)
		}
		sent, err := request.text()
		if err != nil {
			return end(Stopped, "%v", err)
		}
		if err := l.Save(fmt.Sprintf("request-%d.txt", number), sent); err != nil {
			return end(Stopped, "store the request: %v", err)
		}
		reply, err := l.ask(ctx, request)
		if err != nil {
			return end(Stopped, "no answer from the model: %v", err)
		}
		proposal, err := Parse(reply.Text)
		if err != nil {
			return end(Stopped, "%v", err)
		}
		attempt := Attempt{
			Proposal: proposal, Model: reply.Model, RequestSHA256: fmt.Sprintf("%x", sha256.Sum256(sent)),
			InputTokens: reply.InputTokens, OutputTokens: reply.OutputTokens,
		}
		if !proposal.CanFix {
			out.Attempts = append(out.Attempts, attempt)
			return end(NoPatch, "the model sees no solution")
		}

		built, err := l.build(baseline, &attempt, out.Attempts)
		if err != nil {
			attempt.Rejected = err.Error()
			l.logf("proposal %d was not run: %v", number, err)
			out.Attempts = append(out.Attempts, attempt)
			continue
		}
		attempt.Candidate = fmt.Sprintf("attempt-%d", number)
		result := l.Try(ctx, number, verify.Candidate{Name: attempt.Candidate, Deployment: built.Deployment})
		attempt.Result = &result
		out.Attempts = append(out.Attempts, attempt)
		l.logf("proposal %d: %s: %s", number, result.Verdict, result.Reason)
		switch result.Verdict {
		case verify.Pass:
			out.Patch = attempt.Patch
			return end(PatchFound, "proposal %d passed", number)
		case verify.Fail:
		default:
			// A problem of the test is not the patch's fault, so the model must
			// not be told that its patch failed.
			return end(Stopped, "proposal %d has no conclusion: %s", number, result.Reason)
		}
	}
	return end(NoPatch, "none of %d proposals passed", l.MaxAttempts)
}

func (l Loop) ask(ctx context.Context, request Request) (Reply, error) {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	return l.Provider.Suggest(ctx, request)
}

// build returns why a proposal is not run, as an error that the model is shown.
func (l Loop) build(baseline *appsv1.Deployment, attempt *Attempt, earlier []Attempt) (*candidate.Candidate, error) {
	patch, err := attempt.Proposal.Patch(baseline)
	if err != nil {
		return nil, err
	}
	attempt.Patch = string(patch)
	for i, other := range earlier {
		if other.Patch == attempt.Patch {
			return nil, fmt.Errorf("the same as proposal %d", i+1)
		}
	}
	built, err := candidate.Build(baseline, patch, l.Target)
	if err == nil {
		return built, nil
	}
	// The allowlist names fields. The model needs to know which directory.
	for _, container := range attempt.Proposal.Containers {
		for _, dir := range container.WritableDirs {
			err = errors.Join(err, candidate.WritablePath(dir))
		}
	}
	return nil, err
}

func (l Loop) logf(format string, args ...any) {
	_, _ = fmt.Fprintf(l.Log, format+"\n", args...)
}

// text is the whole request in a form that people can read.
func (r Request) text() ([]byte, error) {
	schema, err := json.MarshalIndent(r.Schema, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode the schema: %w", err)
	}
	var b bytes.Buffer
	_, _ = fmt.Fprintf(&b, "=== instructions ===\n%s\n\n=== data ===\n%s\n\n=== schema of the answer ===\n%s\n", r.Instructions, r.Data, schema)
	return b.Bytes(), nil
}
