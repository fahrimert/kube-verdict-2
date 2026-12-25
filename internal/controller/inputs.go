// Package controller runs the experiments that ValidationRuns ask for.
package controller

import (
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/fahrimert/kube-verdict-2/api/v1alpha1"
	"github.com/fahrimert/kube-verdict-2/internal/candidate"
	"github.com/fahrimert/kube-verdict-2/internal/policy"
)

// inputs are the checked manifests of one ValidationRun.
type inputs struct {
	baseline  *appsv1.Deployment
	service   *corev1.Service
	candidate *candidate.Candidate
}

// parseInputs applies the same rules as the command line: unknown fields are
// errors, and the patch may only change what the allowlist permits.
func parseInputs(spec v1alpha1.ValidationRunSpec) (*inputs, error) {
	baseline, err := candidate.ParseBaseline(spec.Baseline.Raw)
	if err != nil {
		return nil, err
	}
	service, err := candidate.ParseService(spec.Service.Raw)
	if err != nil {
		return nil, err
	}
	if spec.TargetPolicy != "" {
		if err := policy.CheckTarget(spec.TargetPolicy); err != nil {
			return nil, err
		}
	}
	patched, err := candidate.Build(baseline, spec.Patch.Raw, spec.TargetPolicy)
	if err != nil {
		return nil, err
	}
	return &inputs{baseline, service, patched}, nil
}
