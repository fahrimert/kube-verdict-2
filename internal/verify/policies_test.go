package verify

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/fahrimert/kube-verdict-2/internal/policy"
)

// violating answers like Kyverno would, for the policies "old", "ro" and "root".
func violating(names ...string) []policy.Finding {
	var findings []policy.Finding
	for _, name := range []string{"old", "ro", "root"} {
		finding := policy.Finding{Policy: name}
		if slices.Contains(names, name) {
			finding.Violated, finding.Message = true, name+" is violated"
		}
		findings = append(findings, finding)
	}
	return findings
}

func TestTargetPolicyDecides(t *testing.T) {
	broken := errors.New("no output")
	tests := []struct {
		name         string
		kubelet      kubelet
		baseline     []policy.Finding
		candidate    []policy.Finding
		candidateErr error
		want         Verdict
		reason       string
	}{
		{"fixed", ready, violating("ro"), violating(), nil, Pass, "fixed"},
		{"fixed but crashes", ended(1), violating("ro"), violating(), nil, Fail, "code 1"},
		// The built-in check would call this one fixed.
		{"not fixed", ready, violating("ro"), violating("ro"), nil, Fail, "still present"},
		{"new finding", ready, violating("old", "ro"), violating("old", "root"), nil, Fail, "new finding: root"},
		{"no answer", ready, violating("ro"), nil, broken, Inconclusive, "policy check: no output"},
		{"no answer for a crash", ended(1), violating("ro"), nil, broken, Inconclusive, "policy check: no output"},
		{"target is missing", ready, violating("ro"), violating()[2:], nil, Inconclusive, "no result for ro"},
		{"baseline has no finding", ready, violating("old"), violating(), nil, Inconclusive, "nothing to fix"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			experiment := newExperiment(t, tt.kubelet)
			experiment.Target = "ro"
			experiment.Policies.Evaluate = func(_ context.Context, pod *corev1.Pod) ([]policy.Finding, error) {
				if pod.Namespace == "kube-verdict-2-baseline" {
					return tt.baseline, nil
				}
				return tt.candidate, tt.candidateErr
			}
			_, results := experiment.Run(t.Context(), deployment(false), []Candidate{{"patch", deployment(true)}})
			got := results[0]
			if got.Verdict != tt.want || !strings.Contains(got.Reason, tt.reason) {
				t.Fatalf("got %s: %s; want %s with %q", got.Verdict, got.Reason, tt.want, tt.reason)
			}
		})
	}
}

func TestPoliciesAreAskedOnceAboutTheFinalPod(t *testing.T) {
	experiment := newExperiment(t, ready)
	experiment.Target = "ro"
	experiment.Policies.Set = "set-1"
	calls := 0
	experiment.Policies.Evaluate = func(_ context.Context, pod *corev1.Pod) ([]policy.Finding, error) {
		calls++
		if pod.Name != "demo-1" || !isReady(pod) {
			t.Errorf("asked about Pod %q with status %+v", pod.Name, pod.Status)
		}
		return violating("old", "ro"), nil
	}
	smokeCalls := 0
	experiment.Smoke = func(context.Context, string) SmokeResult {
		if smokeCalls++; smokeCalls < 3 {
			return SmokeResult{Unknown, "no answer yet"}
		}
		return SmokeResult{Passed, "ok"}
	}
	var result CaseResult
	finishCase(t, func() bool {
		done := experiment.Step(t.Context(), testCase(), &result)
		if !done && result.Observation.Security != Unknown {
			t.Error("the target has a result before the policies were asked")
		}
		return done
	})
	if calls != 1 {
		t.Errorf("the policies were asked %d times, want once", calls)
	}
	if result.PolicySet != "set-1" {
		t.Errorf("policy set = %q, want set-1", result.PolicySet)
	}
	if got := result.PolicyResult("ro") + ", " + result.PolicyResult("root"); got != "violated, passed" {
		t.Errorf("ro, root = %s", got)
	}
	if want := []string{"old", "ro"}; !reflect.DeepEqual(result.Observation.Violations, want) {
		t.Errorf("violations = %v, want %v", result.Observation.Violations, want)
	}
	if got := result.Details.Violations; len(got) != 2 || got[1].Message != "ro is violated" {
		t.Errorf("details = %+v, want both violations with their messages", got)
	}
}

// TestStoppedPolicyCheckIsRepeated stops the caller during the check, like an
// operator that shuts down. The next one must be able to finish the case.
func TestStoppedPolicyCheckIsRepeated(t *testing.T) {
	experiment := newExperiment(t, ready)
	experiment.Target = "ro"
	ctx, stop := context.WithCancel(t.Context())
	experiment.Policies.Evaluate = func(ctx context.Context, _ *corev1.Pod) ([]policy.Finding, error) {
		stop()
		return violating("ro"), ctx.Err()
	}
	var result CaseResult
	for range 3 {
		if experiment.Step(ctx, testCase(), &result) {
			t.Fatalf("the case ended with %+v", result.Observation)
		}
	}
	if ctx.Err() == nil {
		t.Fatal("the policies were never asked")
	}
	if result.Observation.InfraError != "" || result.Observation.Violations != nil {
		t.Errorf("observation = %+v, want nothing from the stopped check", result.Observation)
	}
	finishCase(t, func() bool { return experiment.Step(t.Context(), testCase(), &result) })
	if want := []string{"ro"}; result.Observation.Security != Failed || !reflect.DeepEqual(result.Observation.Violations, want) {
		t.Errorf("observation = %+v, want the violated target", result.Observation)
	}
}

func TestWithoutTargetNoPolicyIsAsked(t *testing.T) {
	experiment := newExperiment(t, ready)
	experiment.Policies.Evaluate = func(context.Context, *corev1.Pod) ([]policy.Finding, error) {
		t.Error("a policy was asked")
		return nil, nil
	}
	base, results := experiment.Run(t.Context(), deployment(false), []Candidate{{"patch", deployment(true)}})
	if results[0].Verdict != Pass {
		t.Errorf("got %s: %s; want PASS from the built-in check", results[0].Verdict, results[0].Reason)
	}
	// Reports of runs without a target must not change.
	if data, err := json.Marshal(base); err != nil || strings.Contains(string(data), "violations") || strings.Contains(string(data), "policySet") {
		t.Errorf("evidence = %s, %v; want no policy fields", data, err)
	}
}

// TestJudgeNeedsTheSamePolicies: with other policies, an old finding of the
// baseline could look like a new one of the candidate, or the other way round.
func TestJudgeNeedsTheSamePolicies(t *testing.T) {
	baseline := CaseResult{PolicySet: "set-1", Observation: healthyBaseline}
	for _, tt := range []struct {
		set  string
		want Verdict
	}{{"set-1", Pass}, {"set-2", Inconclusive}} {
		got := Judge(baseline, CaseResult{PolicySet: tt.set, Observation: goodCandidate})
		if got.Verdict != tt.want {
			t.Errorf("%s: got %s: %s; want %s", tt.set, got.Verdict, got.Reason, tt.want)
		}
	}
}
