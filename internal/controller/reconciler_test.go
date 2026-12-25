//go:build envtest

package controller

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-logr/logr"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/fahrimert/kube-verdict-2/api/v1alpha1"
	"github.com/fahrimert/kube-verdict-2/internal/evidence"
	"github.com/fahrimert/kube-verdict-2/internal/policy"
	"github.com/fahrimert/kube-verdict-2/internal/verify"
)

const (
	testInterval = time.Millisecond
	sandboxID    = "test-sandbox"
	target       = "require-ro-rootfs"
)

var (
	errCrashed     = errors.New("the operator is dead")
	errUnreachable = errors.New("connection refused")
)

// lab holds the ValidationRuns in a real API server. The test cluster is only
// simulated, because no kubelet would start the Pods anyway.
type lab struct {
	t       *testing.T
	name    string
	sandbox *fake.Clientset
	control client.Client

	mu sync.Mutex
	// unreachable cuts the connection to the test cluster.
	unreachable bool
	// crashAt is the write, counted over both clusters, that the operator dies
	// before. 0 means never.
	crashAt, writes int
	dead            bool
	// policySet and violations are what Kyverno would say. The baseline always
	// violates the target and "old"; violations are those of the candidate.
	policySet  string
	violations []string
	// candidateImage is the image that the patched workload really runs.
	candidateImage string
	// created counts what was really created in the test cluster.
	created map[string]int
}

func newLab(t *testing.T, name string) *lab {
	t.Helper()
	l := &lab{t: t, name: name, candidateImage: "sha256:1", policySet: "set-1", created: map[string]int{}}
	l.sandbox = fake.NewClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
		Name: SystemNamespace, Labels: map[string]string{SandboxLabel: sandboxID},
	}})
	l.sandbox.PrependReactor("*", "*", l.simulate)
	l.control = interceptor.NewClient(apiClient, interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, object client.Object, options ...client.GetOption) error {
			if err := l.access(false); err != nil {
				return err
			}
			return c.Get(ctx, key, object, options...)
		},
		Create: func(ctx context.Context, c client.WithWatch, object client.Object, options ...client.CreateOption) error {
			if err := l.access(true); err != nil {
				return err
			}
			return c.Create(ctx, object, options...)
		},
		Update: func(ctx context.Context, c client.WithWatch, object client.Object, options ...client.UpdateOption) error {
			if err := l.access(true); err != nil {
				return err
			}
			return c.Update(ctx, object, options...)
		},
		SubResourceUpdate: func(ctx context.Context, c client.Client, name string, object client.Object, options ...client.SubResourceUpdateOption) error {
			if err := l.access(true); err != nil {
				return err
			}
			return c.SubResource(name).Update(ctx, object, options...)
		},
	})
	return l
}

// access counts a request and fails it if the operator is dead.
func (l *lab) access(write bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if write && !l.dead {
		l.writes++
		l.dead = l.writes == l.crashAt
	}
	if l.dead {
		return errCrashed
	}
	return nil
}

// simulate stands in for the API server, scheduler and kubelet of the test
// cluster. The demo exits with code 1 without a writable /tmp.
func (l *lab) simulate(action clienttesting.Action) (bool, runtime.Object, error) {
	verb := action.GetVerb()
	if err := l.access(verb != "get" && verb != "list"); err != nil {
		return true, nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.unreachable {
		return true, nil, errUnreachable
	}
	if verb != "create" {
		return false, nil, nil
	}
	l.created[action.GetResource().Resource]++
	switch object := action.(clienttesting.CreateAction).GetObject().(type) {
	case *corev1.Namespace:
		object.UID = types.UID("uid-of-" + object.Name)
	case *appsv1.Deployment:
		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "demo-1", Namespace: object.Namespace, Labels: object.Spec.Template.Labels},
			Spec:       *object.Spec.Template.Spec.DeepCopy(),
			Status: corev1.PodStatus{
				Phase:             corev1.PodRunning,
				Conditions:        []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
				ContainerStatuses: []corev1.ContainerStatus{{Name: "demo", ImageID: "sha256:1"}},
			},
		}
		if strings.HasSuffix(object.Namespace, "-candidate") {
			pod.Status.ContainerStatuses[0].ImageID = l.candidateImage
		}
		if container := pod.Spec.Containers[0]; *container.SecurityContext.ReadOnlyRootFilesystem && len(container.VolumeMounts) == 0 {
			pod.Status.Conditions[0].Status = corev1.ConditionFalse
			pod.Status.ContainerStatuses[0].State.Terminated = &corev1.ContainerStateTerminated{ExitCode: 1}
		}
		if err := l.sandbox.Tracker().Add(pod); err != nil {
			l.t.Error(err)
		}
	}
	return false, nil, nil
}

func (l *lab) setUnreachable(value bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.unreachable = value
}

func (l *lab) reconciler() *Reconciler {
	return &Reconciler{
		Client:  l.control,
		Sandbox: Sandbox{Client: l.sandbox, ID: sandboxID},
		Smoke: func(kubernetes.Interface, *corev1.Service) func(context.Context, string) verify.SmokeResult {
			return func(context.Context, string) verify.SmokeResult {
				return verify.SmokeResult{Result: verify.Passed, Detail: "ok"}
			}
		},
		Policies:     verify.Policies{Set: l.policySet, Evaluate: l.evaluate},
		PollInterval: testInterval,
	}
}

// evaluate stands in for Kyverno.
func (l *lab) evaluate(_ context.Context, pod *corev1.Pod) ([]policy.Finding, error) {
	violated := l.violations
	if strings.HasSuffix(pod.Namespace, "-baseline") {
		violated = []string{"old", target}
	}
	if slices.Contains(violated, "broken") {
		return nil, errors.New("kyverno wrote no output")
	}
	var findings []policy.Finding
	for _, name := range []string{"new", "old", target} {
		findings = append(findings, policy.Finding{Policy: name, Violated: slices.Contains(violated, name), Message: "about " + name})
	}
	return findings, nil
}

func (l *lab) request() ctrl.Request {
	return ctrl.Request{NamespacedName: client.ObjectKey{Namespace: "default", Name: l.name}}
}

// step starts a new operator that does a single step.
func (l *lab) step() ctrl.Result {
	l.t.Helper()
	l.mu.Lock()
	l.dead = false
	l.mu.Unlock()
	result, err := l.reconciler().Reconcile(l.t.Context(), l.request())
	if err != nil && !errors.Is(err, errCrashed) {
		l.t.Fatalf("reconcile: %v", err)
	}
	if err != nil {
		return ctrl.Result{RequeueAfter: testInterval}
	}
	return result
}

// until steps until the run is as wanted.
func (l *lab) until(what string, done func(*v1alpha1.ValidationRun) bool) *v1alpha1.ValidationRun {
	l.t.Helper()
	for range 100 {
		if run := read(l.t, l.name); done(run) {
			return run
		}
		l.step()
		time.Sleep(testInterval)
	}
	l.t.Fatalf("the run never became %s: %+v", what, read(l.t, l.name).Status)
	return nil
}

func (l *lab) untilPhase(phase v1alpha1.Phase) *v1alpha1.ValidationRun {
	l.t.Helper()
	return l.until(string(phase), func(run *v1alpha1.ValidationRun) bool { return run.Status.Phase == phase })
}

// untilDone steps until the operator has nothing left to do.
func (l *lab) untilDone() *v1alpha1.ValidationRun {
	l.t.Helper()
	return l.until("done", func(run *v1alpha1.ValidationRun) bool {
		return run.Status.Phase == v1alpha1.PhaseCompleted && len(run.Finalizers) == 0
	})
}

// namespaces lists the test cluster without the namespace that marks it.
func (l *lab) namespaces() []string {
	l.t.Helper()
	objects, err := l.sandbox.Tracker().List(
		corev1.SchemeGroupVersion.WithResource("namespaces"), corev1.SchemeGroupVersion.WithKind("Namespace"), "")
	if err != nil {
		l.t.Fatal(err)
	}
	var names []string
	for _, namespace := range objects.(*corev1.NamespaceList).Items {
		if namespace.Name != SystemNamespace {
			names = append(names, namespace.Name)
		}
	}
	return names
}

func (l *lab) wantVerdict(run *v1alpha1.ValidationRun, verdict verify.Verdict, reason string) {
	l.t.Helper()
	if run.Status.Verdict != string(verdict) || !strings.Contains(run.Status.Reason, reason) {
		l.t.Errorf("got %s: %s; want %s with %q", run.Status.Verdict, run.Status.Reason, verdict, reason)
	}
}

// wantEvidence checks that the report matches its checksum and the verdict.
func (l *lab) wantEvidence(run *v1alpha1.ValidationRun) evidence.Report {
	l.t.Helper()
	var report evidence.Report
	if run.Status.Evidence == nil {
		l.t.Fatal("the run has no evidence")
	}
	configMap := &corev1.ConfigMap{}
	if err := apiClient.Get(l.t.Context(), client.ObjectKey{Namespace: run.Namespace, Name: run.Status.Evidence.ConfigMap}, configMap); err != nil {
		l.t.Fatal(err)
	}
	data := configMap.Data[evidence.JSONFile]
	if sum := fmt.Sprintf("%x", sha256.Sum256([]byte(data))); sum != run.Status.Evidence.SHA256 {
		l.t.Errorf("checksum of the evidence is %s, the status says %s", sum, run.Status.Evidence.SHA256)
	}
	if !metav1.IsControlledBy(configMap, run) {
		l.t.Error("the evidence would stay behind when the run is deleted")
	}
	if !strings.Contains(configMap.Data[evidence.MarkdownFile], run.Status.Verdict) {
		l.t.Error("the readable report does not contain the verdict")
	}
	if err := json.Unmarshal([]byte(data), &report); err != nil {
		l.t.Fatal(err)
	}
	if got := string(report.Candidates[0].Verdict); got != run.Status.Verdict {
		l.t.Errorf("the evidence says %s, the status %s", got, run.Status.Verdict)
	}
	return report
}

func (l *lab) wantCreated(resource string, want int) {
	l.t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	if got := l.created[resource]; got != want {
		l.t.Errorf("%d %s were created, want %d", got, resource, want)
	}
}

func start(t *testing.T, file, name string) *lab {
	t.Helper()
	l := newLab(t, name)
	if err := create(t, sample(t, file, name)); err != nil {
		t.Fatal(err)
	}
	return l
}

func TestVerdicts(t *testing.T) {
	tests := []struct {
		file, name string
		want       verify.Verdict
		reason     string
	}{
		{"patch-a.yaml", "crashing-patch", verify.Fail, "exited with code 1"},
		{"patch-b.yaml", "working-patch", verify.Pass, "every check"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := start(t, tt.file, tt.name)
			run := l.untilDone()
			l.wantVerdict(run, tt.want, tt.reason)
			report := l.wantEvidence(run)
			if report.Baseline == nil || report.Baseline.Details.Smoke == "" {
				t.Error("the evidence does not contain the details of the baseline")
			}
			if left := l.namespaces(); len(left) > 0 || !meta.IsStatusConditionTrue(run.Status.Conditions, v1alpha1.ConditionCleanedUp) {
				t.Errorf("left behind: %v, conditions: %+v", left, run.Status.Conditions)
			}

			writes := l.writes
			if result := l.step(); result.RequeueAfter != 0 || l.writes != writes {
				t.Errorf("the finished run was worked on again: %+v", result)
			}
		})
	}
}

func startWithTarget(t *testing.T, file, name string, violations ...string) *lab {
	t.Helper()
	l := newLab(t, name)
	l.violations = violations
	run := sample(t, file, name)
	run.Spec.TargetPolicy = target
	if err := create(t, run); err != nil {
		t.Fatal(err)
	}
	return l
}

func TestTargetPolicy(t *testing.T) {
	tests := []struct {
		file, name string
		violations []string
		want       verify.Verdict
		reason     string
	}{
		{"patch-b.yaml", "target-fixed", []string{"old"}, verify.Pass, "every check"},
		{"patch-a.yaml", "target-fixed-but-crashes", []string{"old"}, verify.Fail, "exited with code 1"},
		{"patch-b.yaml", "target-not-fixed", []string{"old", target}, verify.Fail, "still present"},
		{"patch-b.yaml", "new-finding", []string{"new", "old"}, verify.Fail, "new finding: new"},
		{"patch-b.yaml", "kyverno-broken", []string{"broken"}, verify.Inconclusive, "policy check: kyverno wrote no output"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Every step is done by a new operator, so the comparison depends on
			// what the status says about the baseline.
			run := startWithTarget(t, tt.file, tt.name, tt.violations...).untilDone()
			l := &lab{t: t}
			l.wantVerdict(run, tt.want, tt.reason)
			if got, want := run.Status.Baseline.Violations, []string{"old", target}; !slices.Equal(got, want) || run.Status.Baseline.PolicySet != "set-1" {
				t.Errorf("baseline violations = %v by %q, want %v by set-1", got, run.Status.Baseline.PolicySet, want)
			}
			if tt.want != verify.Inconclusive && !slices.Equal(run.Status.Candidate.Violations, tt.violations) {
				t.Errorf("candidate violations = %v, want %v", run.Status.Candidate.Violations, tt.violations)
			}
			report := l.wantEvidence(run)
			if report.TargetPolicy != target || len(report.Baseline.Details.Violations) != 2 || report.Baseline.Details.Violations[1].Message != "about "+target {
				t.Errorf("evidence about %q = %+v, want the target and both messages", report.TargetPolicy, report.Baseline.Details.Violations)
			}
		})
	}
}

// TestOperatorUpdateBetweenCases judges the candidate by other policies than the
// baseline.
func TestOperatorUpdateBetweenCases(t *testing.T) {
	l := startWithTarget(t, "patch-b.yaml", "updated-operator", "new")
	l.untilPhase(v1alpha1.PhaseCandidate)
	l.policySet = "set-2"
	l.wantVerdict(l.untilDone(), verify.Inconclusive, "other policies")
}

// TestCrashAtEveryWrite kills the operator once before each of its writes. A
// write is the only thing that others can see, so these are all the moments
// that matter. The result has to be the same each time. A target policy gives the
// status the most to remember.
func TestCrashAtEveryWrite(t *testing.T) {
	undisturbed := startWithTarget(t, "patch-a.yaml", "no-crash", "old")
	undisturbed.untilDone()
	total := undisturbed.writes
	if total < 10 {
		t.Fatalf("only %d writes were seen", total)
	}
	t.Logf("the operator writes %d times per run", total)
	for n := 1; n <= total; n++ {
		t.Run(fmt.Sprintf("write-%d", n), func(t *testing.T) {
			t.Parallel()
			l := startWithTarget(t, "patch-a.yaml", fmt.Sprintf("crash-%d", n), "old")
			l.crashAt = n
			run := l.untilDone()
			if l.writes < n {
				t.Fatal("the operator never crashed")
			}
			l.wantVerdict(run, verify.Fail, "exited with code 1")
			if report := l.wantEvidence(run); report.Baseline.Details.Smoke == "" {
				t.Error("the evidence lost the details of the baseline")
			}
			l.wantCreated("namespaces", 2)
			l.wantCreated("deployments", 2)
			if left := l.namespaces(); len(left) > 0 {
				t.Errorf("left behind: %v", left)
			}
		})
	}
}

func TestDeleteWhileRunning(t *testing.T) {
	l := start(t, "patch-b.yaml", "deleted")
	run := l.untilPhase(v1alpha1.PhaseCandidate)
	l.step()
	if got := l.namespaces(); len(got) != 2 {
		t.Fatalf("namespaces = %v, want one per case", got)
	}
	// Neither a similar name nor another run's label makes a namespace ours.
	others := map[string]map[string]string{
		run.Status.Baseline.Namespace + "-x": nil,
		"kube-verdict-2-other-baseline":      {verify.OwnerLabel: "other"},
	}
	for name, labels := range others {
		if err := l.sandbox.Tracker().Add(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels}}); err != nil {
			t.Fatal(err)
		}
	}

	// The run has to stay until the test cluster is clean.
	l.setUnreachable(true)
	if err := apiClient.Delete(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	blocked := l.until("blocked", func(run *v1alpha1.ValidationRun) bool {
		return meta.IsStatusConditionFalse(run.Status.Conditions, v1alpha1.ConditionCleanedUp)
	})
	condition := meta.FindStatusCondition(blocked.Status.Conditions, v1alpha1.ConditionCleanedUp)
	if !strings.Contains(condition.Message, "connection refused") || !strings.Contains(condition.Message, finalizer) {
		t.Errorf("the message does not explain the problem: %s", condition.Message)
	}
	if result := l.step(); result.RequeueAfter != cleanupRetry {
		t.Errorf("the next attempt is after %s", result.RequeueAfter)
	}

	l.setUnreachable(false)
	for range 5 {
		l.step()
	}
	err := apiClient.Get(t.Context(), client.ObjectKeyFromObject(run), &v1alpha1.ValidationRun{})
	if !apierrors.IsNotFound(err) {
		t.Errorf("the run still exists: %v", err)
	}
	if left := l.namespaces(); len(left) != len(others) {
		t.Errorf("namespaces = %v, want only the two of others", left)
	}
}

// moveBack lets time pass for the timeout of the current phase.
func (l *lab) moveBack() {
	l.t.Helper()
	run := read(l.t, l.name)
	past := metav1.NewTime(time.Now().Add(-time.Hour))
	run.Status.StartedAt = &past
	if run.Status.Baseline != nil {
		run.Status.Baseline.StartedAt = past
	}
	if err := apiClient.Status().Update(l.t.Context(), run); err != nil {
		l.t.Fatal(err)
	}
}

func TestUnreachableSandbox(t *testing.T) {
	t.Run("from the start", func(t *testing.T) {
		l := start(t, "patch-b.yaml", "unreachable-early")
		l.setUnreachable(true)
		l.untilPhase(v1alpha1.PhasePending)
		for range 5 {
			l.step()
		}
		if phase := read(t, l.name).Status.Phase; phase != v1alpha1.PhasePending {
			t.Fatalf("phase = %s; a short outage must not end the run", phase)
		}
		l.moveBack()
		run := l.untilDone()
		l.wantVerdict(run, verify.Inconclusive, "connection refused")
		l.wantEvidence(run)
	})
	t.Run("while running", func(t *testing.T) {
		l := start(t, "patch-b.yaml", "unreachable-late")
		l.untilPhase(v1alpha1.PhaseBaseline)
		l.setUnreachable(true)
		for range 5 {
			l.step()
		}
		if phase := read(t, l.name).Status.Phase; phase != v1alpha1.PhaseBaseline {
			t.Fatalf("phase = %s; a short outage must not end the run", phase)
		}
		l.moveBack()
		run := l.untilPhase(v1alpha1.PhaseCompleted)
		l.wantVerdict(run, verify.Inconclusive, "connection refused")
		l.wantEvidence(run)
		l.setUnreachable(false)
		l.untilDone()
	})
	t.Run("short outage", func(t *testing.T) {
		l := start(t, "patch-b.yaml", "unreachable-short")
		l.untilPhase(v1alpha1.PhaseCandidate)
		l.setUnreachable(true)
		for range 5 {
			l.step()
		}
		l.setUnreachable(false)
		l.wantVerdict(l.untilDone(), verify.Pass, "every check")
		l.wantCreated("deployments", 2)
	})
}

func TestWrongSandbox(t *testing.T) {
	namespaces := corev1.SchemeGroupVersion.WithResource("namespaces")
	remove := func(l *lab) error { return l.sandbox.Tracker().Delete(namespaces, "", SystemNamespace) }
	rename := func(l *lab) error {
		return l.sandbox.Tracker().Update(namespaces, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
			Name: SystemNamespace, Labels: map[string]string{SandboxLabel: "another"},
		}}, "")
	}
	tests := []struct {
		name, reason string
		change       func(*lab) error
	}{
		{"unmarked", "does not exist", remove},
		{"other-id", `its ID is "another"`, rename},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := start(t, "patch-b.yaml", "wrong-"+tt.name)
			if err := tt.change(l); err != nil {
				t.Fatal(err)
			}
			l.wantVerdict(l.untilDone(), verify.Inconclusive, tt.reason)
			if len(l.created) > 0 {
				t.Errorf("created in a foreign cluster: %v", l.created)
			}
		})
	}
	t.Run("changed while running", func(t *testing.T) {
		l := start(t, "patch-b.yaml", "wrong-later")
		l.untilPhase(v1alpha1.PhaseCandidate)
		if err := rename(l); err != nil {
			t.Fatal(err)
		}
		before := l.namespaces()
		run := l.untilPhase(v1alpha1.PhaseCompleted)
		l.wantVerdict(run, verify.Inconclusive, `its ID is "another"`)
		for range 3 {
			l.step()
		}
		if after := l.namespaces(); len(before) == 0 || len(after) != len(before) {
			t.Errorf("namespaces changed from %v to %v in a foreign cluster", before, after)
		}
		l.wantCreated("deployments", 1)
	})
	t.Run("no ID configured", func(t *testing.T) {
		if err := (Sandbox{Client: fake.NewClientset()}).check(t.Context()); !errors.Is(err, errWrongSandbox) {
			t.Errorf("error = %v", err)
		}
	})
}

func TestRejectedPatchNeverRuns(t *testing.T) {
	l := newLab(t, "rejected")
	run := sample(t, "patch-a.yaml", l.name)
	run.Spec.Patch.Raw = []byte(`{"spec":{"template":{"spec":{"hostNetwork":true}}}}`)
	if err := create(t, run); err != nil {
		t.Fatal(err)
	}
	run = l.untilDone()
	l.wantVerdict(run, verify.Inconclusive, "hostNetwork")
	l.wantEvidence(run)
	if !meta.IsStatusConditionFalse(run.Status.Conditions, v1alpha1.ConditionAccepted) {
		t.Errorf("conditions = %+v", run.Status.Conditions)
	}
	if actions := l.sandbox.Actions(); len(actions) > 0 {
		t.Errorf("the test cluster was used: %v", actions)
	}
}

func TestUnusableBaselineStopsTheRun(t *testing.T) {
	l := newLab(t, "bad-baseline")
	run := sample(t, "patch-b.yaml", l.name)
	// The simulated demo crashes with this setting, now already without a patch.
	run.Spec.Baseline.Raw = []byte(strings.Replace(string(run.Spec.Baseline.Raw), `"readOnlyRootFilesystem":false`, `"readOnlyRootFilesystem":true`, 1))
	if err := create(t, run); err != nil {
		t.Fatal(err)
	}
	run = l.untilDone()
	l.wantVerdict(run, verify.Inconclusive, "baseline is not usable")
	l.wantEvidence(run)
	l.wantCreated("deployments", 1)
	if run.Status.Candidate != nil {
		t.Error("the status contains a candidate that never ran")
	}
}

// TestOtherImageIsNoComparison depends on the images of the baseline, which only
// the status still knows by then.
func TestOtherImageIsNoComparison(t *testing.T) {
	l := start(t, "patch-b.yaml", "other-image")
	l.candidateImage = "sha256:2"
	l.wantVerdict(l.untilDone(), verify.Inconclusive, "different image")
}

func TestNoVerdictWithoutEvidence(t *testing.T) {
	l := newLab(t, "no-evidence")
	run := sample(t, "patch-a.yaml", l.name)
	run.Spec.Patch.Raw = []byte(`{}`) // rejected, so the report is written at once
	if err := create(t, run); err != nil {
		t.Fatal(err)
	}
	foreign := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: evidenceName(run)}}
	if err := apiClient.Create(t.Context(), foreign); err != nil {
		t.Fatal(err)
	}
	l.step() // adds the finalizer
	if _, err := l.reconciler().Reconcile(t.Context(), l.request()); err == nil {
		t.Error("the missing evidence was not reported")
	}
	if status := read(t, l.name).Status; status.Verdict != "" || status.Phase == v1alpha1.PhaseCompleted {
		t.Errorf("phase %s with verdict %q, but there is no evidence", status.Phase, status.Verdict)
	}
	if err := apiClient.Delete(t.Context(), foreign); err != nil {
		t.Fatal(err)
	}
	l.wantEvidence(l.untilDone())
}

func TestForeignEvidenceIsNotOverwritten(t *testing.T) {
	l := start(t, "patch-b.yaml", "foreign-evidence")
	run := l.untilPhase(v1alpha1.PhaseBaseline)
	foreign := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: evidenceName(run)}, Data: map[string]string{"key": "value"}}
	if err := apiClient.Create(t.Context(), foreign); err != nil {
		t.Fatal(err)
	}
	var err error
	for range 10 {
		if _, err = l.reconciler().Reconcile(t.Context(), l.request()); err != nil {
			break
		}
	}
	if err == nil || !strings.Contains(err.Error(), "does not belong to this run") {
		t.Fatalf("error = %v", err)
	}
	if verdict := read(t, l.name).Status.Verdict; verdict != "" {
		t.Errorf("verdict %s without evidence", verdict)
	}
	if err := apiClient.Get(t.Context(), client.ObjectKeyFromObject(foreign), foreign); err != nil || len(foreign.Data) != 1 {
		t.Errorf("the ConfigMap was changed: %v, %v", foreign.Data, err)
	}
	if err := apiClient.Delete(t.Context(), foreign); err != nil {
		t.Fatal(err)
	}
	l.wantVerdict(l.untilDone(), verify.Pass, "every check")
}

func TestLongNameIsRejected(t *testing.T) {
	if err := create(t, sample(t, "patch-a.yaml", strings.Repeat("a", 64))); err == nil || !strings.Contains(err.Error(), "63") {
		t.Fatalf("error = %v", err)
	}
}

// TestManager checks the wiring that the other tests skip: runs are noticed,
// come back on their own, and are cleaned up when deleted.
func TestManager(t *testing.T) {
	l := newLab(t, "managed")
	ctx, stop := context.WithCancel(t.Context())
	manager, err := NewManager(apiConfig, l.reconciler(), Options{Log: logr.Discard(), HealthAddress: "0", LockNamespace: "default"})
	if err != nil {
		t.Fatal(err)
	}
	stopped := make(chan error, 1)
	go func() { stopped <- manager.Start(ctx) }()
	defer func() {
		stop()
		if err := <-stopped; err != nil {
			t.Errorf("manager: %v", err)
		}
	}()

	wait := func(what string, done func() bool) {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); !done(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting until the run is %s", what)
			}
		}
	}
	run := sample(t, "patch-b.yaml", l.name)
	if err := create(t, run); err != nil {
		t.Fatal(err)
	}
	wait("completed", func() bool {
		run = read(t, l.name)
		return run.Status.Phase == v1alpha1.PhaseCompleted && len(run.Finalizers) == 0
	})
	l.wantVerdict(run, verify.Pass, "every check")
	l.wantCreated("deployments", 2)

	l.setUnreachable(true)
	second := sample(t, "patch-b.yaml", "managed-deleted")
	if err := create(t, second); err != nil {
		t.Fatal(err)
	}
	wait("pending", func() bool { return read(t, second.Name).Status.Phase == v1alpha1.PhasePending })
	if err := apiClient.Delete(t.Context(), second); err != nil {
		t.Fatal(err)
	}
	wait("deleted", func() bool {
		return apierrors.IsNotFound(apiClient.Get(t.Context(), client.ObjectKeyFromObject(second), &v1alpha1.ValidationRun{}))
	})
}
