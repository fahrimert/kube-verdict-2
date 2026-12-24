package controller

import (
	"context"
	"errors"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/fahrimert/kube-verdict-2/api/v1alpha1"
	"github.com/fahrimert/kube-verdict-2/internal/verify"
)

const (
	// SystemNamespace marks a cluster as a test cluster, together with
	// SandboxLabel.
	SystemNamespace = "kube-verdict-2-system"
	// SandboxLabel holds the ID of the test cluster on SystemNamespace.
	SandboxLabel = "kube-verdict-2.fahrimert.github.io/sandbox"
)

var errWrongSandbox = errors.New("this is not the expected test cluster")

// Sandbox is the cluster that workloads are tried in.
type Sandbox struct {
	Client kubernetes.Interface
	// ID has to match the mark in the cluster. Without it the operator could
	// deploy to any cluster its credentials happen to lead to.
	ID string
}

// check confirms the identity of the cluster. It runs before every access,
// because an address can start to lead somewhere else at any time.
func (s Sandbox) check(ctx context.Context) error {
	if s.ID == "" {
		return fmt.Errorf("%w: no ID was configured", errWrongSandbox)
	}
	namespace, err := s.Client.CoreV1().Namespaces().Get(ctx, SystemNamespace, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return fmt.Errorf("%w: namespace %s does not exist", errWrongSandbox, SystemNamespace)
	}
	if err != nil {
		return fmt.Errorf("reach the test cluster: %w", err)
	}
	if got := namespace.Labels[SandboxLabel]; got != s.ID {
		return fmt.Errorf("%w: its ID is %q, want %q", errWrongSandbox, got, s.ID)
	}
	return nil
}

// deleteNamespaces deletes what the run created and returns how many
// namespaces are still there. Only the owner label counts, never the name.
func (s Sandbox) deleteNamespaces(ctx context.Context, run *v1alpha1.ValidationRun) (int, error) {
	if err := s.check(ctx); err != nil {
		return 0, err
	}
	if run.UID == "" {
		return 0, errors.New("the run has no UID")
	}
	namespaces, err := s.Client.CoreV1().Namespaces().List(ctx, metav1.ListOptions{
		LabelSelector: verify.OwnerLabel + "=" + string(run.UID),
	})
	if err != nil {
		return 0, fmt.Errorf("list namespaces: %w", err)
	}
	for i := range namespaces.Items {
		if err := s.deleteNamespace(ctx, &namespaces.Items[i]); err != nil {
			return 0, err
		}
	}
	return len(namespaces.Items), nil
}

func (s Sandbox) deleteNamespace(ctx context.Context, namespace *corev1.Namespace) error {
	if namespace.DeletionTimestamp != nil {
		return nil
	}
	err := s.Client.CoreV1().Namespaces().Delete(ctx, namespace.Name, metav1.DeleteOptions{
		Preconditions: &metav1.Preconditions{UID: &namespace.UID},
	})
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("delete namespace %s: %w", namespace.Name, err)
	}
	return nil
}
