package verify

import (
	"reflect"
	"strings"
	"testing"
)

var (
	healthyBaseline = Observation{Applied: Passed, Security: Failed, Ready: Passed, Smoke: Passed}
	goodCandidate   = Observation{Applied: Passed, Security: Passed, Ready: Passed, Smoke: Passed}
)

func with(o Observation, change func(*Observation)) Observation {
	change(&o)
	return o
}

func TestDecideCandidate(t *testing.T) {
	tests := []struct {
		name      string
		candidate Observation
		want      Verdict
	}{
		{"demo B: everything passed", goodCandidate, Pass},
		{"demo A: application crashed", Observation{Applied: Passed, Security: Passed, Ready: Failed, ExitCode: 1}, Fail},
		{"crashed once, then became ready", with(goodCandidate, func(o *Observation) { o.ExitCode = 2 }), Fail},
		{"segmentation fault", with(goodCandidate, func(o *Observation) { o.ExitCode = 139 }), Fail},
		{"wrong smoke answer", with(goodCandidate, func(o *Observation) { o.Smoke = Failed }), Fail},
		{"finding still present", with(goodCandidate, func(o *Observation) { o.Security = Failed }), Fail},
		{"not allowed to start", Observation{Applied: Passed, Security: Passed, Refused: "would run as root", Ready: Failed}, Fail},
		{"image could not be pulled", Observation{InfraError: "ErrImageNeverPull"}, Inconclusive},
		{"infrastructure error next to a crash", with(goodCandidate, func(o *Observation) { o.InfraError = "API unreachable"; o.ExitCode = 1 }), Inconclusive},
		{"patch not confirmed", with(goodCandidate, func(o *Observation) { o.Applied = Unknown }), Inconclusive},
		{"timeout without a cause", with(goodCandidate, func(o *Observation) { o.Ready, o.Smoke = Failed, Unknown }), Inconclusive},
		{"killed, for example out of memory", with(goodCandidate, func(o *Observation) { o.Ready, o.ExitCode = Failed, 137 }), Inconclusive},
		{"container could not start", with(goodCandidate, func(o *Observation) { o.Ready, o.ExitCode = Failed, 128 }), Inconclusive},
		{"no smoke answer", with(goodCandidate, func(o *Observation) { o.Smoke = Unknown }), Inconclusive},
		{"nothing measured", Observation{}, Inconclusive},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Decide(healthyBaseline, tt.candidate)
			if got.Verdict != tt.want {
				t.Fatalf("verdict = %s (%s), want %s", got.Verdict, got.Reason, tt.want)
			}
			if got.Reason == "" {
				t.Fatal("verdict has no reason")
			}
			t.Logf("%s: %s", got.Verdict, got.Reason)
		})
	}
}

// observations returns every combination of check results.
func observations() []Observation {
	results := []Result{Unknown, Passed, Failed}
	var all []Observation
	for _, infra := range []string{"", "error"} {
		for _, applied := range results {
			for _, security := range results {
				for _, ready := range results {
					for _, smoke := range results {
						for _, code := range []int32{0, 1, 128, 137, 143} {
							for _, violations := range [][]string{nil, {"other"}} {
								for _, refused := range []string{"", "would run as root"} {
									all = append(all, Observation{infra, applied, security, violations, refused, ready, code, smoke})
								}
							}
						}
					}
				}
			}
		}
	}
	return all
}

func TestOnlyOneCombinationPasses(t *testing.T) {
	for _, candidate := range observations() {
		got := Decide(healthyBaseline, candidate)
		if (got.Verdict == Pass) != reflect.DeepEqual(candidate, goodCandidate) {
			t.Errorf("%+v: verdict = %s", candidate, got.Verdict)
		}
	}
}

func TestUnusableBaselineIsAlwaysInconclusive(t *testing.T) {
	usable := 0
	for _, baseline := range observations() {
		// A second finding does not make a baseline useless.
		if baseline.Violations = nil; reflect.DeepEqual(baseline, healthyBaseline) {
			usable++
			continue
		}
		for _, candidate := range []Observation{goodCandidate, {Applied: Passed, Security: Passed, ExitCode: 1}} {
			if got := Decide(baseline, candidate); got.Verdict != Inconclusive {
				t.Errorf("baseline %+v: verdict = %s", baseline, got.Verdict)
			}
		}
	}
	if usable != 2 {
		t.Fatalf("usable baselines = %d, want 2", usable)
	}
}

// TestDecideByPolicies compares the violated policies of both cases. The target
// is "ro", which the baseline always violates.
func TestDecideByPolicies(t *testing.T) {
	tests := []struct {
		name                string
		baseline, candidate []string
		change              func(*Observation)
		want                Verdict
		reason              string
	}{
		{"target fixed", []string{"ro"}, nil, nil, Pass, "fixed"},
		{"older finding stays", []string{"old", "ro"}, []string{"old"}, nil, Pass, "fixed"},
		{"older finding is fixed too", []string{"old", "ro"}, nil, nil, Pass, "fixed"},
		{"target still violated", []string{"ro"}, []string{"ro"}, func(o *Observation) { o.Security = Failed }, Fail, "still present"},
		{"new finding", []string{"ro"}, []string{"root"}, nil, Fail, "new finding: root"},
		{"new next to older findings", []string{"old", "ro"}, []string{"caps", "old", "root"}, nil, Fail, "new finding: caps, root"},
		{"new finding and a kill", []string{"ro"}, []string{"root"}, func(o *Observation) { o.ExitCode = 137 }, Fail, "new finding: root"},
		{"fixed but crashes", []string{"ro"}, nil, func(o *Observation) { o.ExitCode = 1 }, Fail, "code 1"},
		{"no answer for the target", []string{"ro"}, []string{"root"}, func(o *Observation) { o.Security = Unknown }, Inconclusive, "no result"},
		{"policy check failed", []string{"ro"}, nil, func(o *Observation) { o.InfraError = "policy check: timeout" }, Inconclusive, "timeout"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			baseline := with(healthyBaseline, func(o *Observation) { o.Violations = tt.baseline })
			candidate := with(goodCandidate, func(o *Observation) { o.Violations = tt.candidate })
			if tt.change != nil {
				tt.change(&candidate)
			}
			if got := Decide(baseline, candidate); got.Verdict != tt.want || !strings.Contains(got.Reason, tt.reason) {
				t.Fatalf("got %s: %s; want %s with %q", got.Verdict, got.Reason, tt.want, tt.reason)
			}
		})
	}
}
