package verify

import (
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"

	"github.com/fahrimert/kube-verdict-2/internal/check"
)

// hopelessReasons are waiting reasons that do not go away by waiting longer.
var hopelessReasons = []string{"ErrImageNeverPull", "InvalidImageName"}

// record fills in everything the live Pod shows by itself. The smoke test and
// the policies are not part of it.
func (e Experiment) record(result *CaseResult, intended corev1.PodSpec, pod *corev1.Pod) {
	if pod == nil {
		return
	}
	observation, details := &result.Observation, &result.Details
	details.Pod = summarize(pod)

	missing, err := check.MissingFields(intended, pod.Spec)
	switch {
	case err != nil:
		observation.Applied = Unknown
	case len(missing) > 0:
		observation.Applied = Failed
	default:
		observation.Applied = Passed
	}
	details.MissingFields = missing

	details.WritableRootContainers = check.WritableRootContainers(pod.Spec)
	if e.Target == "" {
		observation.Security = passedIf(len(details.WritableRootContainers) == 0)
	}
	observation.Ready = passedIf(isReady(pod))
	observation.ExitCode = exitCode(pod)
	observation.Refused = refusal(pod)
}

// rootRefusals are the messages of the kubelet for a container that must not run
// as root but would, or might. The reason alone is not enough: it is the same for
// a missing ConfigMap. An unknown message counts as an infrastructure problem.
var rootRefusals = []string{
	"container has runAsNonRoot and image will run as root",
	"container has runAsNonRoot and image has non-numeric user",
	"container's runAsUser breaks non-root policy",
}

// refusal returns the kubelet's message without the names of this very Pod.
func refusal(pod *corev1.Pod) string {
	for _, status := range containerStatuses(pod) {
		waiting := status.State.Waiting
		if waiting == nil || waiting.Reason != "CreateContainerConfigError" {
			continue
		}
		for _, known := range rootRefusals {
			if strings.HasPrefix(waiting.Message, known) {
				message, _, _ := strings.Cut(waiting.Message, " (pod: ")
				return message
			}
		}
	}
	return ""
}

func passedIf(ok bool) Result {
	if ok {
		return Passed
	}
	return Failed
}

func containerStatuses(pod *corev1.Pod) []corev1.ContainerStatus {
	return slices.Concat(pod.Status.InitContainerStatuses, pod.Status.ContainerStatuses)
}

func isReady(pod *corev1.Pod) bool {
	if pod.DeletionTimestamp != nil {
		return false
	}
	for _, condition := range pod.Status.Conditions {
		if condition.Type == corev1.PodReady {
			return condition.Status == corev1.ConditionTrue
		}
	}
	return false
}

// exitCode returns a non-zero exit code if any container ended with one.
func exitCode(pod *corev1.Pod) int32 {
	for _, status := range containerStatuses(pod) {
		for _, state := range []corev1.ContainerState{status.State, status.LastTerminationState} {
			if state.Terminated != nil && state.Terminated.ExitCode != 0 {
				return state.Terminated.ExitCode
			}
		}
	}
	return 0
}

func waitingReason(pod *corev1.Pod) string {
	for _, status := range containerStatuses(pod) {
		waiting := status.State.Waiting
		if waiting != nil && waiting.Reason != "" && waiting.Reason != "ContainerCreating" && waiting.Reason != "PodInitializing" {
			return waiting.Reason
		}
	}
	return ""
}

func unschedulable(pod *corev1.Pod) string {
	for _, condition := range pod.Status.Conditions {
		if condition.Type == corev1.PodScheduled && condition.Status == corev1.ConditionFalse {
			return condition.Message
		}
	}
	return ""
}

// sameImages compares what actually ran. A Pod whose container never started
// has no image ID and cannot contradict the other one.
func sameImages(a, b *PodSummary) bool {
	if a == nil || b == nil {
		return true
	}
	for name, id := range a.ImageIDs {
		if other := b.ImageIDs[name]; id != "" && other != "" && id != other {
			return false
		}
	}
	return true
}
