//go:build e2e

package e2e

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/fahrimert/kube-verdict-2/internal/evidence"
	"github.com/fahrimert/kube-verdict-2/internal/policy"
	"github.com/fahrimert/kube-verdict-2/internal/verify"
)

var manifests = filepath.Join(repoRoot, "demo", "manifests")

// runCommand prepares a run of both demo patches against a baseline.
func runCommand(runsDir, baseline string, extra ...string) *exec.Cmd {
	args := []string{
		"run", "--runs-dir", runsDir, "--kind", kindPath,
		"--baseline", baseline,
		"--service", filepath.Join(manifests, "service.yaml"),
		"--patch", filepath.Join(manifests, "patch-a.yaml"),
		"--patch", filepath.Join(manifests, "patch-b.yaml"),
	}
	return exec.Command(cliPath, append(args, extra...)...)
}

// finish returns the exit code of a command that is allowed to fail.
func finish(t *testing.T, err error) int {
	t.Helper()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	if err != nil {
		t.Fatal(err)
	}
	return 0
}

// readEvidence returns the evidence of the only run in runsDir.
func readEvidence(t *testing.T, runsDir string, candidates int) evidence.Report {
	t.Helper()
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
	if len(report.Candidates) != candidates {
		t.Fatalf("got %d candidates, want %d", len(report.Candidates), candidates)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(files[0]), "report.md")); err != nil {
		t.Error(err)
	}
	return report
}

// TestRunDemo checks the verdicts of the demo. It keeps the cluster to look at
// the network isolation of the same run, and then deletes it.
func TestRunDemo(t *testing.T) {
	t.Parallel()
	runsDir := t.TempDir()
	t.Cleanup(func() { deleteLeftovers(t, runsDir) })
	out, err := runCommand(runsDir, filepath.Join(manifests, "baseline.yaml"), "--keep").CombinedOutput()
	t.Logf("%s", out)
	if code := finish(t, err); code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}

	report := readEvidence(t, runsDir, 2)
	a, b := report.Candidates[0], report.Candidates[1]
	if a.Verdict != verify.Fail || a.Case.Observation.ExitCode != 1 {
		t.Errorf("patch A = %s (%s), want FAIL because of exit code 1", a.Verdict, a.Reason)
	}
	if logs := a.Case.Details.Logs; len(logs) != 1 || !strings.Contains(logs[0].Text, "read-only file system") {
		t.Errorf("patch A logs = %v, want the read-only file system error", logs)
	}
	if b.Verdict != verify.Pass {
		t.Fatalf("patch B = %s (%s), want PASS", b.Verdict, b.Reason)
	}

	checkEgress(t, filepath.Join(runsDir, report.RunID, "kubeconfig"), report)

	cleanup := exec.Command(cliPath, "cleanup", "--runs-dir", runsDir, "--kind", kindPath, "--run-id", report.RunID)
	if out, err := cleanup.CombinedOutput(); err != nil {
		t.Fatalf("cleanup: %v\n%s", err, out)
	}
	assertGone(t, report.RunID, runsDir)
}

// TestRunNonRoot verifies patches C, D and E with the real Kyverno. All three
// satisfy the target policy, but only D is a good patch.
func TestRunNonRoot(t *testing.T) {
	t.Parallel()
	runsDir := t.TempDir()
	t.Cleanup(func() { deleteLeftovers(t, runsDir) })
	args := []string{
		"run", "--runs-dir", runsDir, "--kind", kindPath,
		"--policy", policy.NonRoot, "--kyverno", filepath.Join(repoRoot, "bin", "kyverno"),
		"--baseline", filepath.Join(manifests, "baseline-root.yaml"),
		"--service", filepath.Join(manifests, "service.yaml"),
	}
	for _, patch := range []string{"patch-c.yaml", "patch-d.yaml", "patch-e.yaml"} {
		args = append(args, "--patch", filepath.Join(manifests, patch))
	}
	out, err := exec.Command(cliPath, args...).CombinedOutput()
	t.Logf("%s", out)
	if code := finish(t, err); code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	report := readEvidence(t, runsDir, 3)
	checkNonRoot(t, report.Baseline, report.Candidates)
	assertGone(t, report.RunID, runsDir)
}

// checkNonRoot checks the evidence about patches C, D and E, in that order.
func checkNonRoot(t *testing.T, baseline *verify.CaseResult, candidates []verify.CandidateResult) {
	t.Helper()
	const root, nobody = 0, 65532
	if baseline.Observation.Security != verify.Failed || baseline.Details.Pod.UserIDs["demo"] != root {
		t.Errorf("baseline = %+v as users %v, want a violated target and root", baseline.Observation, baseline.Details.Pod.UserIDs)
	}
	tests := []struct {
		name    string
		verdict verify.Verdict
		reason  string
		runs    bool
	}{
		{"C", verify.Fail, "not allowed to start: container has runAsNonRoot and image will run as root", false},
		{"D", verify.Pass, "every check", true},
		{"E", verify.Fail, "new finding: require-run-as-non-root-user", true},
	}
	for i, tt := range tests {
		got := candidates[i]
		if got.Verdict != tt.verdict || !strings.Contains(got.Reason, tt.reason) {
			t.Errorf("patch %s = %s (%s), want %s with %q", tt.name, got.Verdict, got.Reason, tt.verdict, tt.reason)
		}
		if got.Case == nil || got.Case.Observation.Security != verify.Passed || got.Case.PolicySet == "" || got.Case.PolicySet != baseline.PolicySet {
			t.Errorf("patch %s: case = %+v, want the target to pass by the baseline's policies", tt.name, got.Case)
			continue
		}
		user, ran := got.Case.Details.Pod.UserIDs["demo"]
		if ran != tt.runs || ran && user != nobody {
			t.Errorf("patch %s: users = %v, want it to run as %d: %t", tt.name, got.Case.Details.Pod.UserIDs, nobody, tt.runs)
		}
		if works := got.Case.Observation.Smoke == verify.Passed; works != tt.runs {
			t.Errorf("patch %s: the application works = %t, want %t", tt.name, works, tt.runs)
		}
	}
}

// checkEgress connects from candidate B's network to the baseline Pod. The
// connection has to fail with the network policy and to work without it:
// otherwise the failure could have any other cause.
func checkEgress(t *testing.T, kubeconfig string, report evidence.Report) {
	t.Helper()
	config, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
	if err != nil {
		t.Fatal(err)
	}
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	pod := func(c *verify.CaseResult) *corev1.Pod {
		pod, err := client.CoreV1().Pods(c.Namespace).Get(t.Context(), c.Details.Pod.Name, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return pod
	}
	source, target := report.Candidates[1].Case, pod(report.Baseline)
	node := report.Environment.Cluster + "-control-plane"
	container := strings.TrimPrefix(pod(source).Status.ContainerStatuses[0].ContainerID, "containerd://")
	pid, err := exec.Command("docker", "exec", node, "crictl", "inspect", "--output", "go-template", "--template", "{{.info.pid}}", container).Output()
	if err != nil {
		t.Fatalf("find the container process: %v", err)
	}
	// The demo image has no tools, so curl runs from the node inside the Pod's
	// network namespace. Exit code 28 is a timeout: the packets were dropped.
	connect := func() int {
		return finish(t, exec.Command("docker", "exec", node, "nsenter", "--net", "--target", strings.TrimSpace(string(pid)),
			"curl", "--silent", "--output", "/dev/null", "--max-time", "2", "http://"+target.Status.PodIP+":8080/healthz").Run())
	}

	for range 3 {
		if code := connect(); code != 28 {
			t.Errorf("curl exit code with the policy = %d, want 28", code)
		}
	}
	if err := client.NetworkingV1().NetworkPolicies(source.Namespace).Delete(t.Context(), "deny-egress", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	for range 20 {
		if connect() == 0 {
			t.Log("egress: blocked with the policy, open without it")
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Error("the connection fails without the policy too, so the test proves nothing")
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
	runsDir := t.TempDir()
	t.Cleanup(func() { deleteLeftovers(t, runsDir) })
	out, err := runCommand(runsDir, broken).CombinedOutput()
	t.Logf("%s", out)
	if code := finish(t, err); code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
	report := readEvidence(t, runsDir, 2)
	assertInconclusive(t, report, "does-not-exist")
	assertGone(t, report.RunID, runsDir)
}

// TestInterruptedRun presses Ctrl-C in the middle of the experiment.
func TestInterruptedRun(t *testing.T) {
	t.Parallel()
	runsDir := t.TempDir()
	t.Cleanup(func() { deleteLeftovers(t, runsDir) })
	command := runCommand(runsDir, filepath.Join(manifests, "baseline.yaml"))
	stdout, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	interrupted := false
	for lines := bufio.NewScanner(stdout); lines.Scan(); {
		t.Log(lines.Text())
		if lines.Text() == "running patch-a" {
			interrupted = true
			if err := command.Process.Signal(os.Interrupt); err != nil {
				t.Error(err)
			}
		}
	}
	if code := finish(t, command.Wait()); code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
	if !interrupted {
		t.Fatal("the run ended before it could be interrupted")
	}
	report := readEvidence(t, runsDir, 2)
	assertInconclusive(t, report, "interrupted")
	assertGone(t, report.RunID, runsDir)
}

func assertInconclusive(t *testing.T, report evidence.Report, reason string) {
	t.Helper()
	for _, candidate := range report.Candidates {
		if candidate.Verdict != verify.Inconclusive || !strings.Contains(candidate.Reason, reason) {
			t.Errorf("%s = %s (%s), want INCONCLUSIVE because of %q", candidate.Name, candidate.Verdict, candidate.Reason, reason)
		}
	}
}
