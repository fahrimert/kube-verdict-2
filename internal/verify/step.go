package verify

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// stepTimeout keeps a hanging API server from blocking the caller.
const stepTimeout = 20 * time.Second

// Step moves a case forward as far as it can without waiting, and reports
// whether the case is finished. If it is not, call it again after a pause with
// the same result.
//
// All progress is in the result and in the test cluster. A caller that stores
// the result can therefore continue after a restart, without starting the case
// a second time.
func (e Experiment) Step(ctx context.Context, c Case, result *CaseResult) bool {
	if !result.FinishedAt.IsZero() {
		return true
	}
	if result.StartedAt.IsZero() {
		*result = CaseResult{Name: c.Name, Namespace: c.Namespace, StartedAt: time.Now().UTC()}
	}
	pod, done := e.advance(ctx, c, result)
	if !done {
		return false
	}
	if e.Target != "" && pod != nil && result.Observation.InfraError == "" && !e.checkPolicies(ctx, result, pod) {
		return false
	}
	e.collect(ctx, result)
	result.FinishedAt = time.Now().UTC()
	return true
}

// advance reports whether nothing is left to wait for, and returns the Pod that
// the observation is about. It is nil if there is none.
func (e Experiment) advance(ctx context.Context, c Case, result *CaseResult) (*corev1.Pod, bool) {
	ctx, cancel := context.WithTimeout(ctx, stepTimeout)
	defer cancel()
	expired := time.Since(result.StartedAt) >= e.CaseTimeout
	observation := &result.Observation

	pod, err := e.look(ctx, c, result)
	if err != nil {
		// Most API errors pass, so they only count once time is up.
		if !expired && !isPermanent(err) {
			return nil, false
		}
		observation.InfraError = err.Error()
		return nil, true
	}
	if pod != nil {
		if reason := waitingReason(pod); slices.Contains(hopelessReasons, reason) {
			observation.InfraError = "container cannot start: " + reason
			return pod, true
		}
		if observation.ExitCode != 0 || observation.Refused != "" {
			return pod, true
		}
		if observation.Ready == Passed {
			latest, final := e.trySmoke(ctx, c, result)
			if latest != nil {
				pod = latest
			}
			return pod, final || expired
		}
	}
	if !expired {
		return pod, false
	}
	observation.InfraError = e.timeoutProblem(ctx, c, pod)
	return pod, true
}

// checkPolicies records which policies the live Pod violates. All cases of an
// experiment are asked the same questions, so their answers can be compared. It
// returns false, and records nothing, if the caller was stopped meanwhile.
func (e Experiment) checkPolicies(ctx context.Context, result *CaseResult, pod *corev1.Pod) bool {
	observation := &result.Observation
	findings, err := e.Policies.Evaluate(ctx, pod)
	if ctx.Err() != nil {
		return false
	}
	if err != nil {
		observation.InfraError = "policy check: " + err.Error()
		return true
	}
	result.PolicySet = e.Policies.Set
	for _, finding := range findings {
		if finding.Policy == e.Target {
			observation.Security = passedIf(!finding.Violated)
		}
		if finding.Violated {
			observation.Violations = append(observation.Violations, finding.Policy)
			result.Details.Violations = append(result.Details.Violations, finding)
		}
	}
	if observation.Security == Unknown {
		observation.InfraError = "policy check: no result for " + e.Target
	}
	return true
}

// look makes sure the workload is deployed and records what its Pod shows. The
// Pod is nil if there is none yet.
func (e Experiment) look(ctx context.Context, c Case, result *CaseResult) (*corev1.Pod, error) {
	if err := e.deploy(ctx, c, result.Details.Pod != nil); err != nil {
		return nil, err
	}
	pod, err := e.latestPod(ctx, c)
	if err != nil {
		return nil, fmt.Errorf("read the Pod: %w", err)
	}
	e.record(result, c.Deployment.Spec.Template.Spec, pod)
	return pod, nil
}

// trySmoke runs the smoke test once and reports whether the result is final. A
// wrong answer is final. No answer is not, until smokeTimeout has passed. It
// returns the Pod as it was after the test, or nil if it could not be read.
func (e Experiment) trySmoke(ctx context.Context, c Case, result *CaseResult) (*corev1.Pod, bool) {
	if result.ReadyAt.IsZero() {
		result.ReadyAt = time.Now().UTC()
	}
	smokeCtx, cancel := context.WithTimeout(ctx, smokeAttemptTimeout)
	defer cancel()
	smoke := e.Smoke(smokeCtx, c.Namespace)

	// Look again: the application may have crashed while it was answering.
	pod, err := e.latestPod(ctx, c)
	if err != nil {
		return nil, false
	}
	if pod == nil {
		result.Observation.InfraError = "the Pod disappeared during the smoke test"
		return nil, true
	}
	e.record(result, c.Deployment.Spec.Template.Spec, pod)
	result.Observation.Smoke, result.Details.Smoke = smoke.Result, smoke.Detail
	return pod, smoke.Result != Unknown || result.Observation.ExitCode != 0 || time.Since(result.ReadyAt) >= smokeTimeout
}

// isPermanent reports errors that trying again cannot fix.
func isPermanent(err error) bool {
	return errors.Is(err, errForeign) || errors.Is(err, errGone) ||
		apierrors.IsInvalid(err) || apierrors.IsBadRequest(err) ||
		apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err)
}

// timeoutProblem looks for a cause outside the application. An empty result
// means that none was found, not that the application is to blame.
func (e Experiment) timeoutProblem(ctx context.Context, c Case, pod *corev1.Pod) string {
	switch {
	case pod == nil:
		return "no Pod was created" + e.replicaFailure(ctx, c)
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
func (e Experiment) replicaFailure(ctx context.Context, c Case) string {
	deployment, err := e.Client.AppsV1().Deployments(c.Namespace).Get(ctx, c.Deployment.Name, metav1.GetOptions{})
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

func (e Experiment) latestPod(ctx context.Context, c Case) (*corev1.Pod, error) {
	pods, err := e.Client.CoreV1().Pods(c.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: metav1.FormatLabelSelector(c.Deployment.Spec.Selector),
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
