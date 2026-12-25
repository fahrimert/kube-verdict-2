package evidence

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fahrimert/kube-verdict-2/internal/policy"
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

	if strings.Contains(string(markdown), "olic") {
		t.Errorf("a report without a target policy mentions policies:\n%s", markdown)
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

func TestPoliciesInReport(t *testing.T) {
	judged := func(name string, violations ...string) verify.CaseResult {
		return verify.CaseResult{Name: name, PolicySet: "Kyverno v1", Observation: verify.Observation{Violations: violations}}
	}
	baseline, good, worse := judged("baseline", "old", "target"), judged("good", "old"), judged("worse", "new", "old")
	worse.Details.Violations = []policy.Finding{{Policy: "new", Violated: true, Message: "not | allowed"}}
	baseline.Details.Pod = &verify.PodSummary{Name: "x", UserIDs: map[string]int64{"app": 0, "sidecar": 1000}, ImageIDs: map[string]string{"app": "sha256:1", "stuck": ""}}
	report := New("run-1", Environment{})
	report.TargetPolicy, report.Baseline = "target", &baseline
	report.Candidates = []verify.CandidateResult{
		{Name: "good", Case: &good}, {Name: "worse", Case: &worse},
		{Name: "missing image", Case: &verify.CaseResult{Name: "missing image", Observation: verify.Observation{Refused: "would run | as root"}}},
	}
	markdown := report.Markdown()
	if strings.Contains(markdown, "stuck") {
		t.Errorf("the report shows an image that is not known:\n%s", markdown)
	}
	for _, want := range []string{
		"| Case | Patch applied | Target policy |",
		"- Target: `target`\n- Evaluated: Kyverno v1\n\n",
		`| Policy | baseline | good | worse | missing image |
|---|---|---|---|---|
| ` + "`target`" + ` | violated | passed | passed | not checked |
| ` + "`new`" + ` | passed | passed | violated | not checked |
| ` + "`old`" + ` | violated | violated | violated | not checked |
`,
		"- `app` ran as root\n- `sidecar` ran as user 1000\n",
		`- Not started by Kubernetes: would run \| as root`,
		"- Pod Security Standard of the test namespaces: restricted",
		"- Violates `new`: not \\| allowed",
	} {
		if !strings.Contains(markdown, want) {
			t.Errorf("report lacks %q:\n%s", want, markdown)
		}
	}
}
