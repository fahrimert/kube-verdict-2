package verify

import (
	"context"
	"errors"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/fahrimert/kube-verdict-2/internal/policy"
)

// OwnerLabel holds the run that a test namespace belongs to.
const OwnerLabel = "kube-verdict-2.fahrimert.github.io/run"

// targetLabel holds the target policy, which explains the Pod Security level.
const targetLabel = "kube-verdict-2.fahrimert.github.io/target"

// PodSecurityLevel is the Pod Security Standard that the test namespaces enforce.
// A workload that runs as root is only let in if that is the finding to fix. Even
// then, privileged containers and access to the host stay forbidden.
func PodSecurityLevel(target string) string {
	if target == policy.NonRoot {
		return "baseline"
	}
	return "restricted"
}

var (
	errForeign = errors.New("the namespace belongs to something else")
	errGone    = errors.New("the workload was deleted while it was being tested")
)

// deploy creates an isolated namespace with the workload in it, or completes
// one that an earlier call left unfinished. The Deployment comes last, so its
// existence means that everything else is in place.
//
// Once a Pod was seen, nothing is created again: a second Pod would be a
// second experiment.
func (e Experiment) deploy(ctx context.Context, c Case, podSeen bool) error {
	if e.Owner == "" {
		return fmt.Errorf("namespace %s: %w: this run has no owner ID", c.Namespace, errForeign)
	}
	namespace, err := e.Client.CoreV1().Namespaces().Get(ctx, c.Namespace, metav1.GetOptions{})
	switch {
	case apierrors.IsNotFound(err) && podSeen:
		return fmt.Errorf("namespace %s: %w", c.Namespace, errGone)
	case apierrors.IsNotFound(err):
		if err := e.createNamespace(ctx, c.Namespace); err != nil {
			return err
		}
	case err != nil:
		return fmt.Errorf("read namespace: %w", err)
	case namespace.Labels[OwnerLabel] != e.Owner:
		return fmt.Errorf("namespace %s: %w", c.Namespace, errForeign)
	case namespace.DeletionTimestamp != nil:
		return fmt.Errorf("namespace %s: %w", c.Namespace, errGone)
	}

	_, err = e.Client.AppsV1().Deployments(c.Namespace).Get(ctx, c.Deployment.Name, metav1.GetOptions{})
	switch {
	case err == nil:
		return nil
	case !apierrors.IsNotFound(err):
		return fmt.Errorf("read deployment: %w", err)
	case podSeen:
		return fmt.Errorf("deployment %s: %w", c.Deployment.Name, errGone)
	}
	return e.createWorkload(ctx, c)
}

func (e Experiment) createNamespace(ctx context.Context, name string) error {
	labels := map[string]string{
		OwnerLabel:                           e.Owner,
		"app.kubernetes.io/part-of":          "kube-verdict-2",
		"pod-security.kubernetes.io/enforce": PodSecurityLevel(e.Target),
	}
	if e.Target != "" {
		labels[targetLabel] = e.Target
	}
	_, err := e.Client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels},
	}, metav1.CreateOptions{})
	if err != nil {
		return fmt.Errorf("create namespace: %w", err)
	}
	return nil
}

func (e Experiment) createWorkload(ctx context.Context, c Case) error {
	if err := e.disableTokens(ctx, c.Namespace); err != nil {
		return err
	}
	_, err := e.Client.NetworkingV1().NetworkPolicies(c.Namespace).Create(ctx, &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "deny-egress"},
		Spec:       networkingv1.NetworkPolicySpec{PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress}},
	}, metav1.CreateOptions{})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("create network policy: %w", err)
	}

	service := e.Service.DeepCopy()
	service.Namespace = c.Namespace
	_, err = e.Client.CoreV1().Services(c.Namespace).Create(ctx, service, metav1.CreateOptions{})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("create service: %w", err)
	}
	workload := c.Deployment.DeepCopy()
	workload.Namespace = c.Namespace
	_, err = e.Client.AppsV1().Deployments(c.Namespace).Create(ctx, workload, metav1.CreateOptions{})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("create deployment: %w", err)
	}
	return nil
}

// disableTokens stops Pods from getting API credentials by default. Kubernetes
// creates the default service account at about the same time, so either side
// may be first.
func (e Experiment) disableTokens(ctx context.Context, namespace string) error {
	off := false
	accounts := e.Client.CoreV1().ServiceAccounts(namespace)
	_, err := accounts.Create(ctx, &corev1.ServiceAccount{
		ObjectMeta:                   metav1.ObjectMeta{Name: "default"},
		AutomountServiceAccountToken: &off,
	}, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		_, err = accounts.Patch(ctx, "default", types.MergePatchType, []byte(`{"automountServiceAccountToken":false}`), metav1.PatchOptions{})
	}
	if err != nil {
		return fmt.Errorf("disable service account tokens: %w", err)
	}
	return nil
}
