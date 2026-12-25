package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fahrimert/kube-verdict-2/internal/verify"
)

func TestRun(t *testing.T) {
	tests := []struct {
		name, args string
		wantCode   int
		wantOutput string
	}{
		{"no command", "", exitError, "Usage:"},
		{"unknown command", "destroy", exitError, "Usage:"},
		{"help", "cleanup -h", exitOK, "-run-id"},
		{"nothing left behind", "cleanup", exitOK, "no test clusters left behind"},
		{"unknown run", "cleanup --run-id 20261222-120000-abc123", exitError, "no ownership record"},
		{"run without files", "run", exitError, "are required"},
		{"run help", "run -h", exitOK, "-patch"},
		{"nothing installed", "uninstall", exitOK, `no installation named "local"`},
		{"image without installation", "load-image demo:dev", exitError, "no ownership record"},
		{"load no image", "load-image", exitError, "exactly one image"},
		{"install help", "install -h", exitOK, "-name"},
		{"bad installation name", "install --name ../x", exitError, "invalid run ID or name"},
		{"install with an argument", "install here", exitError, "unexpected argument"},
		{"forgotten flag name", "cleanup 20261222-120000-abc123", exitError, "unexpected argument"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			var output strings.Builder
			if code := run(t.Context(), strings.Fields(tt.args), &output, &output); code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", code, tt.wantCode)
			}
			if !strings.Contains(output.String(), tt.wantOutput) {
				t.Errorf("output = %q, want it to contain %q", output.String(), tt.wantOutput)
			}
		})
	}
}

// The Kind path does not exist, so any attempt to create a cluster would show
// up as a different error.
func TestRunChecksFilesBeforeCreatingACluster(t *testing.T) {
	manifests, err := filepath.Abs("../../demo/manifests")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	denied := filepath.Join(dir, "denied.yaml")
	if err := os.WriteFile(denied, []byte("spec: {template: {spec: {hostNetwork: true}}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	good, user := filepath.Join(manifests, "patch-a.yaml"), filepath.Join(manifests, "patch-d.yaml")
	tests := []struct {
		name    string
		patches []string
		extra   []string
		want    string
	}{
		{"patch that is not allowed", []string{good, denied}, nil, "not allowed: spec.template.spec.hostNetwork"},
		{"missing patch file", []string{filepath.Join(dir, "missing.yaml")}, nil, "read patch"},
		{"same patch twice", []string{good, good}, nil, "two patches are named"},
		{"user without a target", []string{user}, nil, "not allowed: spec.template.spec.containers[0].securityContext.runAsNonRoot"},
		{"user with the wrong target", []string{user}, []string{"--policy", "require-ro-rootfs"}, "not allowed"},
		{"user with the right target", []string{user}, []string{"--policy", "require-run-as-nonroot"}, "check the Kyverno version"},
		{"unknown policy", []string{good}, []string{"--policy", "mine"}, "choose one of: require-ro-rootfs"},
		{"policy without Kyverno", []string{good}, []string{"--policy", "require-ro-rootfs"}, "check the Kyverno version"},
		{"good patch gets as far as Kind", []string{good}, nil, "run kind"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			args := []string{"run", "--kind", "/does/not/exist", "--baseline", filepath.Join(manifests, "baseline.yaml"), "--service", filepath.Join(manifests, "service.yaml")}
			for _, patch := range tt.patches {
				args = append(args, "--patch", patch)
			}
			args = append(args, tt.extra...)
			var output strings.Builder
			if code := run(t.Context(), args, &output, &output); code != exitError {
				t.Errorf("exit code = %d, want %d", code, exitError)
			}
			if !strings.Contains(output.String(), tt.want) {
				t.Errorf("output = %q, want it to contain %q", output.String(), tt.want)
			}
			if _, err := os.Stat("runs"); !os.IsNotExist(err) {
				t.Errorf("a run directory was created: %v", err)
			}
		})
	}
}

func TestExitCode(t *testing.T) {
	tests := []struct {
		verdicts []verify.Verdict
		want     int
	}{
		{[]verify.Verdict{verify.Pass, verify.Pass}, exitOK},
		{[]verify.Verdict{verify.Fail, verify.Pass}, exitFail},
		{[]verify.Verdict{verify.Pass, verify.Inconclusive}, exitError},
		{[]verify.Verdict{verify.Inconclusive, verify.Fail}, exitFail},
		{[]verify.Verdict{""}, exitError},
	}
	for _, tt := range tests {
		var results []verify.CandidateResult
		for _, verdict := range tt.verdicts {
			results = append(results, verify.CandidateResult{Decision: verify.Decision{Verdict: verdict}})
		}
		if got := exitCode(results); got != tt.want {
			t.Errorf("exitCode(%v) = %d, want %d", tt.verdicts, got, tt.want)
		}
	}
}
