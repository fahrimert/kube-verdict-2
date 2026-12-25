package controller

import (
	"reflect"
	"testing"

	"github.com/fahrimert/kube-verdict-2/internal/verify"
)

// TestStatusKeepsTheObservation sets every field, so that a new one cannot be
// forgotten in the conversion.
func TestStatusKeepsTheObservation(t *testing.T) {
	want := verify.Observation{
		InfraError: "a", Applied: verify.Passed, Security: verify.Failed, Violations: []string{"b"},
		Refused: "c", Ready: verify.Passed, ExitCode: 1, Smoke: verify.Failed,
	}
	fields := reflect.ValueOf(want)
	for i := range fields.NumField() {
		if fields.Field(i).IsZero() {
			t.Fatalf("this test does not cover %s", fields.Type().Field(i).Name)
		}
	}
	got := toResult("x", toStatus(verify.CaseResult{PolicySet: "set-1", Observation: want}))
	if !reflect.DeepEqual(got.Observation, want) || got.PolicySet != "set-1" {
		t.Errorf("got %+v by %q, want %+v", got.Observation, got.PolicySet, want)
	}
}
