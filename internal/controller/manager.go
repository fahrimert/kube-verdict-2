package controller

import (
	"fmt"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/fahrimert/kube-verdict-2/api/v1alpha1"
)

// Options are the settings of the operator process.
type Options struct {
	Log logr.Logger
	// LockNamespace holds the lock that lets only one operator work at a time.
	// Empty means the namespace of the operator's own Pod. The lock cannot be
	// turned off: two operators would overwrite each other's evidence.
	LockNamespace string
	// HealthAddress serves /healthz and /readyz. "0" turns it off.
	HealthAddress string
}

// NewManager prepares the operator. Config leads to the cluster that holds the
// ValidationRuns; the reconciler's own client is set here.
func NewManager(config *rest.Config, reconciler *Reconciler, options Options) (ctrl.Manager, error) {
	scheme, err := newScheme()
	if err != nil {
		return nil, err
	}
	manager, err := ctrl.NewManager(config, ctrl.Options{
		Scheme: scheme,
		Logger: options.Log,
		Client: client.Options{Cache: &client.CacheOptions{
			DisableFor: []client.Object{&v1alpha1.ValidationRun{}, &corev1.ConfigMap{}},
		}},
		Metrics:                       metricsserver.Options{BindAddress: "0"},
		HealthProbeBindAddress:        options.HealthAddress,
		LeaderElection:                true,
		LeaderElectionID:              "kube-verdict-2-operator",
		LeaderElectionNamespace:       options.LockNamespace,
		LeaderElectionReleaseOnCancel: true, // the process ends right after
	})
	if err != nil {
		return nil, fmt.Errorf("create manager: %w", err)
	}
	for _, add := range []func(string, healthz.Checker) error{manager.AddHealthzCheck, manager.AddReadyzCheck} {
		if err := add("ping", healthz.Ping); err != nil {
			return nil, fmt.Errorf("add health check: %w", err)
		}
	}
	reconciler.Client = manager.GetClient()
	if err := reconciler.SetupWithManager(manager); err != nil {
		return nil, fmt.Errorf("add controller: %w", err)
	}
	return manager, nil
}

func newScheme() (*runtime.Scheme, error) {
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{corev1.AddToScheme, v1alpha1.AddToScheme} {
		if err := add(scheme); err != nil {
			return nil, fmt.Errorf("register types: %w", err)
		}
	}
	return scheme, nil
}
