package controller

import (
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/fahrimert/kube-verdict-2/api/v1alpha1"
	"github.com/fahrimert/kube-verdict-2/internal/verify"
)

// toStatus keeps everything that a verdict or a restart needs. Logs and events
// go into the evidence instead.
func toStatus(result verify.CaseResult) *v1alpha1.CaseStatus {
	observation := result.Observation
	status := &v1alpha1.CaseStatus{
		Namespace:  result.Namespace,
		StartedAt:  metav1.NewTime(result.StartedAt),
		ReadyAt:    optionalTime(result.ReadyAt),
		FinishedAt: optionalTime(result.FinishedAt),
		Applied:    checkResult(observation.Applied),
		Security:   checkResult(observation.Security),
		Violations: observation.Violations,
		PolicySet:  result.PolicySet,
		Refused:    observation.Refused,
		Ready:      checkResult(observation.Ready),
		Smoke:      checkResult(observation.Smoke),
		ExitCode:   observation.ExitCode,
		InfraError: observation.InfraError,
	}
	if pod := result.Details.Pod; pod != nil {
		status.Pod, status.ImageIDs = pod.Name, pod.ImageIDs
	}
	return status
}

// toResult reverses toStatus.
func toResult(name string, status *v1alpha1.CaseStatus) verify.CaseResult {
	result := verify.CaseResult{
		Name:      name,
		Namespace: status.Namespace,
		StartedAt: status.StartedAt.Time,
		PolicySet: status.PolicySet,
		Observation: verify.Observation{
			InfraError: status.InfraError,
			Applied:    verifyResult(status.Applied),
			Security:   verifyResult(status.Security),
			Violations: status.Violations,
			Refused:    status.Refused,
			Ready:      verifyResult(status.Ready),
			ExitCode:   status.ExitCode,
			Smoke:      verifyResult(status.Smoke),
		},
	}
	if status.ReadyAt != nil {
		result.ReadyAt = status.ReadyAt.Time
	}
	if status.FinishedAt != nil {
		result.FinishedAt = status.FinishedAt.Time
	}
	if status.Pod != "" {
		result.Details.Pod = &verify.PodSummary{Name: status.Pod, ImageIDs: status.ImageIDs}
	}
	return result
}

func optionalTime(t time.Time) *metav1.Time {
	if t.IsZero() {
		return nil
	}
	converted := metav1.NewTime(t)
	return &converted
}

const unknown v1alpha1.CheckResult = "unknown"

func checkResult(result verify.Result) v1alpha1.CheckResult {
	if result == verify.Unknown {
		return unknown
	}
	return v1alpha1.CheckResult(result)
}

func verifyResult(result v1alpha1.CheckResult) verify.Result {
	if result == unknown {
		return verify.Unknown
	}
	return verify.Result(result)
}
