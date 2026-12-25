// Command kube-verdict-2-operator carries out the ValidationRuns of a cluster.
// The workloads run in a second cluster that exists only for tests.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-logr/logr"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	ctrl "sigs.k8s.io/controller-runtime"

	"github.com/fahrimert/kube-verdict-2/internal/controller"
	"github.com/fahrimert/kube-verdict-2/internal/policy"
	"github.com/fahrimert/kube-verdict-2/internal/verify"
)

const (
	pollInterval = time.Second
	// requestTimeout keeps an unreachable test cluster from blocking a run. The
	// other cluster has none, because it would also end every watch.
	requestTimeout = 10 * time.Second
	// The default of 5 requests per second makes runs wait for each other as
	// soon as there are a few of them.
	requestsPerSecond, requestBurst = 50, 100
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := run(ctx, os.Args[1:], os.Stderr)
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		_, _ = fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stderr io.Writer) (err error) {
	flags := flag.NewFlagSet("kube-verdict-2-operator", flag.ContinueOnError)
	flags.SetOutput(stderr)
	kubeconfig := flags.String("kubeconfig", "", "cluster with the ValidationRuns; only needed outside of a Pod")
	sandboxKubeconfig := flags.String("sandbox-kubeconfig", "", "test cluster that the workloads run in (required)")
	sandboxID := flags.String("sandbox-id", "", "ID that the test cluster is marked with (required)")
	lockNamespace := flags.String("lock-namespace", "", "namespace for the lock that lets only one operator work; only needed outside of a Pod")
	kyvernoPath := flags.String("kyverno", "/kyverno", "path to the Kyverno CLI")
	healthAddress := flags.String("health-address", "0", "address for /healthz and /readyz; 0 turns them off")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	if *sandboxKubeconfig == "" || *sandboxID == "" {
		return errors.New("--sandbox-kubeconfig and --sandbox-id are required")
	}

	config, err := controlConfig(*kubeconfig)
	if err != nil {
		return err
	}
	sandboxConfig, err := loadKubeconfig(*sandboxKubeconfig)
	if err != nil {
		return err
	}
	sandboxConfig.Timeout = requestTimeout
	sandboxClient, err := kubernetes.NewForConfig(sandboxConfig)
	if err != nil {
		return fmt.Errorf("create client for the test cluster: %w", err)
	}

	kyverno, err := policy.NewKyverno(ctx, *kyvernoPath)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, kyverno.Close()) }()

	log := logr.FromSlogHandler(slog.NewTextHandler(stderr, nil))
	ctrl.SetLogger(log)
	manager, err := controller.NewManager(config, &controller.Reconciler{
		Sandbox:      controller.Sandbox{Client: sandboxClient, ID: *sandboxID},
		Smoke:        verify.HTTPSmoke,
		Policies:     verify.Policies{Set: kyverno.Set(), Evaluate: kyverno.Evaluate},
		PollInterval: pollInterval,
	}, controller.Options{
		Log:           log,
		LockNamespace: *lockNamespace,
		HealthAddress: *healthAddress,
	})
	if err != nil {
		return err
	}
	return manager.Start(ctx)
}

// controlConfig uses the service account of the operator's Pod unless a file is
// given. It never falls back to the user's own kubeconfig.
func controlConfig(path string) (*rest.Config, error) {
	if path != "" {
		return loadKubeconfig(path)
	}
	config, err := rest.InClusterConfig()
	if errors.Is(err, rest.ErrNotInCluster) {
		return nil, errors.New("not running in a Pod, so --kubeconfig is required")
	}
	if err != nil {
		return nil, fmt.Errorf("read the Pod's service account: %w", err)
	}
	return withLimits(config), nil
}

// loadKubeconfig refuses a file with several contexts instead of guessing which
// cluster was meant.
func loadKubeconfig(path string) (*rest.Config, error) {
	file, err := clientcmd.LoadFromFile(path)
	if err != nil {
		return nil, fmt.Errorf("read kubeconfig: %w", err)
	}
	if len(file.Contexts) != 1 {
		return nil, fmt.Errorf("kubeconfig %s has %d contexts, want a file with exactly one", path, len(file.Contexts))
	}
	config, err := clientcmd.NewDefaultClientConfig(*file, &clientcmd.ConfigOverrides{}).ClientConfig()
	if err != nil {
		return nil, fmt.Errorf("read kubeconfig %s: %w", path, err)
	}
	return withLimits(config), nil
}

func withLimits(config *rest.Config) *rest.Config {
	config.QPS, config.Burst = requestsPerSecond, requestBurst
	return config
}
