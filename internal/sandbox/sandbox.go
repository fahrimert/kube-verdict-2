// Package sandbox creates throwaway Kind clusters and deletes only the ones it
// created itself.
//
// A Kind node is a privileged container that shares the host kernel. It keeps
// experiments apart from other clusters, but it is not a security boundary for
// untrusted code.
package sandbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

const (
	// KindVersion is the only Kind version this package runs. The node image
	// below was built for it.
	KindVersion = "0.33.0"
	// NodeImage is pinned by digest so that every run uses the same Kubernetes.
	NodeImage = "kindest/node:v1.36.4@sha256:099e049362a1526b2db71494e1947aae99bd16290d7c895f2b7ea312e3cbfaed"

	clusterPrefix = "kube-verdict-2-"
	createTimeout = 3 * time.Minute
	readyTimeout  = 2 * time.Minute
	deleteTimeout = time.Minute
	// deleteAttempts covers a node container that Docker was still creating
	// when an interrupted run was cleaned up.
	deleteAttempts = 5
	minFreeBytes   = 5 << 30
)

// Config tells the package where to find Kind and where to keep run data.
type Config struct {
	// KindPath is the Kind binary.
	KindPath string
	// RunsDir holds one directory per run.
	RunsDir string
	// Log receives short progress messages.
	Log io.Writer
}

func (c Config) logf(format string, args ...any) {
	_, _ = fmt.Fprintf(c.Log, format+"\n", args...)
}

func (c Config) runDir(runID string) string { return filepath.Join(c.RunsDir, runID) }

func (c Config) kubeconfig(runID string) string {
	return filepath.Join(c.runDir(runID), "kubeconfig")
}

// Sandbox is a running test cluster that was confirmed to be ours.
type Sandbox struct {
	RunID   string
	Cluster string
	// REST connects to the test cluster only.
	REST *rest.Config

	cfg Config
}

// Create starts a new cluster for runID. If anything fails, including a
// cancelled ctx, it removes what it had created before returning.
func Create(ctx context.Context, cfg Config, runID string) (*Sandbox, error) {
	if err := validateRunID(runID); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, createTimeout)
	defer cancel()
	if err := preflight(ctx, cfg); err != nil {
		return nil, fmt.Errorf("preflight: %w", err)
	}

	cluster := ClusterName(runID)
	exists, err := clusterExists(ctx, cfg, cluster)
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, fmt.Errorf("cluster %s already exists and was not created by this run", cluster)
	}
	// The record comes first: if this process dies right after, Cleanup still
	// knows that the cluster is ours.
	if err := writeNewRecord(cfg, runID); err != nil {
		return nil, err
	}

	cfg.logf("creating test cluster %s", cluster)
	restConfig, err := start(ctx, cfg, runID)
	if err != nil {
		cfg.logf("creating the test cluster failed, cleaning up")
		return nil, errors.Join(err, destroy(ctx, cfg, runID))
	}
	cfg.logf("test cluster is ready")
	return &Sandbox{RunID: runID, Cluster: cluster, REST: restConfig, cfg: cfg}, nil
}

// Open connects to a cluster that an earlier call of Create left running.
func Open(ctx context.Context, cfg Config, runID string) (*Sandbox, error) {
	exists, err := Recorded(cfg, runID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, fmt.Errorf("cluster %s: %w", ClusterName(runID), ErrNotOwned)
	}
	restConfig, err := connect(ctx, cfg, runID)
	if err != nil {
		return nil, err
	}
	return &Sandbox{RunID: runID, Cluster: ClusterName(runID), REST: restConfig, cfg: cfg}, nil
}

func start(ctx context.Context, cfg Config, runID string) (*rest.Config, error) {
	_, err := run(ctx, cfg.KindPath, "create", "cluster",
		"--name", ClusterName(runID),
		"--image", NodeImage,
		"--kubeconfig", cfg.kubeconfig(runID),
		"--wait", readyTimeout.String())
	if err != nil {
		return nil, fmt.Errorf("create cluster: %w", err)
	}
	return connect(ctx, cfg, runID)
}

// connect confirms that the kubeconfig of runID leads to its own cluster.
func connect(ctx context.Context, cfg Config, runID string) (*rest.Config, error) {
	cluster := ClusterName(runID)
	restConfig, err := loadKubeconfig(cfg.kubeconfig(runID), cluster)
	if err != nil {
		return nil, fmt.Errorf("verify cluster: %w", err)
	}
	client, err := kubernetes.NewForConfig(restConfig)
	if err != nil {
		return nil, fmt.Errorf("verify cluster: %w", err)
	}
	if err := verifyNodes(ctx, client, cluster); err != nil {
		return nil, fmt.Errorf("verify cluster: %w", err)
	}
	return restConfig, nil
}

// RequireImage fails if the local Docker does not have the image.
func RequireImage(ctx context.Context, image string) error {
	if _, err := run(ctx, "docker", "image", "inspect", "--format", "{{.Id}}", image); err != nil {
		return fmt.Errorf("find image %s: %w", image, err)
	}
	return nil
}

// LoadImage copies a local Docker image into the cluster.
//
// It loads a single-platform archive because "kind load docker-image" is
// unreliable with Docker's containerd image store (kind issue 3795).
func (s *Sandbox) LoadImage(ctx context.Context, image string) error {
	archive := filepath.Join(s.cfg.runDir(s.RunID), "image.tar")
	defer func() { _ = os.Remove(archive) }()
	s.cfg.logf("loading image %s", image)
	if _, err := run(ctx, "docker", "save", "--platform", "linux/"+runtime.GOARCH, "--output", archive, image); err != nil {
		return fmt.Errorf("save image %s: %w", image, err)
	}
	if _, err := run(ctx, s.cfg.KindPath, "load", "image-archive", archive, "--name", s.Cluster); err != nil {
		return fmt.Errorf("load image %s: %w", image, err)
	}
	return nil
}

// Kubeconfig returns the path of the file that gives access to this cluster.
func (s *Sandbox) Kubeconfig() string { return s.cfg.kubeconfig(s.RunID) }

// InternalServer is the API server address for other containers in Kind's
// Docker network. It does not work from this machine.
func (s *Sandbox) InternalServer() string {
	return "https://" + s.Cluster + "-control-plane:6443"
}

// Delete removes the cluster. It also works after ctx was cancelled.
func (s *Sandbox) Delete(ctx context.Context) error {
	return Cleanup(ctx, s.cfg, s.RunID)
}

// Cleanup removes the cluster of an earlier run, for example one that was
// killed. It refuses run IDs without an ownership record and is safe to repeat.
func Cleanup(ctx context.Context, cfg Config, runID string) error {
	if err := validateRunID(runID); err != nil {
		return err
	}
	if _, err := readRecord(cfg, runID); err != nil {
		return err
	}
	cfg.logf("deleting test cluster %s", ClusterName(runID))
	if err := destroy(ctx, cfg, runID); err != nil {
		return err
	}
	cfg.logf("test cluster is gone")
	return nil
}

// destroy deletes the cluster and confirms it stays away. The caller must have
// established ownership.
func destroy(ctx context.Context, cfg Config, runID string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), deleteTimeout)
	defer cancel()
	cluster := ClusterName(runID)
	for range deleteAttempts {
		_, err := run(ctx, cfg.KindPath, "delete", "cluster", "--name", cluster, "--kubeconfig", cfg.kubeconfig(runID))
		if err != nil {
			return fmt.Errorf("delete cluster %s: %w", cluster, err)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("delete cluster %s: %w", cluster, ctx.Err())
		case <-time.After(time.Second):
		}
		exists, err := clusterExists(ctx, cfg, cluster)
		if err != nil {
			return err
		}
		if !exists {
			if err := os.Remove(cfg.kubeconfig(runID)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("remove kubeconfig: %w", err)
			}
			return markDeleted(cfg, runID)
		}
	}
	return fmt.Errorf("cluster %s still exists after %d delete attempts", cluster, deleteAttempts)
}

func clusterExists(ctx context.Context, cfg Config, cluster string) (bool, error) {
	out, err := run(ctx, cfg.KindPath, "get", "clusters")
	if err != nil {
		return false, fmt.Errorf("list clusters: %w", err)
	}
	return slices.Contains(strings.Fields(out), cluster), nil
}

// preflight checks the machine before anything is created.
func preflight(ctx context.Context, cfg Config) error {
	version, err := run(ctx, cfg.KindPath, "version", "--quiet")
	if err != nil {
		return fmt.Errorf("run kind (install it with 'make tools'): %w", err)
	}
	if got := strings.TrimSpace(version); got != KindVersion {
		return fmt.Errorf("kind version is %q, want %q; run 'make tools'", got, KindVersion)
	}

	endpoint, err := run(ctx, "docker", "context", "inspect", "--format", "{{.Endpoints.docker.Host}}")
	if err != nil {
		return err
	}
	if host := strings.TrimSpace(endpoint); !strings.HasPrefix(host, "unix://") {
		return fmt.Errorf("docker endpoint %q is not local", host)
	}

	root, err := run(ctx, "docker", "info", "--format", "{{.DockerRootDir}}")
	if err != nil {
		return err
	}
	var disk syscall.Statfs_t
	if err := syscall.Statfs(strings.TrimSpace(root), &disk); err != nil {
		return fmt.Errorf("check free disk space of %s: %w", strings.TrimSpace(root), err)
	}
	if free := disk.Bavail * uint64(disk.Bsize); free < minFreeBytes {
		return fmt.Errorf("docker has %d MiB of free disk space, want at least %d MiB", free>>20, minFreeBytes>>20)
	}
	return nil
}
