package policy

import (
	"encoding/json"
	"fmt"
	"slices"

	corev1 "k8s.io/api/core/v1"
)

// report is the part of an OpenReports ClusterReport that we rely on.
type report struct {
	APIVersion string         `json:"apiVersion"`
	Kind       string         `json:"kind"`
	Results    []reportResult `json:"results"`
}

type reportResult struct {
	Policy    string                   `json:"policy"`
	Result    string                   `json:"result"`
	Message   string                   `json:"message"`
	Resources []corev1.ObjectReference `json:"resources"`
}

// parseReport accepts a report only if every policy gave exactly one clear
// answer about this very Pod.
func parseReport(data []byte, policies []string, pod *corev1.Pod) ([]Finding, error) {
	var parsed report
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	if parsed.APIVersion != "openreports.io/v1alpha1" || parsed.Kind != "ClusterReport" {
		return nil, fmt.Errorf("unexpected kind %q %q", parsed.APIVersion, parsed.Kind)
	}

	answers := map[string]Finding{}
	for _, result := range parsed.Results {
		if !slices.Contains(policies, result.Policy) {
			return nil, fmt.Errorf("unknown policy %q", result.Policy)
		}
		if _, ok := answers[result.Policy]; ok {
			return nil, fmt.Errorf("policy %s has more than one result", result.Policy)
		}
		if len(result.Resources) != 1 || result.Resources[0].Kind != "Pod" || result.Resources[0].UID != pod.UID {
			return nil, fmt.Errorf("the result of policy %s is not about the Pod %s", result.Policy, pod.Name)
		}
		finding := Finding{Policy: result.Policy}
		switch result.Result {
		case "pass":
		case "fail":
			finding.Violated, finding.Message = true, result.Message
		default:
			return nil, fmt.Errorf("policy %s ended with %q: %s", result.Policy, result.Result, result.Message)
		}
		answers[result.Policy] = finding
	}

	findings := make([]Finding, 0, len(policies))
	for _, name := range policies {
		finding, ok := answers[name]
		if !ok {
			return nil, fmt.Errorf("policy %s has no result", name)
		}
		findings = append(findings, finding)
	}
	return findings, nil
}

func anyViolated(findings []Finding) bool {
	return slices.ContainsFunc(findings, func(f Finding) bool { return f.Violated })
}
