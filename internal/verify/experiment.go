package verify

import (
	"context"
	"fmt"
	"io"
	"slices"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const namespacePrefix = "kube-verdict-2-"

// Experiment tries workloads one after another in a test cluster. It must only
// ever be given a client for a cluster that was created for this purpose.
type Experiment struct {
	Client kubernetes.Interface
	// Service exposes the workload to the smoke test.
	Service *corev1.Service
	// Smoke asks the application in a namespace to do real work.
	Smoke func(ctx context.Context, namespace string) SmokeResult
	// CaseTimeout limits one case, from creating it to the smoke test.
	CaseTimeout time.Duration
	// PollInterval is the pause between two looks at the Pod.
	PollInterval time.Duration
	// Log receives short progress messages.
	Log io.Writer
}

// Candidate is a patched workload to compare with the baseline.
type Candidate struct {
	Name       string
	Deployment *appsv1.Deployment
}

// CaseResult is everything recorded about one case.
type CaseResult struct {
	Name        string      `json:"name"`
	Namespace   string      `json:"namespace"`
	StartedAt   time.Time   `json:"startedAt"`
	FinishedAt  time.Time   `json:"finishedAt"`
	Observation Observation `json:"observation"`
	Details     Details     `json:"details"`
}

// CandidateResult is a candidate's verdict with the evidence for it. Case is
// nil if the candidate was not run.
type CandidateResult struct {
	Name string `json:"name"`
	Decision
	Case *CaseResult `json:"case,omitempty"`
}

// Run tries the baseline first and the candidates only if it is usable.
func (e Experiment) Run(ctx context.Context, baseline *appsv1.Deployment, candidates []Candidate) (CaseResult, []CandidateResult) {
	e.logf("running baseline")
	base := e.runCase(ctx, "baseline", "baseline", baseline)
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
		e.logf("running %s", candidate.Name)
		result := e.runCase(ctx, candidate.Name, fmt.Sprintf("candidate-%d", i+1), candidate.Deployment)
		if !sameImages(base.Details.Pod, result.Details.Pod) {
			result.Observation.InfraError = "the candidate ran a different image than the baseline"
		}
		results = append(results, CandidateResult{
			Name:     candidate.Name,
			Decision: Decide(base.Observation, result.Observation),
			Case:     &result,
		})
	}
	return base, results
}

func (e Experiment) logf(format string, args ...any) {
	_, _ = fmt.Fprintf(e.Log, format+"\n", args...)
}

func (e Experiment) runCase(ctx context.Context, name, namespaceSuffix string, deployment *appsv1.Deployment) CaseResult {
	result := CaseResult{Name: name, Namespace: namespacePrefix + namespaceSuffix, StartedAt: time.Now().UTC()}
	caseCtx, cancel := context.WithTimeout(ctx, e.CaseTimeout)
	defer cancel()

	e.observeCase(caseCtx, &result, deployment)
	if ctx.Err() != nil {
		result.Observation.InfraError = "the run was interrupted"
	} else {
		// Evidence matters most when the case ran out of time, so collecting it
		// does not share the case timeout.
		e.collect(ctx, &result)
	}
	result.FinishedAt = time.Now().UTC()
	return result
}

func (e Experiment) observeCase(ctx context.Context, result *CaseResult, deployment *appsv1.Deployment) {
	if err := e.deploy(ctx, result.Namespace, deployment); err != nil {
		result.Observation.InfraError = err.Error()
		return
	}
	intended := deployment.Spec.Template.Spec
	pod, problem := e.waitForPod(ctx, result.Namespace, deployment)
	record(result, intended, pod)
	if problem != "" {
		result.Observation.InfraError = problem
		return
	}
	if result.Observation.Ready != Passed || result.Observation.ExitCode != 0 {
		return
	}

	smoke := e.smoke(ctx, result.Namespace)
	// Look again: the application may have crashed while it was answering.
	pod, err := e.latestPod(ctx, result.Namespace, deployment)
	if err != nil || pod == nil {
		result.Observation.InfraError = fmt.Sprintf("read the Pod after the smoke test: %v", err)
		return
	}
	record(result, intended, pod)
	result.Observation.Smoke, result.Details.Smoke = smoke.Result, smoke.Detail
}

// deploy creates an isolated namespace with the workload in it.
func (e Experiment) deploy(ctx context.Context, namespace string, deployment *appsv1.Deployment) error {
	_, err := e.Client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: namespace, Labels: map[string]string{
			"app.kubernetes.io/part-of":          "kube-verdict-2",
			"pod-security.kubernetes.io/enforce": "restricted",
		}},
	}, metav1.CreateOptions{})
	if err != nil {
		return fmt.Errorf("create namespace: %w", err)
	}
	if err := e.disableTokens(ctx, namespace); err != nil {
		return err
	}
	_, err = e.Client.NetworkingV1().NetworkPolicies(namespace).Create(ctx, &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "deny-egress"},
		Spec:       networkingv1.NetworkPolicySpec{PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress}},
	}, metav1.CreateOptions{})
	if err != nil {
		return fmt.Errorf("create network policy: %w", err)
	}

	service := e.Service.DeepCopy()
	service.Namespace = namespace
	if _, err := e.Client.CoreV1().Services(namespace).Create(ctx, service, metav1.CreateOptions{}); err != nil {
		return fmt.Errorf("create service: %w", err)
	}
	workload := deployment.DeepCopy()
	workload.Namespace = namespace
	if _, err := e.Client.AppsV1().Deployments(namespace).Create(ctx, workload, metav1.CreateOptions{}); err != nil {
		return fmt.Errorf("create deployment: %w", err)
	}
	return nil
}

// disableTokens stops Pods from getting API credentials by default. Kubernetes
// creates the default service account at about the same time, so either side
// may be first.
func (e Experiment) disableTokens(ctx context.Context, namespace string) error {
	off := false
	accounts := e.Client.CoreV1().ServiceAccounts(namespace)
	_, err := accounts.Create(ctx, &corev1.ServiceAccount{
		ObjectMeta:                   metav1.ObjectMeta{Name: "default"},
		AutomountServiceAccountToken: &off,
	}, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		_, err = accounts.Patch(ctx, "default", "application/merge-patch+json", []byte(`{"automountServiceAccountToken":false}`), metav1.PatchOptions{})
	}
	if err != nil {
		return fmt.Errorf("disable service account tokens: %w", err)
	}
	return nil
}

// waitForPod watches the workload until its Pod is ready, has crashed, or
// cannot start, or until time runs out. The string describes a problem outside
// the application, if there was one.
func (e Experiment) waitForPod(ctx context.Context, namespace string, deployment *appsv1.Deployment) (*corev1.Pod, string) {
	var last *corev1.Pod
	var lastErr error
	for {
		pod, err := e.latestPod(ctx, namespace, deployment)
		if ctx.Err() == nil {
			lastErr = err
		}
		if pod != nil {
			last = pod
			if reason := waitingReason(pod); slices.Contains(hopelessReasons, reason) {
				return pod, "container cannot start: " + reason
			}
			if isReady(pod) || exitCode(pod) != 0 {
				return pod, ""
			}
		}
		select {
		case <-ctx.Done():
			return last, e.timeoutProblem(ctx, namespace, deployment.Name, last, lastErr)
		case <-time.After(e.PollInterval):
		}
	}
}

// timeoutProblem looks for a cause outside the application. An empty result
// means that none was found, not that the application is to blame.
func (e Experiment) timeoutProblem(ctx context.Context, namespace, deployment string, pod *corev1.Pod, err error) string {
	switch {
	case err != nil:
		return fmt.Sprintf("read the Pod: %v", err)
	case pod == nil:
		return "no Pod was created" + e.replicaFailure(ctx, namespace, deployment)
	case pod.Status.Reason != "":
		return fmt.Sprintf("the Pod was stopped by the cluster: %s", pod.Status.Reason)
	case unschedulable(pod) != "":
		return "the Pod was not scheduled: " + unschedulable(pod)
	case waitingReason(pod) != "" && waitingReason(pod) != "CrashLoopBackOff":
		return "container cannot start: " + waitingReason(pod)
	}
	return ""
}

// replicaFailure explains why no Pod exists, for example because the workload
// violates the namespace's Pod Security level.
func (e Experiment) replicaFailure(ctx context.Context, namespace, name string) string {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), collectTimeout)
	defer cancel()
	deployment, err := e.Client.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return ""
	}
	for _, condition := range deployment.Status.Conditions {
		if condition.Type == appsv1.DeploymentReplicaFailure && condition.Status == corev1.ConditionTrue {
			return ": " + condition.Message
		}
	}
	return ""
}

func (e Experiment) latestPod(ctx context.Context, namespace string, deployment *appsv1.Deployment) (*corev1.Pod, error) {
	pods, err := e.Client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: metav1.FormatLabelSelector(deployment.Spec.Selector),
	})
	if err != nil {
		return nil, err
	}
	var latest *corev1.Pod
	for i := range pods.Items {
		if pod := &pods.Items[i]; latest == nil || latest.CreationTimestamp.Before(&pod.CreationTimestamp) {
			latest = pod
		}
	}
	return latest, nil
}

// smoke repeats the test only while there is no answer, for example because
// the Service does not route to the new Pod yet. A wrong answer is final.
func (e Experiment) smoke(ctx context.Context, namespace string) SmokeResult {
	ctx, cancel := context.WithTimeout(ctx, smokeTimeout)
	defer cancel()
	for {
		result := e.Smoke(ctx, namespace)
		if result.Result != Unknown {
			return result
		}
		select {
		case <-ctx.Done():
			return result
		case <-time.After(e.PollInterval):
		}
	}
}
