//go:build e2e

// Package e2e runs KubeVerdict against real Kind clusters on this machine.
package e2e

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr"
	ctrllog "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/fahrimert/kube-verdict-2/internal/sandbox"
)

const (
	demoImage     = "kube-verdict-2/demo:dev"
	demoRootImage = "kube-verdict-2/demo-root:dev"
	// killedRunEnv makes the test binary act as a runner that will be killed.
	killedRunEnv = "KUBE_VERDICT_2_KILLED_RUN"
	runsDirEnv   = "KUBE_VERDICT_2_RUNS_DIR"
	// kindPathEnv hands the recording Kind wrapper to that second process.
	kindPathEnv = "KUBE_VERDICT_2_KIND"
)

var (
	repoRoot = must(filepath.Abs("../.."))
	kindPath = filepath.Join(repoRoot, "bin", "kind")
	// cliPath is built by 'make e2e'.
	cliPath = filepath.Join(repoRoot, "bin", "kube-verdict-2")
)

func must[T any](value T, err error) T {
	if err != nil {
		log.Fatal(err)
	}
	return value
}

// TestMain checks the promise that matters most: whatever the tests do, only
// our own clusters are created or deleted, and the user's kubeconfig stays the
// same. It looks at the Kind commands we ran, not at the list of clusters,
// because other programs may use Kind at the same time.
func TestMain(m *testing.M) {
	if runID := os.Getenv(killedRunEnv); runID != "" {
		kindPath = os.Getenv(kindPathEnv)
		_, err := sandbox.Create(context.Background(), config(os.Getenv(runsDirEnv)), runID)
		log.Fatalf("the runner was not killed in time: %v", err)
	}

	// Without this, the library prints a stack trace about its unused log.
	ctrllog.SetLogger(logr.Discard())
	dir := must(os.MkdirTemp("", "kube-verdict-2-e2e-"))
	calls := filepath.Join(dir, "calls")
	wrapper := fmt.Sprintf("#!/bin/sh\necho \"$*\" >> %q\nexec %q \"$@\"\n", calls, kindPath)
	kindPath = filepath.Join(dir, "kind")
	if err := errors.Join(os.WriteFile(kindPath, []byte(wrapper), 0o700), os.Setenv(kindPathEnv, kindPath)); err != nil {
		log.Fatal(err)
	}

	before := userKubeconfig()
	code := m.Run()
	recorded := string(must(os.ReadFile(calls)))
	problems := foreignCalls(recorded)
	if userKubeconfig() != before {
		problems = append(problems, "the user's kubeconfig changed")
	}
	for _, cluster := range strings.Fields(string(must(exec.Command(kindPath, "get", "clusters").Output()))) {
		// The user may have an installation of their own.
		if strings.Contains(recorded, "create cluster --name "+cluster+" ") {
			problems = append(problems, "cluster left behind: "+cluster)
		}
	}
	for _, problem := range problems {
		log.Print(problem)
		code = 1
	}
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func userKubeconfig() [sha256.Size]byte {
	data, err := os.ReadFile(filepath.Join(must(os.UserHomeDir()), ".kube", "config"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Fatal(err)
	}
	return sha256.Sum256(data)
}

var ownCall = regexp.MustCompile(`^(create|delete) cluster --name kube-verdict-2-` +
	`([0-9]{8}-[0-9]{6}-[0-9a-f]{6}|e2e[0-9a-f]{6}-(control|sandbox)) .*--kubeconfig \S+/kubeconfig\b`)

// foreignCalls returns the changing Kind commands that do not name a cluster of
// these tests and a kubeconfig of its own. No changing command at all is a problem
// too, because then nothing was recorded.
func foreignCalls(calls string) []string {
	var foreign []string
	changing := 0
	for line := range strings.Lines(calls) {
		if !strings.HasPrefix(line, "create ") && !strings.HasPrefix(line, "delete ") {
			continue
		}
		changing++
		if !ownCall.MatchString(line) {
			foreign = append(foreign, "Kind command outside our own clusters: "+strings.TrimSpace(line))
		}
	}
	if changing == 0 {
		foreign = append(foreign, "no Kind commands were recorded")
	}
	log.Printf("checked %d create and delete commands", changing)
	return foreign
}

func TestForeignCalls(t *testing.T) {
	t.Parallel()
	const own = "delete cluster --name kube-verdict-2-20261222-120000-abc123 --kubeconfig /tmp/runs/x/kubeconfig\n"
	tests := []struct {
		name, calls string
		want        int
	}{
		{"own cluster", "version --quiet\nget clusters\n" + own, 0},
		{"test installation", "create cluster --name kube-verdict-2-e2eabc123-control --kubeconfig /tmp/runs/x/kubeconfig\n", 0},
		{"the user's own installation", own + "delete cluster --name kube-verdict-2-local-control --kubeconfig /tmp/runs/x/kubeconfig\n", 1},
		{"someone else's cluster", own + "delete cluster --name k8s-lab --kubeconfig /tmp/runs/x/kubeconfig\n", 1},
		{"no kubeconfig given", own + "delete cluster --name kube-verdict-2-20261222-120000-abc123\n", 1},
		{"all clusters", own + "delete clusters --all\n", 1},
		{"nothing recorded", "get clusters\n", 1},
	}
	for _, tt := range tests {
		if got := foreignCalls(tt.calls); len(got) != tt.want {
			t.Errorf("%s: got %q, want %d problems", tt.name, got, tt.want)
		}
	}
}

func config(runsDir string) sandbox.Config {
	return sandbox.Config{KindPath: kindPath, RunsDir: runsDir, Log: log.Writer()}
}

// nodeContainer returns the ID of the cluster's node container, or "".
func nodeContainer(t *testing.T, runID string) string {
	t.Helper()
	out, err := exec.Command("docker", "ps", "--all", "--quiet", "--filter", "label=io.x-k8s.kind.cluster=kube-verdict-2-"+runID).Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func waitForNodeContainer(t *testing.T, runID string) {
	t.Helper()
	for range 300 {
		if nodeContainer(t, runID) != "" {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("the node container never appeared")
}

func assertGone(t *testing.T, runID, runsDir string) {
	t.Helper()
	if id := nodeContainer(t, runID); id != "" {
		t.Errorf("node container %s is still there", id)
	}
	if _, err := os.Stat(filepath.Join(runsDir, runID, "kubeconfig")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the run's kubeconfig is still there: %v", err)
	}
	if runs, err := sandbox.Leftovers(config(runsDir)); err != nil || len(runs) != 0 {
		t.Errorf("leftovers = %v, %v; want none", runs, err)
	}
}

// deleteLeftovers keeps a failed test from leaving a cluster behind.
func deleteLeftovers(t *testing.T, runsDir string) {
	runs, err := sandbox.Leftovers(config(runsDir))
	if err != nil {
		t.Error(err)
	}
	for _, runID := range runs {
		if err := sandbox.Cleanup(context.Background(), config(runsDir), runID); err != nil {
			t.Error(err)
		}
	}
}

// TestInterruptedCreate covers Ctrl-C: the runner is still alive and has to
// clean up after itself.
func TestInterruptedCreate(t *testing.T) {
	t.Parallel()
	runsDir, runID := t.TempDir(), sandbox.NewRunID(time.Now())
	ctx, interrupt := context.WithCancel(t.Context())
	defer interrupt()
	result := make(chan error, 1)
	go func() {
		_, err := sandbox.Create(ctx, config(runsDir), runID)
		result <- err
	}()
	waitForNodeContainer(t, runID)
	interrupt()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	assertGone(t, runID, runsDir)
}

// TestKilledRunner covers a runner that dies without a chance to clean up. The
// cleanup command has to find and remove what it left behind.
func TestKilledRunner(t *testing.T) {
	t.Parallel()
	runsDir, runID := t.TempDir(), sandbox.NewRunID(time.Now())
	t.Cleanup(func() { deleteLeftovers(t, runsDir) })

	runner := exec.Command(os.Args[0])
	runner.Env = append(os.Environ(), killedRunEnv+"="+runID, runsDirEnv+"="+runsDir)
	if err := runner.Start(); err != nil {
		t.Fatal(err)
	}
	waitForNodeContainer(t, runID)
	if err := runner.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = runner.Wait()
	if nodeContainer(t, runID) == "" {
		t.Fatal("nothing was left behind, so this test proves nothing")
	}

	cleanup := func(args ...string) string {
		args = append([]string{"cleanup", "--runs-dir", runsDir, "--kind", kindPath}, args...)
		out, err := exec.Command(cliPath, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("cleanup: %v\n%s", err, out)
		}
		return string(out)
	}
	if out := cleanup(); !strings.Contains(out, runID) {
		t.Errorf("cleanup does not list the killed run:\n%s", out)
	}
	cleanup("--run-id", runID)
	assertGone(t, runID, runsDir)
}
