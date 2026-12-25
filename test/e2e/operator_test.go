//go:build e2e

package e2e

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	"github.com/fahrimert/kube-verdict-2/api/v1alpha1"
	"github.com/fahrimert/kube-verdict-2/internal/controller"
	"github.com/fahrimert/kube-verdict-2/internal/evidence"
	"github.com/fahrimert/kube-verdict-2/internal/policy"
	"github.com/fahrimert/kube-verdict-2/internal/verify"
)

const (
	operatorNamespace = "kube-verdict-2-system"
	// lockTimeout is how long a new operator may wait for the lock of a killed
	// one, with some room.
	lockTimeout = 45 * time.Second
	runTimeout  = 90 * time.Second
)

var samples = filepath.Join(repoRoot, "demo", "validationruns")

// installation is the operator with its two clusters.
type installation struct {
	name, runsDir string
	control       client.Client
	sandbox       *kubernetes.Clientset
}

func (i installation) node(role string) string {
	return "kube-verdict-2-" + i.name + "-" + role + "-control-plane"
}

func (i installation) kubeconfig(role string) string {
	return filepath.Join(i.runsDir, i.name+"-"+role, "kubeconfig")
}

func (i installation) command(args ...string) *exec.Cmd {
	return exec.Command(cliPath, append([]string{args[0], "--name", i.name, "--runs-dir", i.runsDir, "--kind", kindPath}, args[1:]...)...)
}

// install runs the same commands as a user and removes everything after the
// test.
func install(t *testing.T) installation {
	t.Helper()
	i := installation{name: fmt.Sprintf("e2e%x", randomBytes(3)), runsDir: t.TempDir()}
	t.Cleanup(func() {
		if out, err := i.command("uninstall").CombinedOutput(); err != nil {
			t.Errorf("uninstall: %v\n%s", err, out)
		}
		for _, role := range []string{"control", "sandbox"} {
			assertGone(t, i.name+"-"+role, i.runsDir)
		}
	})
	for _, command := range []*exec.Cmd{i.command("install"), i.command("load-image", demoImage), i.command("load-image", demoRootImage)} {
		if out, err := command.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}

	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	config, err := clientcmd.BuildConfigFromFlags("", i.kubeconfig("control"))
	if err != nil {
		t.Fatal(err)
	}
	if i.control, err = client.New(config, client.Options{Scheme: scheme}); err != nil {
		t.Fatal(err)
	}
	if config, err = clientcmd.BuildConfigFromFlags("", i.kubeconfig("sandbox")); err != nil {
		t.Fatal(err)
	}
	if i.sandbox, err = kubernetes.NewForConfig(config); err != nil {
		t.Fatal(err)
	}
	return i
}

func randomBytes(n int) []byte {
	data := make([]byte, n)
	_, _ = rand.Read(data) // never fails, see crypto/rand
	return data
}

// eventually waits for a condition. It never succeeds because time passed.
func eventually(t *testing.T, limit time.Duration, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(limit); !done(); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("after %s still waiting until %s", limit, what)
		}
	}
}

// start creates a run with the working patch, optionally changed.
func (i installation) start(t *testing.T, name string, change func(*v1alpha1.ValidationRunSpec)) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(samples, "patch-b.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	run := &v1alpha1.ValidationRun{}
	if err := yaml.UnmarshalStrict(data, run); err != nil {
		t.Fatal(err)
	}
	run.Name, run.Namespace = name, "default"
	if change != nil {
		change(&run.Spec)
	}
	if err := i.control.Create(t.Context(), run); err != nil {
		t.Fatal(err)
	}
}

func (i installation) read(t *testing.T, name string) *v1alpha1.ValidationRun {
	t.Helper()
	run := &v1alpha1.ValidationRun{}
	if err := i.control.Get(t.Context(), client.ObjectKey{Namespace: "default", Name: name}, run); err != nil {
		t.Fatal(err)
	}
	return run
}

func (i installation) waitForPhase(t *testing.T, name string, phase v1alpha1.Phase) *v1alpha1.ValidationRun {
	t.Helper()
	var run *v1alpha1.ValidationRun
	eventually(t, runTimeout, name+" is "+string(phase), func() bool {
		run = i.read(t, name)
		return run.Status.Phase == phase
	})
	return run
}

func (i installation) waitForCleanup(t *testing.T, name string) {
	t.Helper()
	eventually(t, runTimeout, name+" is cleaned up", func() bool {
		return meta.IsStatusConditionTrue(i.read(t, name).Status.Conditions, v1alpha1.ConditionCleanedUp)
	})
	if left := i.namespaces(t, i.read(t, name)); len(left) > 0 {
		t.Errorf("%s says that it is cleaned up, but left %v", name, left)
	}
}

// namespaces lists the test namespaces of a run. It goes by name as well, in
// case the owner label was lost.
func (i installation) namespaces(t *testing.T, run *v1alpha1.ValidationRun) []string {
	t.Helper()
	list, err := i.sandbox.CoreV1().Namespaces().List(t.Context(), metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, namespace := range list.Items {
		if namespace.Labels[verify.OwnerLabel] == string(run.UID) || strings.Contains(namespace.Name, string(run.UID)) {
			names = append(names, namespace.Name)
		}
	}
	return names
}

func wantVerdict(t *testing.T, run *v1alpha1.ValidationRun, verdict verify.Verdict, reason string) {
	t.Helper()
	if run.Status.Verdict != string(verdict) || !strings.Contains(run.Status.Reason, reason) {
		t.Errorf("%s: got %s (%s), want %s with %q", run.Name, run.Status.Verdict, run.Status.Reason, verdict, reason)
	}
}

// report reads the evidence of a run and compares its checksum.
func (i installation) report(t *testing.T, run *v1alpha1.ValidationRun) evidence.Report {
	t.Helper()
	var report evidence.Report
	if run.Status.Evidence == nil {
		t.Fatalf("%s has no evidence", run.Name)
	}
	configMap := &corev1.ConfigMap{}
	if err := i.control.Get(t.Context(), client.ObjectKey{Namespace: run.Namespace, Name: run.Status.Evidence.ConfigMap}, configMap); err != nil {
		t.Fatal(err)
	}
	data := []byte(configMap.Data[evidence.JSONFile])
	if sum := fmt.Sprintf("%x", sha256.Sum256(data)); sum != run.Status.Evidence.SHA256 {
		t.Errorf("%s: the checksum of the evidence is %s, the status says %s", run.Name, sum, run.Status.Evidence.SHA256)
	}
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatal(err)
	}
	return report
}

// TestOperator uses one installation for all scenarios. It does not run in
// parallel with other tests, because it already needs two clusters.
func TestOperator(t *testing.T) {
	i := install(t)
	// These do not disturb each other, so they share the operator like runs of
	// different users would.
	t.Run("together", func(t *testing.T) {
		t.Run("samples", i.testSamples)
		t.Run("target policy", i.testTargetPolicy)
		t.Run("missing image", i.testMissingImage)
		t.Run("deleted run", i.testDeletedRun)
	})
	// These break something that all runs depend on.
	t.Run("killed operator", i.testKilledOperator)
	t.Run("lost test cluster", i.testLostTestCluster)
	t.Run("unmarked test cluster", i.testUnmarkedTestCluster)
}

// testSamples follows the README, with kubectl.
func (i installation) testSamples(t *testing.T) {
	t.Parallel()
	kubectl := func(args ...string) string {
		out, err := exec.Command("kubectl", append([]string{"--kubeconfig", i.kubeconfig("control")}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("kubectl %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	kubectl("apply", "-f", samples)
	a := i.waitForPhase(t, "demo-patch-a", v1alpha1.PhaseCompleted)
	b := i.waitForPhase(t, "demo-patch-b", v1alpha1.PhaseCompleted)
	wantVerdict(t, a, verify.Fail, "exited with code 1")
	wantVerdict(t, b, verify.Pass, "every check")
	var baseline *verify.CaseResult
	var candidates []verify.CandidateResult
	for _, name := range []string{"demo-patch-c", "demo-patch-d", "demo-patch-e"} {
		report := i.report(t, i.waitForPhase(t, name, v1alpha1.PhaseCompleted))
		baseline, candidates = report.Baseline, append(candidates, report.Candidates...)
		i.waitForCleanup(t, name)
	}
	checkNonRoot(t, baseline, candidates)

	list := kubectl("get", "validationruns", a.Name, b.Name)
	t.Logf("\n%s", list)
	lines := strings.Split(strings.TrimSpace(list), "\n")
	if len(lines) != 3 || !strings.Contains(lines[1], "FAIL") || !strings.Contains(lines[2], "PASS") {
		t.Errorf("kubectl get does not show the verdicts:\n%s", list)
	}
	if out := kubectl("describe", "validationrun", a.Name); !strings.Contains(out, a.Status.Reason) || !strings.Contains(out, a.Status.Evidence.ConfigMap) {
		t.Errorf("kubectl describe does not show the reason and the evidence:\n%s", out)
	}

	// The operator reads logs and events with its limited rights. It would go on
	// without them, so nothing else would show that they are missing.
	for _, run := range []*v1alpha1.ValidationRun{a, b} {
		report := i.report(t, run)
		for _, c := range []*verify.CaseResult{report.Baseline, report.Candidates[0].Case} {
			if len(c.Details.Logs) == 0 || len(c.Details.Events) == 0 {
				t.Errorf("%s: %s has %d logs and %d events", run.Name, c.Name, len(c.Details.Logs), len(c.Details.Events))
			}
		}
	}
	if logs := i.report(t, a).Candidates[0].Case.Details.Logs; !strings.Contains(fmt.Sprint(logs), "read-only file system") {
		t.Errorf("patch A logs = %v, want the read-only file system error", logs)
	}
	i.waitForCleanup(t, a.Name)
	i.waitForCleanup(t, b.Name)
}

// testTargetPolicy tries patches A and B again, this time with Kyverno. The
// samples cover the same patches without it.
func (i installation) testTargetPolicy(t *testing.T) {
	t.Parallel()
	i.start(t, "target-b", func(spec *v1alpha1.ValidationRunSpec) { spec.TargetPolicy = policy.ReadOnlyRoot })
	i.start(t, "target-a", func(spec *v1alpha1.ValidationRunSpec) {
		spec.TargetPolicy = policy.ReadOnlyRoot
		spec.Patch.Raw = []byte(`{"spec":{"template":{"spec":{"containers":[{"name":"demo","securityContext":{"readOnlyRootFilesystem":true}}]}}}}`)
	})
	a := i.waitForPhase(t, "target-a", v1alpha1.PhaseCompleted)
	b := i.waitForPhase(t, "target-b", v1alpha1.PhaseCompleted)
	wantVerdict(t, a, verify.Fail, "exited with code 1")
	wantVerdict(t, b, verify.Pass, "every check")
	for _, run := range []*v1alpha1.ValidationRun{a, b} {
		before, after := run.Status.Baseline, run.Status.Candidate
		if !slices.Equal(before.Violations, []string{policy.ReadOnlyRoot}) || len(after.Violations) > 0 {
			t.Errorf("%s: violations = %v before and %v after the patch", run.Name, before.Violations, after.Violations)
		}
		if !strings.Contains(after.PolicySet, "Kyverno "+policy.KyvernoVersion) || before.PolicySet != after.PolicySet {
			t.Errorf("%s: judged by %q and %q", run.Name, before.PolicySet, after.PolicySet)
		}
		if found := i.report(t, run).Baseline.Details.Violations; len(found) != 1 || found[0].Message == "" {
			t.Errorf("%s: the report explains the finding with %+v", run.Name, found)
		}
		i.waitForCleanup(t, run.Name)
	}
}

func (i installation) testMissingImage(t *testing.T) {
	t.Parallel()
	const name = "missing-image"
	i.start(t, name, func(spec *v1alpha1.ValidationRunSpec) {
		spec.Baseline.Raw = []byte(strings.Replace(string(spec.Baseline.Raw), demoImage, "kube-verdict-2/does-not-exist:dev", 1))
	})
	run := i.waitForPhase(t, name, v1alpha1.PhaseCompleted)
	wantVerdict(t, run, verify.Inconclusive, "ErrImageNeverPull")
	i.waitForCleanup(t, name)
}

func (i installation) testDeletedRun(t *testing.T) {
	t.Parallel()
	// Similar to a test namespace, but it belongs to nobody.
	const bystander = "kube-verdict-2-bystander-baseline"
	_, err := i.sandbox.CoreV1().Namespaces().Create(t.Context(), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: bystander}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	const name = "deleted"
	i.start(t, name, nil)
	run := i.waitForPhase(t, name, v1alpha1.PhaseCandidate)
	if len(i.namespaces(t, run)) == 0 {
		t.Fatal("the run has no namespaces yet, so this test proves nothing")
	}
	if err := i.control.Delete(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	eventually(t, runTimeout, "the run is deleted", func() bool {
		return apierrors.IsNotFound(i.control.Get(t.Context(), client.ObjectKeyFromObject(run), &v1alpha1.ValidationRun{}))
	})
	if left := i.namespaces(t, run); len(left) > 0 {
		t.Errorf("the run is gone, but left %v", left)
	}
	namespace, err := i.sandbox.CoreV1().Namespaces().Get(t.Context(), bystander, metav1.GetOptions{})
	if err != nil || namespace.DeletionTimestamp != nil {
		t.Errorf("a namespace of someone else was deleted: %v", err)
	}
}

// operatorRestarts returns how often the operator's container was restarted.
func (i installation) operatorRestarts(t *testing.T) int32 {
	t.Helper()
	pods := &corev1.PodList{}
	if err := i.control.List(t.Context(), pods, client.InNamespace(operatorNamespace)); err != nil {
		t.Fatal(err)
	}
	if len(pods.Items) != 1 || len(pods.Items[0].Status.ContainerStatuses) != 1 {
		t.Fatalf("found %d operator Pods", len(pods.Items))
	}
	return pods.Items[0].Status.ContainerStatuses[0].RestartCount
}

// testKilledOperator kills the process, so that it cannot finish anything or
// give its lock back.
func (i installation) testKilledOperator(t *testing.T) {
	const name = "killed-operator"
	pods, stop := i.recordPods(t)
	restarts := i.operatorRestarts(t)
	i.start(t, name, nil)
	i.waitForPhase(t, name, v1alpha1.PhaseBaseline)
	if out, err := exec.Command("docker", "exec", i.node("control"), "pkill", "-KILL", "-f", "^/operator").CombinedOutput(); err != nil {
		t.Fatalf("kill the operator: %v %s", err, out)
	}
	eventually(t, lockTimeout, "the operator is started again", func() bool { return i.operatorRestarts(t) > restarts })
	interrupted := i.read(t, name)
	if interrupted.Status.Phase == v1alpha1.PhaseCompleted {
		t.Fatal("the run was finished before the operator died, so this test proves nothing")
	}

	run := i.waitForPhase(t, name, v1alpha1.PhaseCompleted)
	wantVerdict(t, run, verify.Pass, "every check")
	i.report(t, run)
	if !run.Status.Baseline.StartedAt.Equal(&interrupted.Status.Baseline.StartedAt) {
		t.Error("the baseline was started again")
	}
	i.waitForCleanup(t, name)
	stop()
	for _, c := range []*v1alpha1.CaseStatus{run.Status.Baseline, run.Status.Candidate} {
		if seen := pods[c.Namespace]; len(seen) != 1 {
			t.Errorf("%d different Pods ran in %s, want 1", len(seen), c.Namespace)
		}
	}
}

// recordPods collects the UIDs of all Pods by namespace until stop is called.
func (i installation) recordPods(t *testing.T) (pods map[string]map[types.UID]bool, stop func()) {
	pods = map[string]map[types.UID]bool{}
	ctx, cancel := context.WithCancel(t.Context())
	var done sync.WaitGroup
	done.Go(func() {
		for ; ctx.Err() == nil; time.Sleep(100 * time.Millisecond) {
			list, err := i.sandbox.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
			if err != nil {
				continue
			}
			for _, pod := range list.Items {
				if pods[pod.Namespace] == nil {
					pods[pod.Namespace] = map[types.UID]bool{}
				}
				pods[pod.Namespace][pod.UID] = true
			}
		}
	})
	return pods, func() { cancel(); done.Wait() }
}

// testLostTestCluster stops the test cluster in the middle of a run and starts
// it again after the verdict.
func (i installation) testLostTestCluster(t *testing.T) {
	const name = "lost-cluster"
	docker := func(args ...string) {
		if out, err := exec.Command("docker", append(args, i.node("sandbox"))...).CombinedOutput(); err != nil {
			t.Fatalf("docker %v: %v %s", args, err, out)
		}
	}
	i.start(t, name, func(spec *v1alpha1.ValidationRunSpec) { spec.TimeoutSeconds = 10 })
	i.waitForPhase(t, name, v1alpha1.PhaseBaseline)
	docker("kill")
	if phase := i.read(t, name).Status.Phase; phase == v1alpha1.PhaseCompleted {
		t.Fatal("the run was finished before the cluster was stopped, so this test proves nothing")
	}

	run := i.waitForPhase(t, name, v1alpha1.PhaseCompleted)
	wantVerdict(t, run, verify.Inconclusive, "infrastructure error")
	i.report(t, run)
	eventually(t, runTimeout, "the failed cleanup is reported", func() bool {
		return meta.IsStatusConditionFalse(i.read(t, name).Status.Conditions, v1alpha1.ConditionCleanedUp)
	})
	docker("start")
	eventually(t, runTimeout, "the test cluster answers again", func() bool {
		_, err := i.sandbox.CoreV1().Namespaces().List(t.Context(), metav1.ListOptions{})
		return err == nil
	})
	i.waitForCleanup(t, name)
}

func (i installation) testUnmarkedTestCluster(t *testing.T) {
	const name = "unmarked"
	mark := func(value string) {
		patch := fmt.Sprintf(`{"metadata":{"labels":{%q:%s}}}`, controller.SandboxLabel, value)
		if _, err := i.sandbox.CoreV1().Namespaces().Patch(t.Context(), operatorNamespace, types.MergePatchType, []byte(patch), metav1.PatchOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	mark("null")
	pods, stop := i.recordPods(t)
	i.start(t, name, nil)
	run := i.waitForPhase(t, name, v1alpha1.PhaseCompleted)
	stop()
	wantVerdict(t, run, verify.Inconclusive, "not the expected test cluster")
	if created := i.namespaces(t, run); len(created) > 0 || run.Status.Baseline != nil {
		t.Errorf("the operator used the cluster: %v", created)
	}
	for namespace := range pods {
		if strings.Contains(namespace, string(run.UID)) {
			t.Errorf("a Pod ran in %s", namespace)
		}
	}
}
