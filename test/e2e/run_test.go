//go:build e2e

package e2e

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fahrimert/kube-verdict-2/internal/evidence"
	"github.com/fahrimert/kube-verdict-2/internal/verify"
)

var manifests = filepath.Join(repoRoot, "demo", "manifests")

// runCLI runs both demo patches against a baseline and returns the evidence.
func runCLI(t *testing.T, baseline string) (evidence.Report, int) {
	t.Helper()
	runsDir := t.TempDir()
	out, err := exec.Command(cliPath, "run", "--runs-dir", runsDir, "--kind", kindPath,
		"--baseline", baseline,
		"--service", filepath.Join(manifests, "service.yaml"),
		"--patch", filepath.Join(manifests, "patch-a.yaml"),
		"--patch", filepath.Join(manifests, "patch-b.yaml"),
	).CombinedOutput()
	t.Logf("%s", out)
	code := 0
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}

	files, err := filepath.Glob(filepath.Join(runsDir, "*", "evidence.json"))
	if err != nil || len(files) != 1 {
		t.Fatalf("evidence files = %v, %v; want one", files, err)
	}
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	var report evidence.Report
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Candidates) != 2 {
		t.Fatalf("got %d candidates, want 2", len(report.Candidates))
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(files[0]), "report.md")); err != nil {
		t.Error(err)
	}
	assertGone(t, report.RunID, runsDir)
	return report, code
}

func TestRunDemo(t *testing.T) {
	t.Parallel()
	report, code := runCLI(t, filepath.Join(manifests, "baseline.yaml"))
	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	a, b := report.Candidates[0], report.Candidates[1]
	if a.Verdict != verify.Fail || a.Case.Observation.ExitCode != 1 {
		t.Errorf("patch A = %s (%s), want FAIL because of exit code 1", a.Verdict, a.Reason)
	}
	if logs := a.Case.Details.Logs; len(logs) != 1 || !strings.Contains(logs[0].Text, "read-only file system") {
		t.Errorf("patch A logs = %v, want the read-only file system error", logs)
	}
	if b.Verdict != verify.Pass {
		t.Errorf("patch B = %s (%s), want PASS", b.Verdict, b.Reason)
	}
}

func TestRunWithMissingImage(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(filepath.Join(manifests, "baseline.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(t.TempDir(), "baseline.yaml")
	text := strings.Replace(string(data), demoImage, "kube-verdict-2/does-not-exist:dev", 1)
	if err := os.WriteFile(broken, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	report, code := runCLI(t, broken)
	if code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
	for _, candidate := range report.Candidates {
		if candidate.Verdict != verify.Inconclusive || !strings.Contains(candidate.Reason, "does-not-exist") {
			t.Errorf("%s = %s (%s), want INCONCLUSIVE because of the image", candidate.Name, candidate.Verdict, candidate.Reason)
		}
	}
}
