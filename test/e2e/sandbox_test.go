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
	"strings"
	"testing"
	"time"

	"github.com/fahrimert/kube-verdict-2/internal/sandbox"
)

const (
	demoImage = "kube-verdict-2/demo:dev"
	// killedRunEnv makes the test binary act as a runner that will be killed.
	killedRunEnv = "KUBE_VERDICT_2_KILLED_RUN"
	runsDirEnv   = "KUBE_VERDICT_2_RUNS_DIR"
)

var (
	repoRoot = must(filepath.Abs("../.."))
	kindPath = filepath.Join(repoRoot, "bin", "kind")
)

func must[T any](value T, err error) T {
	if err != nil {
		log.Fatal(err)
	}
	return value
}

// TestMain checks the promise that matters most: the user's own kubeconfig and
// clusters are the same before and after all tests.
func TestMain(m *testing.M) {
	if runID := os.Getenv(killedRunEnv); runID != "" {
		_, err := sandbox.Create(context.Background(), config(os.Getenv(runsDirEnv)), runID)
		log.Fatalf("the runner was not killed in time: %v", err)
	}
	before := machineState()
	code := m.Run()
	if after := machineState(); after != before {
		log.Printf("machine state changed\nbefore: %s\nafter:  %s", before, after)
		code = 1
	}
	os.Exit(code)
}

func machineState() string {
	clusters := must(exec.Command(kindPath, "get", "clusters").Output())
	kubeconfig, err := os.ReadFile(filepath.Join(must(os.UserHomeDir()), ".kube", "config"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Fatal(err)
	}
	return fmt.Sprintf("kubeconfig %x, clusters %q", sha256.Sum256(kubeconfig), clusters)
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

func TestSandboxLifecycle(t *testing.T) {
	t.Parallel()
	runsDir, runID := t.TempDir(), sandbox.NewRunID(time.Now())
	box, err := sandbox.Create(t.Context(), config(runsDir), runID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = box.Delete(context.Background()) })

	if err := box.LoadImage(t.Context(), demoImage); err != nil {
		t.Fatal(err)
	}
	images, err := exec.Command("docker", "exec", nodeContainer(t, runID), "crictl", "images").CombinedOutput()
	if err != nil || !strings.Contains(string(images), "kube-verdict-2/demo") {
		t.Errorf("the demo image is not in the cluster: %v\n%s", err, images)
	}

	if err := box.Delete(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertGone(t, runID, runsDir)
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
	t.Cleanup(func() { _ = sandbox.Cleanup(context.Background(), config(runsDir), runID) })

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

	cli := filepath.Join(t.TempDir(), "kube-verdict-2")
	if out, err := exec.Command("go", "build", "-o", cli, "../../cmd/kube-verdict-2").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	cleanup := func(args ...string) string {
		args = append([]string{"cleanup", "--runs-dir", runsDir, "--kind", kindPath}, args...)
		out, err := exec.Command(cli, args...).CombinedOutput()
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
