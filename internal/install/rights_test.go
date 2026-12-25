//go:build envtest

package install

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"github.com/fahrimert/kube-verdict-2/internal/policy"
	"github.com/fahrimert/kube-verdict-2/internal/verify"
)

const operatorUser = "system:serviceaccount:kube-verdict-2-system:operator"

var operatorGroups = []string{"system:serviceaccounts", "system:serviceaccounts:kube-verdict-2-system", "system:authenticated"}

// The manifests for the two clusters contain objects with the same names, so
// each gets an API server of its own.
var control, test *rest.Config

func TestMain(m *testing.M) {
	os.Exit(runTests(m))
}

func runTests(m *testing.M) int {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		log.Print("KUBEBUILDER_ASSETS is not set; use 'make tools' and 'make check'")
		return 1
	}
	servers := []*envtest.Environment{{}, {}}
	configs := make([]*rest.Config, 2)
	err := both(func(i int) (err error) {
		configs[i], err = servers[i].Start()
		return err
	})
	defer func() { _ = both(func(i int) error { return servers[i].Stop() }) }()
	if err != nil {
		log.Print(err)
		return 1
	}
	control, test = configs[0], configs[1]
	if err := applyAll(control, "crd", "operator"); err != nil {
		log.Print(err)
		return 1
	}
	if err := applyAll(test, "sandbox"); err != nil {
		log.Print(err)
		return 1
	}
	return m.Run()
}

func applyAll(config *rest.Config, directories ...string) error {
	c, err := client.New(config, client.Options{})
	if err != nil {
		return err
	}
	for _, directory := range directories {
		objects, err := manifests(directory)
		if err != nil {
			return err
		}
		if err := apply(context.Background(), c, objects); err != nil {
			return err
		}
	}
	return nil
}

func clientFor(t *testing.T, config *rest.Config, user string) *kubernetes.Clientset {
	t.Helper()
	config = rest.CopyConfig(config)
	config.Impersonate.UserName = user
	if user != "" {
		config.Impersonate.Groups = operatorGroups
	}
	c, err := kubernetes.NewForConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// TestRole asks each API server what the operator may do there. The denied
// actions are ways to gain more rights or to reach data that is not its own.
func TestRole(t *testing.T) {
	tests := []struct {
		name            string
		config          *rest.Config
		namespace       string
		allowed, denied []string
	}{
		{"control, any namespace", control, "default",
			[]string{
				"get validationruns", "list validationruns", "watch validationruns", "update validationruns",
				"update validationruns/status", "update validationruns/finalizers",
				"get configmaps", "create configmaps", "update configmaps",
			},
			[]string{
				"create validationruns", "delete validationruns", "list configmaps", "delete configmaps",
				"get secrets", "list secrets", "create pods", "create pods/exec", "create deployments.apps",
				"get leases.coordination.k8s.io", "create clusterrolebindings.rbac.authorization.k8s.io",
			}},
		{"control, own namespace", control, "kube-verdict-2-system",
			[]string{"get leases.coordination.k8s.io", "create leases.coordination.k8s.io", "update leases.coordination.k8s.io"},
			[]string{"get secrets", "delete leases.coordination.k8s.io", "create serviceaccounts/token"}},
		{"test", test, "default",
			[]string{
				"get namespaces", "list namespaces", "create namespaces", "delete namespaces",
				"get deployments.apps", "create deployments.apps", "create networkpolicies.networking.k8s.io",
				"create services", "get services/proxy", "create serviceaccounts", "patch serviceaccounts",
				"get pods", "list pods", "get pods/log", "list events",
			},
			[]string{
				"get secrets", "list secrets", "create pods", "create pods/exec", "get pods/proxy", "get nodes/proxy",
				"update namespaces", "patch namespaces", "delete deployments.apps", "delete networkpolicies.networking.k8s.io",
				"create serviceaccounts/token", "impersonate users", "create clusterrolebindings.rbac.authorization.k8s.io",
				"update validatingadmissionpolicies.admissionregistration.k8s.io",
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			admin := clientFor(t, tt.config, "")
			for want, actions := range map[bool][]string{true: tt.allowed, false: tt.denied} {
				for _, action := range actions {
					verb, name, _ := strings.Cut(action, " ")
					name, subresource, _ := strings.Cut(name, "/")
					resource, group, _ := strings.Cut(name, ".")
					if resource == "validationruns" {
						group = "kube-verdict-2.fahrimert.github.io"
					}
					review, err := admin.AuthorizationV1().SubjectAccessReviews().Create(t.Context(), &authorizationv1.SubjectAccessReview{
						Spec: authorizationv1.SubjectAccessReviewSpec{
							User:   operatorUser,
							Groups: operatorGroups,
							ResourceAttributes: &authorizationv1.ResourceAttributes{
								Namespace: tt.namespace, Verb: verb, Group: group, Resource: resource, Subresource: subresource,
							},
						},
					}, metav1.CreateOptions{})
					if err != nil {
						t.Fatal(err)
					}
					if review.Status.Allowed != want {
						t.Errorf("%s: allowed = %t, want %t", action, review.Status.Allowed, want)
					}
				}
			}
		})
	}
}

// TestPolicy covers what a role cannot express: the operator may only change
// namespaces that belong to a run.
func TestPolicy(t *testing.T) {
	admin, operator := clientFor(t, test, ""), clientFor(t, test, operatorUser)
	namespace := func(name string, labels map[string]string) *corev1.Namespace {
		return &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels}}
	}
	create := func(c kubernetes.Interface, name string, labels map[string]string) error {
		_, err := c.CoreV1().Namespaces().Create(t.Context(), namespace(name, labels), metav1.CreateOptions{})
		return err
	}
	const (
		enforce = "pod-security.kubernetes.io/enforce"
		target  = "kube-verdict-2.fahrimert.github.io/target"
	)
	own := map[string]string{verify.OwnerLabel: "run-1", enforce: "restricted"}

	// The API server needs a moment before it enforces a new policy.
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		_, err := operator.CoreV1().Services("default").Create(t.Context(), service(), metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}})
		if apierrors.IsInvalid(err) || apierrors.IsForbidden(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the policy is not enforced: %v", err)
		}
	}

	if err := create(operator, "own", own); err != nil {
		t.Fatalf("the operator cannot create a namespace for a run: %v", err)
	}
	if err := create(admin, "foreign", map[string]string{enforce: "restricted"}); err != nil {
		t.Fatal(err)
	}
	const notOwn, notRestricted = "only change namespaces that belong to a run", "must enforce the restricted"
	changes := []struct {
		name string
		do   func(namespace string) error
	}{
		{"create a service", func(ns string) error {
			_, err := operator.CoreV1().Services(ns).Create(t.Context(), service(), metav1.CreateOptions{})
			return err
		}},
		{"create a deployment", func(ns string) error {
			_, err := operator.AppsV1().Deployments(ns).Create(t.Context(), deployment(), metav1.CreateOptions{})
			return err
		}},
		{"create a service account", func(ns string) error {
			account := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "x"}}
			_, err := operator.CoreV1().ServiceAccounts(ns).Create(t.Context(), account, metav1.CreateOptions{})
			return err
		}},
		{"patch a service account", func(ns string) error {
			if _, err := admin.CoreV1().ServiceAccounts(ns).Get(t.Context(), "x", metav1.GetOptions{}); apierrors.IsNotFound(err) {
				account := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "x"}}
				if _, err := admin.CoreV1().ServiceAccounts(ns).Create(t.Context(), account, metav1.CreateOptions{}); err != nil {
					t.Fatal(err)
				}
			}
			_, err := operator.CoreV1().ServiceAccounts(ns).Patch(t.Context(), "x", types.MergePatchType, []byte(`{"automountServiceAccountToken":false}`), metav1.PatchOptions{})
			return err
		}},
		{"delete the namespace", func(ns string) error {
			return operator.CoreV1().Namespaces().Delete(t.Context(), ns, metav1.DeleteOptions{})
		}},
	}
	for _, change := range changes {
		for _, ns := range []string{"foreign", "kube-system", "kube-verdict-2-system"} {
			want := notOwn
			if ns == "kube-system" && change.name == "delete the namespace" {
				want = "may not be deleted" // Kubernetes protects it before the policy does
			}
			if err := change.do(ns); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s in %s: error = %v, want %q", change.name, ns, err, want)
			}
		}
		if err := change.do("own"); err != nil {
			t.Errorf("%s in a run's namespace: %v", change.name, err)
		}
	}

	if err := create(operator, "without-owner", map[string]string{enforce: "restricted"}); err == nil || !strings.Contains(err.Error(), notOwn) {
		t.Errorf("namespace without owner: error = %v", err)
	}
	if err := create(operator, "without-labels", nil); err == nil || !strings.Contains(err.Error(), notOwn) {
		t.Errorf("namespace without labels: error = %v", err)
	}
	if err := create(operator, "privileged", map[string]string{verify.OwnerLabel: "run-1", enforce: "privileged"}); err == nil || !strings.Contains(err.Error(), notRestricted) {
		t.Errorf("privileged namespace: error = %v", err)
	}
	levels := []struct {
		level, target string
		allowed       bool
	}{
		{"baseline", policy.NonRoot, true},
		{"restricted", policy.NonRoot, true},
		{"baseline", policy.ReadOnlyRoot, false},
		{"baseline", "", false},
		{"privileged", policy.NonRoot, false},
		{"", policy.NonRoot, false},
	}
	for i, tt := range levels {
		labels := map[string]string{verify.OwnerLabel: "run-1", target: tt.target}
		if tt.level != "" {
			labels[enforce] = tt.level
		}
		err := create(operator, fmt.Sprintf("level-%d", i), labels)
		if tt.allowed && err != nil || !tt.allowed && (err == nil || !strings.Contains(err.Error(), notRestricted)) {
			t.Errorf("level %q for target %q: error = %v, want allowed = %t", tt.level, tt.target, err, tt.allowed)
		}
	}
	if err := create(admin, "admins-are-free", nil); err != nil {
		t.Errorf("the policy also applies to others: %v", err)
	}
}

func service() *corev1.Service {
	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "x"},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 80}}},
	}
}

func deployment() *appsv1.Deployment {
	labels := map[string]string{"app": "x"}
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "x"},
		Spec: appsv1.DeploymentSpec{
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "x", Image: "x"}}},
			},
		},
	}
}

// TestOperatorPodIsRestricted asks the API server itself whether the Pod meets
// the strictest standard. That standard rules out host paths, and so the Docker
// socket.
func TestOperatorPodIsRestricted(t *testing.T) {
	admin := clientFor(t, control, "")
	deployment, err := admin.AppsV1().Deployments("kube-verdict-2-system").Get(t.Context(), "operator", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.CoreV1().ServiceAccounts("kube-verdict-2-system").Get(t.Context(), "operator", metav1.GetOptions{}); err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "operator"}, Spec: deployment.Spec.Template.Spec}
	create := func(pod *corev1.Pod) error {
		_, err := admin.CoreV1().Pods("kube-verdict-2-system").Create(t.Context(), pod, metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}})
		return err
	}
	if err := create(pod.DeepCopy()); err != nil {
		t.Errorf("the operator's Pod is refused: %v", err)
	}
	withSocket := pod.DeepCopy()
	withSocket.Spec.Volumes = append(withSocket.Spec.Volumes, corev1.Volume{Name: "docker", VolumeSource: corev1.VolumeSource{
		HostPath: &corev1.HostPathVolumeSource{Path: "/var/run/docker.sock"},
	}})
	if err := create(withSocket); err == nil || !strings.Contains(err.Error(), "hostPath") {
		t.Errorf("a Pod with the Docker socket: error = %v, want it to be refused", err)
	}
}
