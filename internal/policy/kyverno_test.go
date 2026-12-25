package policy

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"
)

func testPod() *corev1.Pod {
	return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "demo-1", Namespace: "test", UID: "uid-1"}}
}

// fakeKyverno installs a shell script as the CLI. It answers "apply" with the
// given commands. The tests here do not run in parallel, because a script that
// is still being written cannot be started.
func fakeKyverno(t *testing.T, apply string) *Kyverno {
	t.Helper()
	dir := t.TempDir()
	binary := filepath.Join(dir, "kyverno")
	script := fmt.Sprintf("#!/bin/sh\nif [ \"$1\" = version ]; then echo 'Version: %s'; exit; fi\n%s\n", KyvernoVersion, apply)
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	k, err := NewKyverno(t.Context(), binary)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := k.Close(); err != nil {
			t.Error(err)
		}
	})
	return k
}

// goodReport passes every policy.
func goodReport(k *Kyverno) *report {
	r := &report{APIVersion: "openreports.io/v1alpha1", Kind: "ClusterReport"}
	for _, name := range k.policies {
		r.Results = append(r.Results, reportResult{
			Policy: name, Result: "pass", Message: "success",
			Resources: []corev1.ObjectReference{{Kind: "Pod", Name: "demo-1", UID: "uid-1"}},
		})
	}
	return r
}

// answer makes the fake CLI print the report and exit with the code.
func answer(t *testing.T, r any, code int) string {
	t.Helper()
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "report.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("cat '%s'; exit %d", path, code)
}

func TestEvaluateReadsCompleteReport(t *testing.T) {
	r := goodReport(fakeKyverno(t, ""))
	r.Results[3].Result, r.Results[3].Message = "fail", "not allowed"
	k := fakeKyverno(t, answer(t, r, 1))
	findings, err := k.Evaluate(t.Context(), testPod())
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != len(k.policies) {
		t.Fatalf("got %d findings for %d policies", len(findings), len(k.policies))
	}
	for i, finding := range findings {
		want := Finding{Policy: k.policies[i]}
		if i == 3 {
			want.Violated, want.Message = true, "not allowed"
		}
		if finding != want {
			t.Errorf("finding %d = %+v, want %+v", i, finding, want)
		}
	}
}

func TestEvaluateRejectsUnclearAnswers(t *testing.T) {
	changed := func(change func(*report)) *report {
		r := goodReport(fakeKyverno(t, ""))
		change(r)
		return r
	}
	good := changed(func(*report) {})
	result := func(value string) *report {
		return changed(func(r *report) { r.Results[0].Result, r.Results[0].Message = value, "details" })
	}
	tests := []struct {
		name  string
		apply string
		want  string
	}{
		// The real CLI does this when it finds no policy or no Pod.
		{"no output and exit code 0", "exit 0", "no output"},
		{"no output and exit code 1", "echo 'cannot compile' >&2; exit 1", "cannot compile"},
		{"other exit code", answer(t, good, 2), "exit status 2"},
		{"exit code 1 without a violation", answer(t, good, 1), "reported no violation"},
		{"killed", "kill -9 $$", "killed"},
		{"not JSON", "echo 'Applying 20 policies'", "decode"},
		{"cut off", "printf '{\"kind\":\"ClusterReport\"'", "decode"},
		{"another kind", answer(t, changed(func(r *report) { r.Kind = "PolicyReport" }), 0), "unexpected kind"},
		{"another API version", answer(t, changed(func(r *report) { r.APIVersion = "openreports.io/v2" }), 0), "unexpected kind"},
		{"no results", answer(t, changed(func(r *report) { r.Results = nil }), 0), "has no result"},
		{"one policy missing", answer(t, changed(func(r *report) { r.Results = r.Results[1:] }), 0), "disallow-capabilities has no result"},
		{"one policy twice", answer(t, changed(func(r *report) { r.Results[1] = r.Results[0] }), 0), "more than one result"},
		{"unknown policy", answer(t, changed(func(r *report) { r.Results[0].Policy = "mine" }), 0), "unknown policy"},
		{"another Pod", answer(t, changed(func(r *report) { r.Results[5].Resources[0].UID = "uid-2" }), 0), "not about the Pod"},
		{"another object", answer(t, changed(func(r *report) { r.Results[5].Resources[0].Kind = "Deployment" }), 0), "not about the Pod"},
		{"no Pod", answer(t, changed(func(r *report) { r.Results[5].Resources = nil }), 0), "not about the Pod"},
		{"policy error", answer(t, result("error"), 1), `ended with "error": details`},
		{"policy skipped", answer(t, result("skip"), 0), `ended with "skip"`},
		{"policy warning", answer(t, result("warn"), 0), `ended with "warn"`},
		{"no result value", answer(t, result(""), 0), `ended with ""`},
		{"too much output", "head -c 5000000 /dev/zero", "more than"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			k := fakeKyverno(t, tt.apply)
			findings, err := k.Evaluate(t.Context(), testPod())
			if err == nil || findings != nil {
				t.Fatalf("findings = %v, error = %v; want only an error", findings, err)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want %q in it", err, tt.want)
			}
		})
	}
}

func TestEvaluateStopsHangingCLI(t *testing.T) {
	k := fakeKyverno(t, "sleep 60")
	k.timeout = 100 * time.Millisecond
	start := time.Now()
	_, err := k.Evaluate(t.Context(), testPod())
	if err == nil || !strings.Contains(err.Error(), "did not finish") {
		t.Errorf("error = %v, want a timeout", err)
	}
	// Waiting for the output of a surviving child would take a second more.
	if took := time.Since(start); took > time.Second {
		t.Errorf("stopping took %s", took)
	}
}

// TestCLILearnsNothingAboutUs makes sure that the user's kubeconfig or the
// operator's own API server never reach the CLI.
func TestCLILearnsNothingAboutUs(t *testing.T) {
	t.Setenv("KUBECONFIG", "/home/user/.kube/config")
	t.Setenv("KUBERNETES_SERVICE_HOST", "10.0.0.1")
	k := fakeKyverno(t, `echo "[$KUBECONFIG][$KUBERNETES_SERVICE_HOST][$HOME]" >&2; exit 2`)
	if _, err := k.Evaluate(t.Context(), testPod()); err == nil || !strings.Contains(err.Error(), "[][][/nonexistent]") {
		t.Errorf("the CLI saw %v", err)
	}
}

func TestNewKyvernoRefusesBadSetup(t *testing.T) {
	good, dir := fakeKyverno(t, "").binary, t.TempDir()
	old := filepath.Join(dir, "old")
	if err := os.WriteFile(old, []byte("#!/bin/sh\necho 'Version: v1.19.0'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	tests := []struct{ name, binary, temp, want string }{
		{"no CLI", filepath.Join(dir, "missing"), dir, "no such file"},
		{"another version", old, dir, "is required"},
		{"nowhere to write", good, filepath.Join(dir, "missing"), "policy directory"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("TMPDIR", tt.temp)
			if k, err := NewKyverno(t.Context(), tt.binary); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, %v; want an error with %q", k, err, tt.want)
			}
		})
	}
}

func TestCloseDeletesThePolicies(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	k := fakeKyverno(t, "")
	if files, err := os.ReadDir(k.dir); err != nil || len(files) != len(k.policies) {
		t.Fatalf("found %d files, %v; want %d policies", len(files), err, len(k.policies))
	}
	if err := k.Close(); err != nil {
		t.Fatal(err)
	}
	if left, err := os.ReadDir(temp); err != nil || len(left) > 0 {
		t.Errorf("left behind: %v, %v", left, err)
	}
}

// TestOneEvaluationAtATime starts several at once. The fake CLI fails if another
// one is still running.
func TestOneEvaluationAtATime(t *testing.T) {
	r := goodReport(fakeKyverno(t, ""))
	lock := filepath.Join(t.TempDir(), "lock")
	k := fakeKyverno(t, fmt.Sprintf("mkdir '%[1]s' || exit 3; sleep 0.05; rmdir '%[1]s'; %[2]s", lock, answer(t, r, 0)))
	var group sync.WaitGroup
	for range 4 {
		group.Go(func() {
			if _, err := k.Evaluate(t.Context(), testPod()); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()

	k.turn <- struct{}{} // somebody else never finishes
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := k.Evaluate(ctx, testPod()); err == nil || !strings.Contains(err.Error(), "wait for another evaluation") {
		t.Errorf("error = %v, want the wait to end with its context", err)
	}
}

func TestTargets(t *testing.T) {
	k := fakeKyverno(t, "")
	for _, name := range targets {
		if !slices.Contains(k.policies, name) || CheckTarget(name) != nil {
			t.Errorf("target %s is not a usable policy", name)
		}
	}
	for _, name := range []string{"", "disallow-host-path", "Require-RO-Rootfs"} {
		if err := CheckTarget(name); err == nil {
			t.Errorf("target %q was accepted", name)
		}
	}
}

// TestSet pins the exact policies. A different checksum means that a file was
// changed, which must only happen together with the commit in the README.
func TestSet(t *testing.T) {
	const want = "Kyverno v1.20.0 with 20 policies, SHA-256 7fb9dcf3300a8f20021a1d805ea26c5904f79342023d14c86982ec105353b732"
	if got := fakeKyverno(t, "").Set(); got != want {
		t.Errorf("set = %q, want %q", got, want)
	}
}

// TestPolicyFiles checks what the code relies on: a file is named after its
// policy, and no policy can reach outside the Pod that it judges.
func TestPolicyFiles(t *testing.T) {
	k := fakeKyverno(t, "")
	if len(k.policies) != 20 {
		t.Errorf("got %d policies, want 20", len(k.policies))
	}
	for _, name := range k.policies {
		data, err := os.ReadFile(filepath.Join(k.dir, name+".yaml"))
		if err != nil {
			t.Fatal(err)
		}
		var policy struct {
			APIVersion string
			Kind       string
			Metadata   metav1.ObjectMeta
		}
		if err := yaml.Unmarshal(data, &policy); err != nil {
			t.Fatal(err)
		}
		if policy.APIVersion != "policies.kyverno.io/v1" || policy.Kind != "ValidatingPolicy" || policy.Metadata.Name != name {
			t.Errorf("%s.yaml holds %s %s %q", name, policy.APIVersion, policy.Kind, policy.Metadata.Name)
		}
		for _, call := range []string{"http.", "resource.", "globalContext.", "image("} {
			if strings.Contains(string(data), call) {
				t.Errorf("%s uses %q", name, call)
			}
		}
	}
}
