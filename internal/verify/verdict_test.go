package verify

import "testing"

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
							all = append(all, Observation{infra, applied, security, ready, code, smoke})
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
		if (got.Verdict == Pass) != (candidate == goodCandidate) {
			t.Errorf("%+v: verdict = %s", candidate, got.Verdict)
		}
	}
}

func TestUnusableBaselineIsAlwaysInconclusive(t *testing.T) {
	usable := 0
	for _, baseline := range observations() {
		if baseline == healthyBaseline {
			usable++
			continue
		}
		for _, candidate := range []Observation{goodCandidate, {Applied: Passed, Security: Passed, ExitCode: 1}} {
			if got := Decide(baseline, candidate); got.Verdict != Inconclusive {
				t.Errorf("baseline %+v: verdict = %s", baseline, got.Verdict)
			}
		}
	}
	if usable != 1 {
		t.Fatalf("usable baselines = %d, want 1", usable)
	}
}
