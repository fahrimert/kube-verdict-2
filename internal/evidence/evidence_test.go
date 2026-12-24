package evidence

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fahrimert/kube-verdict-2/internal/verify"
)

func TestWrite(t *testing.T) {
	report := New("run-1", Environment{Cluster: "c"})
	report.AddInput("patch", "patch.yaml", []byte("abc"))
	report.Cleanup = "the test cluster was deleted"
	report.Baseline = &verify.CaseResult{Name: "baseline", Observation: verify.Observation{Applied: verify.Passed}}
	report.Candidates = []verify.CandidateResult{{
		Name:     "patch-a",
		Decision: verify.Decision{Verdict: verify.Fail, Reason: "broke | badly\nindeed"},
		Case: &verify.CaseResult{Name: "patch-a", Details: verify.Details{
			Logs: []verify.Log{{Container: "app", Text: "first\n```\n# not a heading"}},
		}},
	}}
	dir := t.TempDir()
	path, err := report.Write(dir)
	if err != nil {
		t.Fatal(err)
	}

	markdown, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`| patch-a | **FAIL** | broke \| badly indeed |`,
		"    ```\n    # not a heading",
		"| baseline | passed | unknown | unknown | 0 | unknown |",
		"ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad", // SHA-256 of "abc"
		"Not run: resilience, resource cost",
		"does not prove",
	} {
		if !strings.Contains(string(markdown), want) {
			t.Errorf("report lacks %q:\n%s", want, markdown)
		}
	}

	data, err := os.ReadFile(filepath.Join(dir, JSONFile))
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		SchemaVersion string
		Candidates    []struct{ Name, Verdict, Reason string }
		Baseline      struct{ Observation struct{ Smoke string } }
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.SchemaVersion != schemaVersion || decoded.Candidates[0].Verdict != "FAIL" || decoded.Baseline.Observation.Smoke != "unknown" {
		t.Errorf("unexpected evidence: %+v", decoded)
	}
}
