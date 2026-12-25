package verify

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"

	"github.com/fahrimert/kube-verdict-2/internal/policy"
)

func deployment(readOnly bool) *appsv1.Deployment {
	labels := map[string]string{"app": "demo"}
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "demo"},
		Spec: appsv1.DeploymentSpec{
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{Containers: []corev1.Container{{
					Name: "demo", Image: "demo:dev",
					SecurityContext: &corev1.SecurityContext{ReadOnlyRootFilesystem: &readOnly},
				}}},
			},
		},
	}
}

// kubelet decides what happens to the Pod of a new Deployment. It returns
// false to create no Pod at all.
type kubelet func(namespace string, pod *corev1.Pod) bool

func ready(_ string, pod *corev1.Pod) bool {
	pod.Status = corev1.PodStatus{
		Phase:             corev1.PodRunning,
		Conditions:        []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
		ContainerStatuses: []corev1.ContainerStatus{{Name: "demo", ImageID: "sha256:1"}},
	}
	return true
}

func ended(code int32) kubelet {
	return func(_ string, pod *corev1.Pod) bool {
		pod.Status = corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{{
			Name: "demo", ImageID: "sha256:1",
			State:                corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}},
			LastTerminationState: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: code}},
		}}}
		return true
	}
}

func waiting(reason string) kubelet { return waitingWith(reason, "") }

func waitingWith(reason, message string) kubelet {
	return func(_ string, pod *corev1.Pod) bool {
		pod.Status = corev1.PodStatus{Phase: corev1.PodPending, ContainerStatuses: []corev1.ContainerStatus{{
			Name: "demo", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: reason, Message: message}},
		}}}
		return true
	}
}

// newExperiment runs the baseline as ready and the candidate as described.
func newExperiment(t *testing.T, candidate kubelet) Experiment {
	t.Helper()
	client := fake.NewClientset()
	client.PrependReactor("create", "deployments", func(action clienttesting.Action) (bool, runtime.Object, error) {
		created := action.(clienttesting.CreateAction).GetObject().(*appsv1.Deployment)
		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "demo-1", Namespace: created.Namespace, Labels: created.Spec.Template.Labels},
			Spec:       *created.Spec.Template.Spec.DeepCopy(),
		}
		behave := kubelet(ready)
		if created.Namespace != "kube-verdict-2-baseline" {
			behave = candidate
		}
		if behave(created.Namespace, pod) {
			if err := client.Tracker().Add(pod); err != nil {
				t.Error(err)
			}
		}
		return false, nil, nil
	})
	return Experiment{
		Client:       client,
		Owner:        "run-1",
		Service:      demoService(),
		Smoke:        func(context.Context, string) SmokeResult { return SmokeResult{Passed, "ok"} },
		CaseTimeout:  200 * time.Millisecond,
		PollInterval: 5 * time.Millisecond,
		Log:          io.Discard,
	}
}

// rootMessage was copied from a kubelet of version 1.36.4.
const rootMessage = `container has runAsNonRoot and image will run as root (pod: "c_probe(948a3094-a8e4-495d-b642-e8a9c77f9b39)", container: demo)`

func TestRunCandidates(t *testing.T) {
	tests := []struct {
		name      string
		candidate kubelet
		want      Verdict
		reason    string
	}{
		{"works", ready, Pass, "every check"},
		{"crashes", ended(1), Fail, "code 1"},
		{"is killed", ended(137), Inconclusive, "code 137"},
		{"never becomes ready", func(string, *corev1.Pod) bool { return true }, Inconclusive, "cause is unknown"},
		{"image is missing", waiting("ErrImageNeverPull"), Inconclusive, "ErrImageNeverPull"},
		{"image cannot be pulled", waiting("ImagePullBackOff"), Inconclusive, "ImagePullBackOff"},
		{"would run as root", waitingWith("CreateContainerConfigError", rootMessage), Fail, "container has runAsNonRoot and image will run as root; the baseline did start"},
		{"names root", waitingWith("CreateContainerConfigError", `container's runAsUser breaks non-root policy (pod: "x", container: demo)`), Fail, "breaks non-root policy;"},
		{"lacks a ConfigMap", waitingWith("CreateContainerConfigError", `configmap "missing" not found`), Inconclusive, "CreateContainerConfigError"},
		{"cannot start for another reason", waitingWith("RunContainerError", rootMessage), Inconclusive, "RunContainerError"},
		{"has no Pod", func(string, *corev1.Pod) bool { return false }, Inconclusive, "no Pod was created"},
		{"is not scheduled", func(_ string, pod *corev1.Pod) bool {
			pod.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Message: "Insufficient memory"}}
			return true
		}, Inconclusive, "Insufficient memory"},
		{"is evicted", func(_ string, pod *corev1.Pod) bool {
			pod.Status = corev1.PodStatus{Phase: corev1.PodFailed, Reason: "Evicted"}
			return true
		}, Inconclusive, "Evicted"},
		{"lost the patch on the way", func(ns string, pod *corev1.Pod) bool {
			off := false
			pod.Spec.Containers[0].SecurityContext.ReadOnlyRootFilesystem = &off
			return ready(ns, pod)
		}, Inconclusive, "not confirmed"},
		{"ran another image", func(ns string, pod *corev1.Pod) bool {
			ready(ns, pod)
			pod.Status.ContainerStatuses[0].ImageID = "sha256:2"
			return true
		}, Inconclusive, "different image"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			experiment := newExperiment(t, tt.candidate)
			base, results := experiment.Run(t.Context(), deployment(false), []Candidate{{"patch", deployment(true)}})
			if problem := BaselineProblem(base.Observation); problem != "" {
				t.Fatalf("baseline: %s", problem)
			}
			got := results[0]
			if got.Verdict != tt.want || !strings.Contains(got.Reason, tt.reason) {
				t.Fatalf("got %s: %s; want %s with %q", got.Verdict, got.Reason, tt.want, tt.reason)
			}
		})
	}
}

func TestSmokeDecidesReadyCandidates(t *testing.T) {
	calls := 0
	tests := []struct {
		name  string
		smoke func() SmokeResult
		want  Verdict
	}{
		{"wrong answer", func() SmokeResult { return SmokeResult{Failed, "status 500"} }, Fail},
		{"never answers", func() SmokeResult { return SmokeResult{Unknown, "refused"} }, Inconclusive},
		{"answers on the third try", func() SmokeResult {
			if calls++; calls < 3 {
				return SmokeResult{Unknown, "refused"}
			}
			return SmokeResult{Passed, "ok"}
		}, Pass},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			experiment := newExperiment(t, ready)
			experiment.Smoke = func(_ context.Context, namespace string) SmokeResult {
				if namespace == "kube-verdict-2-baseline" {
					return SmokeResult{Passed, "ok"}
				}
				return tt.smoke()
			}
			_, results := experiment.Run(t.Context(), deployment(false), []Candidate{{"patch", deployment(true)}})
			if results[0].Verdict != tt.want {
				t.Fatalf("got %s: %s; want %s", results[0].Verdict, results[0].Reason, tt.want)
			}
		})
	}
}

func TestCrashDuringSmokeIsSeen(t *testing.T) {
	experiment := newExperiment(t, ready)
	tracker := experiment.Client.(*fake.Clientset).Tracker()
	experiment.Smoke = func(_ context.Context, namespace string) SmokeResult {
		if namespace != "kube-verdict-2-baseline" {
			pod := &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{Name: "demo-1", Namespace: namespace, Labels: map[string]string{"app": "demo"}},
				Spec:       deployment(true).Spec.Template.Spec,
			}
			ended(2)(namespace, pod)
			if err := tracker.Update(corev1.SchemeGroupVersion.WithResource("pods"), pod, namespace); err != nil {
				t.Error(err)
			}
		}
		return SmokeResult{Passed, "ok"}
	}
	_, results := experiment.Run(t.Context(), deployment(false), []Candidate{{"patch", deployment(true)}})
	if results[0].Verdict != Fail {
		t.Fatalf("got %s: %s; want FAIL", results[0].Verdict, results[0].Reason)
	}
}

func TestUnusableBaselineSkipsCandidates(t *testing.T) {
	experiment := newExperiment(t, ready)
	experiment.Smoke = func(context.Context, string) SmokeResult { return SmokeResult{Failed, "status 500"} }
	_, results := experiment.Run(t.Context(), deployment(false), []Candidate{{"a", deployment(true)}, {"b", deployment(true)}})
	if len(results) != 2 {
		t.Fatalf("got %d results, want 2", len(results))
	}
	for _, result := range results {
		if result.Verdict != Inconclusive || result.Case != nil {
			t.Errorf("%s: got %s with case %v; want INCONCLUSIVE and not run", result.Name, result.Verdict, result.Case)
		}
	}
}

// TestRefusedBaselineIsNoComparison: the patch cannot be blamed for a container
// that does not start without it either. There is also no point in waiting.
func TestRefusedBaselineIsNoComparison(t *testing.T) {
	experiment := newExperiment(t, waitingWith("CreateContainerConfigError", rootMessage))
	experiment.CaseTimeout = time.Hour
	var result CaseResult
	finishCase(t, func() bool { return experiment.Step(t.Context(), testCase(), &result) })
	if got := Decide(result.Observation, goodCandidate); got.Verdict != Inconclusive || !strings.Contains(got.Reason, "not allowed to start") {
		t.Errorf("got %s: %s; want INCONCLUSIVE because of the baseline", got.Verdict, got.Reason)
	}
}

func TestInterruptedRunIsInconclusive(t *testing.T) {
	experiment := newExperiment(t, ready)
	ctx, interrupt := context.WithCancel(t.Context())
	experiment.Smoke = func(_ context.Context, namespace string) SmokeResult {
		if namespace != "kube-verdict-2-baseline" {
			interrupt()
		}
		return SmokeResult{Passed, "ok"}
	}
	_, results := experiment.Run(ctx, deployment(false), []Candidate{{"a", deployment(true)}})
	if results[0].Verdict != Inconclusive || !strings.Contains(results[0].Reason, "interrupted") {
		t.Fatalf("got %s: %s; want INCONCLUSIVE because of the interruption", results[0].Verdict, results[0].Reason)
	}
}

func TestAPIErrorIsInconclusive(t *testing.T) {
	experiment := newExperiment(t, ready)
	experiment.Client.(*fake.Clientset).PrependReactor("create", "networkpolicies", func(action clienttesting.Action) (bool, runtime.Object, error) {
		return action.GetNamespace() != "kube-verdict-2-baseline", nil, errors.New("connection refused")
	})
	_, results := experiment.Run(t.Context(), deployment(false), []Candidate{{"a", deployment(true)}})
	if results[0].Verdict != Inconclusive || !strings.Contains(results[0].Reason, "connection refused") {
		t.Fatalf("got %s: %s; want INCONCLUSIVE", results[0].Verdict, results[0].Reason)
	}
}

// TestPodSecurityLevel: only a run about root may let root in.
func TestPodSecurityLevel(t *testing.T) {
	for target, want := range map[string]string{"": "restricted", policy.ReadOnlyRoot: "restricted", policy.NonRoot: "baseline"} {
		experiment := newExperiment(t, ready)
		experiment.Target = target
		if err := experiment.createNamespace(t.Context(), "x"); err != nil {
			t.Fatal(err)
		}
		namespace, err := experiment.Client.CoreV1().Namespaces().Get(t.Context(), "x", metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if got := namespace.Labels["pod-security.kubernetes.io/enforce"]; got != want || namespace.Labels[targetLabel] != target {
			t.Errorf("target %q: labels = %v, want the level %s", target, namespace.Labels, want)
		}
	}
}

func TestCaseNamespaceIsLockedDown(t *testing.T) {
	experiment := newExperiment(t, ready)
	experiment.Run(t.Context(), deployment(false), nil)
	const namespace = "kube-verdict-2-baseline"
	ns, err := experiment.Client.CoreV1().Namespaces().Get(t.Context(), namespace, metav1.GetOptions{})
	if err != nil || ns.Labels["pod-security.kubernetes.io/enforce"] != "restricted" {
		t.Errorf("namespace = %v, %v; want restricted Pod Security", ns, err)
	}
	account, err := experiment.Client.CoreV1().ServiceAccounts(namespace).Get(t.Context(), "default", metav1.GetOptions{})
	if err != nil || account.AutomountServiceAccountToken == nil || *account.AutomountServiceAccountToken {
		t.Errorf("service account = %v, %v; want tokens off", account, err)
	}
	policy, err := experiment.Client.NetworkingV1().NetworkPolicies(namespace).Get(t.Context(), "deny-egress", metav1.GetOptions{})
	if err != nil || len(policy.Spec.Egress) != 0 || len(policy.Spec.PolicyTypes) != 1 {
		t.Errorf("network policy = %v, %v; want all egress denied", policy, err)
	}
}

func TestRedact(t *testing.T) {
	t.Parallel()
	tests := []struct{ in, want string }{
		{"open /tmp/x: read-only file system", "open /tmp/x: read-only file system"},
		{"password=hunter2 user=bob", "password=[REDACTED] user=bob"},
		{`{"api_key": "abc 123", "id": 7}`, `{"api_key": [REDACTED], "id": 7}`},
		{"Authorization: Bearer abc.def", "Authorization: [REDACTED]"},
		{"DB_PASSWORD='a b' next", "DB_PASSWORD=[REDACTED] next"},
	}
	for _, tt := range tests {
		if got := redact(tt.in); got != tt.want {
			t.Errorf("redact(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
