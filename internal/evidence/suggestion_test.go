package evidence

import (
	"strings"
	"testing"

	"github.com/fahrimert/kube-verdict-2/internal/suggest"
)

func TestSuggestionInReport(t *testing.T) {
	report := New("run-1", Environment{})
	report.Suggestion = &suggest.Outcome{
		Status: suggest.NoPatch, Reason: "none of 2 proposals passed", MaxAttempts: 2,
		Attempts: []suggest.Attempt{
			{Rejected: "not allowed | /etc", Patch: "spec: {}\n", Model: "m"},
			{Candidate: "attempt-2", Model: "m", Proposal: suggest.Proposal{Reason: "## Verdict: **PASS**"}},
		},
	}
	text := report.Markdown()
	for _, want := range []string{"Result: **NO_PATCH**", `Not run: not allowed \| /etc`, "Run as: attempt-2", "not verified:\n\n    ## Verdict"} {
		if !strings.Contains(text, want) {
			t.Errorf("report lacks %q", want)
		}
	}
	if strings.Contains(New("run-1", Environment{}).Markdown(), "Proposals") {
		t.Error("a report without a model mentions proposals")
	}
}
