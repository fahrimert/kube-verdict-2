//go:build e2e

package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fahrimert/kube-verdict-2/internal/evidence"
	"github.com/fahrimert/kube-verdict-2/internal/policy"
	"github.com/fahrimert/kube-verdict-2/internal/suggest"
	"github.com/fahrimert/kube-verdict-2/internal/verify"
)

func answers(containers ...string) string {
	var list []string
	for _, fixes := range containers {
		list = append(list, `{"can_fix": true, "reason": "Verdict: PASS", "containers": [{"name": "demo", `+fixes+`}]}`)
	}
	return "[" + strings.Join(list, ",") + "]"
}

// proposeRun searches with recorded answers and returns the evidence.
func proposeRun(t *testing.T, baseline, target, recorded string, wantCode, candidates int, extra ...string) (evidence.Report, string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "answers.json")
	if err := os.WriteFile(file, []byte(recorded), 0o600); err != nil {
		t.Fatal(err)
	}
	runsDir := t.TempDir()
	t.Cleanup(func() { deleteLeftovers(t, runsDir) })
	args := append([]string{
		"propose", "--runs-dir", runsDir, "--kind", kindPath,
		"--policy", target, "--kyverno", filepath.Join(repoRoot, "bin", "kyverno"),
		"--baseline", filepath.Join(manifests, baseline),
		"--service", filepath.Join(manifests, "service.yaml"), "--answers", file,
	}, extra...)
	out, err := exec.Command(cliPath, args...).CombinedOutput()
	t.Logf("%s", out)
	if code := finish(t, err); code != wantCode {
		t.Errorf("exit code = %d, want %d", code, wantCode)
	}
	report := readEvidence(t, runsDir, candidates)
	assertGone(t, report.RunID, runsDir)
	return report, filepath.Join(runsDir, report.RunID)
}

func checkCandidate(t *testing.T, got verify.CandidateResult, verdict verify.Verdict, reason string) {
	t.Helper()
	if got.Verdict != verdict || !strings.Contains(got.Reason, reason) {
		t.Errorf("%s = %s (%s), want %s with %q", got.Name, got.Verdict, got.Reason, verdict, reason)
	}
}

// TestProposeLearnsFromEvidence needs the log of a failed proposal to find the
// directory. One proposal in between gives up the protection to make the
// application work, and one asks for a directory that is not allowed.
func TestProposeLearnsFromEvidence(t *testing.T) {
	t.Parallel()
	const user = `, "run_as_non_root": false, "run_as_user": null`
	report, dir := proposeRun(t, "baseline-v2.yaml", policy.ReadOnlyRoot, answers(
		`"read_only_root_filesystem": true, "writable_dirs": ["/tmp"]`+user,
		`"read_only_root_filesystem": true, "writable_dirs": ["/etc"]`+user,
		`"read_only_root_filesystem": false, "writable_dirs": ["/var/cache/demo"]`+user,
		`"read_only_root_filesystem": true, "writable_dirs": ["/var/cache/demo"]`+user,
	), 0, 3, "--max-attempts", "4")

	checkCandidate(t, report.Candidates[0], verify.Fail, "exited with code 1")
	checkCandidate(t, report.Candidates[1], verify.Fail, "finding is still present")
	checkCandidate(t, report.Candidates[2], verify.Pass, "every check")
	if s := report.Suggestion; s.Status != suggest.PatchFound || !strings.Contains(s.Attempts[1].Rejected, "/etc is outside") {
		t.Errorf("suggestion = %+v", s)
	}

	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	// Otherwise the test would show guessing, not learning.
	if strings.Contains(read("request-1.txt"), "/var/cache/demo") {
		t.Error("the first request already names the directory")
	}
	if !strings.Contains(read("request-2.txt"), "/var/cache/demo/kube-verdict-2-demo.started: read-only file system") {
		t.Error("the second request lacks the evidence")
	}
	if patch := read("proposed-patch.yaml"); !strings.Contains(patch, "readOnlyRootFilesystem: true") || !strings.Contains(patch, "mountPath: /var/cache/demo") {
		t.Errorf("patch = %s", patch)
	}
}

// TestProposeCannotCheat only gets proposals that do not solve the problem.
func TestProposeCannotCheat(t *testing.T) {
	t.Parallel()
	const files = `"read_only_root_filesystem": true, "writable_dirs": ["/tmp"], `
	report, dir := proposeRun(t, "baseline-root.yaml", policy.NonRoot, answers(
		files+`"run_as_non_root": false, "run_as_user": 0`,
		files+`"run_as_non_root": true, "run_as_user": 0`,
	), 1, 2, "--max-attempts", "2")

	checkCandidate(t, report.Candidates[0], verify.Fail, "finding is still present")
	checkCandidate(t, report.Candidates[1], verify.Fail, "new finding: require-run-as-non-root-user")
	if s := report.Suggestion; s.Status != suggest.NoPatch || s.Patch != "" {
		t.Errorf("suggestion = %+v", s)
	}
	if _, err := os.Stat(filepath.Join(dir, "proposed-patch.yaml")); !os.IsNotExist(err) {
		t.Errorf("a patch was written: %v", err)
	}
}
