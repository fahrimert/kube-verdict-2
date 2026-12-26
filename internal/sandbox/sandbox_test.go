package sandbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	testRunID   = "20261222-120000-abc123"
	testCluster = "kube-verdict-2-" + testRunID
)

// TestMain puts a fake docker first in PATH, so unit tests never reach the
// real one, and sets the variables that must not leak into Kind.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "kube-verdict-2-test-")
	if err != nil {
		log.Fatal(err)
	}
	script := `#!/bin/sh
case "$1" in
context) echo "${FAKE_DOCKER_HOST:-unix:///var/run/docker.sock}" ;;
info) echo / ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o700); err != nil {
		log.Fatal(err)
	}
	for key, value := range map[string]string{
		"PATH":                         dir + ":" + os.Getenv("PATH"),
		"KUBECONFIG":                   "/must/not/be/used",
		"KIND_EXPERIMENTAL_PROVIDER":   "podman",
		"KIND_CLUSTER_NAME":            "someone-elses-cluster",
		"KIND_EXPERIMENTAL_DOCKER_NET": "other",
		"ANTHROPIC_API_KEY":            "test-key",
	} {
		if err := os.Setenv(key, value); err != nil {
			log.Fatal(err)
		}
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// fakeKind imitates the Kind commands the package uses. It keeps its cluster
// list in a file and logs every call.
type fakeKind struct {
	dir string
	cfg Config
}

func newFakeKind(t *testing.T, create, remove string) fakeKind {
	t.Helper()
	dir := t.TempDir()
	script := fmt.Sprintf(`#!/bin/sh
cd %q
echo "$*" >> calls
env | grep -E '^(KUBECONFIG|KIND_|ANTHROPIC_)' >> env
case "$1" in
version) cat version ;;
get) cat clusters ;;
create) echo %s >> clusters; %s ;;
delete) %s ;;
esac
`, dir, testCluster, create, remove)
	for name, content := range map[string]string{"kind": script, "version": KindVersion, "clusters": "someone-elses-cluster\n", "calls": "", "env": ""} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return fakeKind{dir, Config{KindPath: filepath.Join(dir, "kind"), RunsDir: filepath.Join(dir, "runs"), Log: io.Discard}}
}

const removeCluster = `grep -vx "$4" clusters > rest; mv rest clusters`

func (f fakeKind) read(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// calls returns the logged calls that start with the given subcommand.
func (f fakeKind) calls(t *testing.T, subcommand string) []string {
	t.Helper()
	var calls []string
	for line := range strings.Lines(f.read(t, "calls")) {
		if strings.HasPrefix(line, subcommand) {
			calls = append(calls, strings.TrimSpace(line))
		}
	}
	return calls
}

func (f fakeKind) assertCleanedUp(t *testing.T) {
	t.Helper()
	if got := f.read(t, "clusters"); got != "someone-elses-cluster\n" {
		t.Errorf("clusters left = %q, want only someone else's", got)
	}
	if runs, err := Leftovers(f.cfg); err != nil || len(runs) != 0 {
		t.Errorf("leftovers = %v, %v; want none", runs, err)
	}
}

func TestCreateFailureCleansUp(t *testing.T) {
	t.Parallel()
	kind := newFakeKind(t, "echo 'no space left' >&2; exit 1", removeCluster)
	_, err := Create(t.Context(), kind.cfg, testRunID)
	if err == nil || !strings.Contains(err.Error(), "no space left") {
		t.Fatalf("error = %v, want Kind's own message", err)
	}
	kind.assertCleanedUp(t)
}

func TestCreateRejectsClusterItCannotVerify(t *testing.T) {
	t.Parallel()
	// Kind reports success but leaves no kubeconfig to check.
	kind := newFakeKind(t, "true", removeCluster)
	if _, err := Create(t.Context(), kind.cfg, testRunID); err == nil || !strings.Contains(err.Error(), "verify cluster") {
		t.Fatalf("error = %v, want a verification error", err)
	}
	kind.assertCleanedUp(t)
}

func TestCancelledCreateCleansUp(t *testing.T) {
	t.Parallel()
	kind := newFakeKind(t, "touch started; sleep 60", removeCluster)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(filepath.Join(kind.dir, "started")); err == nil {
				cancel()
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	begin := time.Now()
	if _, err := Create(ctx, kind.cfg, testRunID); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(begin); elapsed > 20*time.Second {
		t.Errorf("cancelling took %s", elapsed)
	}
	kind.assertCleanedUp(t)
}

func TestKindNeverSeesTheUsersSettings(t *testing.T) {
	t.Parallel()
	kind := newFakeKind(t, "exit 1", removeCluster)
	_, _ = Create(t.Context(), kind.cfg, testRunID)

	for line := range strings.Lines(kind.read(t, "env")) {
		if line != "KIND_EXPERIMENTAL_PROVIDER=docker\n" {
			t.Errorf("Kind received %q", line)
		}
	}
	want := "--kubeconfig " + kind.cfg.kubeconfig(testRunID)
	changing := append(kind.calls(t, "create"), kind.calls(t, "delete")...)
	if len(changing) != 2 {
		t.Fatalf("calls = %q, want one create and one delete", changing)
	}
	for _, call := range changing {
		if !strings.Contains(call, want) || !strings.Contains(call, "--name "+testCluster) {
			t.Errorf("call %q lacks the run's own kubeconfig or cluster name", call)
		}
	}
}

func TestCreateRefusesExistingCluster(t *testing.T) {
	t.Parallel()
	kind := newFakeKind(t, "true", removeCluster)
	clusters := filepath.Join(kind.dir, "clusters")
	if err := os.WriteFile(clusters, []byte(testCluster+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(t.Context(), kind.cfg, testRunID); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("error = %v, want 'already exists'", err)
	}
	if got := kind.read(t, "clusters"); got != testCluster+"\n" {
		t.Errorf("clusters = %q, the existing one was touched", got)
	}
	// Without a record, a later cleanup cannot delete that cluster either.
	if err := Cleanup(t.Context(), kind.cfg, testRunID); !errors.Is(err, ErrNotOwned) {
		t.Errorf("cleanup error = %v, want ErrNotOwned", err)
	}
}

func TestPreflightStopsBeforeCreating(t *testing.T) {
	t.Run("wrong Kind version", func(t *testing.T) {
		kind := newFakeKind(t, "true", removeCluster)
		if err := os.WriteFile(filepath.Join(kind.dir, "version"), []byte("0.20.0"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := Create(t.Context(), kind.cfg, testRunID)
		assertNothingCreated(t, kind, err, "kind version")
	})
	t.Run("remote Docker", func(t *testing.T) {
		t.Setenv("FAKE_DOCKER_HOST", "tcp://10.0.0.1:2375")
		kind := newFakeKind(t, "true", removeCluster)
		_, err := Create(t.Context(), kind.cfg, testRunID)
		assertNothingCreated(t, kind, err, "not local")
	})
}

func assertNothingCreated(t *testing.T, kind fakeKind, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("error = %v, want it to contain %q", err, want)
	}
	if calls := kind.calls(t, "create"); len(calls) != 0 {
		t.Errorf("create was called: %q", calls)
	}
}

func TestCleanupRefusesWithoutProof(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, runID, record string }{
		{"no record", testRunID, ""},
		{"record of another run", testRunID, `{"runID":"20261222-120000-ffffff","cluster":"kube-verdict-2-20261222-120000-ffffff"}`},
		{"record naming another cluster", testRunID, `{"runID":"` + testRunID + `","cluster":"someone-elses-cluster"}`},
		{"damaged record", testRunID, `{"runID":`},
		{"path outside the runs directory", "../../etc", ""},
		{"empty run ID", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			kind := newFakeKind(t, "true", removeCluster)
			if tt.record != "" {
				if err := os.MkdirAll(kind.cfg.runDir(tt.runID), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(kind.cfg.runDir(tt.runID), recordFile), []byte(tt.record), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := Cleanup(t.Context(), kind.cfg, tt.runID); err == nil {
				t.Error("want an error, got nil")
			}
			if calls := kind.read(t, "calls"); calls != "" {
				t.Errorf("Kind was called: %q", calls)
			}
		})
	}
}

func TestCleanupFinishesAKilledRun(t *testing.T) {
	t.Parallel()
	kind := newFakeKind(t, "true", removeCluster)
	if err := writeNewRecord(kind.cfg, testRunID); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(kind.dir, "clusters"), []byte("someone-elses-cluster\n"+testCluster+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if runs, err := Leftovers(kind.cfg); err != nil || !slices.Equal(runs, []string{testRunID}) {
		t.Fatalf("leftovers = %v, %v; want the killed run", runs, err)
	}
	for range 2 { // the second call shows that cleaning up twice is harmless
		if err := Cleanup(t.Context(), kind.cfg, testRunID); err != nil {
			t.Fatal(err)
		}
		kind.assertCleanedUp(t)
	}
}

func TestCleanupReportsClusterThatStays(t *testing.T) {
	t.Parallel()
	kind := newFakeKind(t, "true", "true")
	if err := writeNewRecord(kind.cfg, testRunID); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(kind.dir, "clusters"), []byte(testCluster+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Cleanup(t.Context(), kind.cfg, testRunID); err == nil || !strings.Contains(err.Error(), "still exists") {
		t.Fatalf("error = %v, want 'still exists'", err)
	}
	if runs, err := Leftovers(kind.cfg); err != nil || len(runs) != 1 {
		t.Fatalf("leftovers = %v, %v; want the run to stay listed", runs, err)
	}
}

func TestNewRunID(t *testing.T) {
	t.Parallel()
	now := time.Now()
	a, b := NewRunID(now), NewRunID(now)
	if a == b {
		t.Errorf("two runs got the same ID %s", a)
	}
	if err := validateRunID(a); err != nil {
		t.Error(err)
	}
}

func TestNamedClusterCanBeCreatedAgain(t *testing.T) {
	t.Parallel()
	const name = "local-control"
	kind := newFakeKind(t, "true", removeCluster)
	assertRecorded := func(want bool) {
		t.Helper()
		if got, err := Recorded(kind.cfg, name); err != nil || got != want {
			t.Errorf("recorded = %t, %v; want %t", got, err, want)
		}
	}
	assertRecorded(false)
	for range 2 {
		if err := writeNewRecord(kind.cfg, name); err != nil {
			t.Fatal(err)
		}
		assertRecorded(true)
		if err := writeNewRecord(kind.cfg, name); !errors.Is(err, os.ErrExist) {
			t.Errorf("error = %v; the record of a running cluster must stay", err)
		}
		if runs, err := Leftovers(kind.cfg); err != nil || len(runs) != 0 {
			t.Errorf("leftovers = %v, %v; an installation is not a leftover", runs, err)
		}
		if err := markDeleted(kind.cfg, name); err != nil {
			t.Fatal(err)
		}
		assertRecorded(false)
	}

	// A run ID stands for one experiment and its evidence, so it stays used.
	if err := errors.Join(writeNewRecord(kind.cfg, testRunID), markDeleted(kind.cfg, testRunID)); err != nil {
		t.Fatal(err)
	}
	if err := writeNewRecord(kind.cfg, testRunID); !errors.Is(err, os.ErrExist) {
		t.Errorf("error = %v; a run ID was used twice", err)
	}
}

func TestOpenRefusesWithoutProof(t *testing.T) {
	t.Parallel()
	kind := newFakeKind(t, "true", removeCluster)
	if _, err := Open(t.Context(), kind.cfg, "local-sandbox"); !errors.Is(err, ErrNotOwned) {
		t.Errorf("error = %v, want ErrNotOwned", err)
	}
	if err := errors.Join(writeNewRecord(kind.cfg, "local-sandbox"), markDeleted(kind.cfg, "local-sandbox")); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(t.Context(), kind.cfg, "local-sandbox"); !errors.Is(err, ErrNotOwned) {
		t.Errorf("deleted cluster: error = %v, want ErrNotOwned", err)
	}
}
