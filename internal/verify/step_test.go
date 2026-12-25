package verify

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"
)

func testCase() Case { return Case{"patch", "kube-verdict-2-x", deployment(true)} }

// finishCase calls step until the case is done.
func finishCase(t *testing.T, step func() bool) {
	t.Helper()
	for range 200 {
		if step() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the case never finished")
}

func created(e Experiment, resource string) int {
	count := 0
	for _, action := range e.Client.(*fake.Clientset).Actions() {
		if action.Matches("create", resource) {
			count++
		}
	}
	return count
}

// TestStepContinuesAfterRestart keeps nothing but the stored result between
// two steps, like an operator that is restarted all the time.
func TestStepContinuesAfterRestart(t *testing.T) {
	smokeCalls := 0
	experiment := newExperiment(t, ready)
	experiment.Smoke = func(context.Context, string) SmokeResult {
		if smokeCalls++; smokeCalls < 3 {
			return SmokeResult{Unknown, "no answer yet"}
		}
		return SmokeResult{Passed, "ok"}
	}

	stored := []byte(`{}`)
	steps := 0
	var result CaseResult
	finishCase(t, func() bool {
		steps++
		result = CaseResult{}
		if err := json.Unmarshal(stored, &result); err != nil {
			t.Fatal(err)
		}
		done := experiment.Step(t.Context(), testCase(), &result)
		var err error
		if stored, err = json.Marshal(result); err != nil {
			t.Fatal(err)
		}
		return done
	})

	if steps < 3 {
		t.Errorf("finished in %d steps, so nothing was continued", steps)
	}
	if want := (Observation{Applied: Passed, Security: Passed, Ready: Passed, Smoke: Passed}); !reflect.DeepEqual(result.Observation, want) {
		t.Errorf("observation = %+v, want %+v", result.Observation, want)
	}
	if got := created(experiment, "deployments"); got != 1 {
		t.Errorf("created %d deployments, want 1", got)
	}
	// A finished case stays as it is.
	before := result
	if !experiment.Step(t.Context(), testCase(), &result) || result.FinishedAt != before.FinishedAt {
		t.Error("a finished case was run again")
	}
}

func TestStepCompletesHalfFinishedSetup(t *testing.T) {
	experiment := newExperiment(t, ready)
	failures := 2
	experiment.Client.(*fake.Clientset).PrependReactor("create", "services", func(clienttesting.Action) (bool, runtime.Object, error) {
		failures--
		return failures >= 0, nil, errors.New("connection refused")
	})
	var result CaseResult
	finishCase(t, func() bool { return experiment.Step(t.Context(), testCase(), &result) })
	if result.Observation.InfraError != "" || result.Observation.Smoke != Passed {
		t.Errorf("observation = %+v, want a case that recovered", result.Observation)
	}
	if got := created(experiment, "namespaces"); got != 1 {
		t.Errorf("created %d namespaces, want 1", got)
	}
}

func TestStepRefusesForeignNamespace(t *testing.T) {
	tests := []struct {
		name   string
		owner  string
		labels map[string]string
	}{
		{"another run", "run-1", map[string]string{OwnerLabel: "run-2"}},
		{"no owner", "run-1", nil},
		{"run without an ID", "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			experiment := newExperiment(t, ready)
			experiment.Owner = tt.owner
			existing := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: testCase().Namespace, Labels: tt.labels}}
			if err := experiment.Client.(*fake.Clientset).Tracker().Add(existing); err != nil {
				t.Fatal(err)
			}
			var result CaseResult
			if !experiment.Step(t.Context(), testCase(), &result) {
				t.Fatal("want the case to end at once")
			}
			if result.Observation.InfraError == "" {
				t.Error("want an infrastructure error")
			}
			for _, action := range experiment.Client.(*fake.Clientset).Actions() {
				if verb := action.GetVerb(); verb != "get" && verb != "list" {
					t.Errorf("the namespace was changed: %s %s", verb, action.GetResource().Resource)
				}
			}
		})
	}
}

// TestStepNeverStartsTwice deletes the workload while the smoke test has no
// answer yet. Creating it again would silently begin a second experiment.
func TestStepNeverStartsTwice(t *testing.T) {
	for _, resource := range []string{"namespaces", "deployments"} {
		t.Run(resource, func(t *testing.T) {
			experiment := newExperiment(t, ready)
			experiment.Smoke = func(context.Context, string) SmokeResult { return SmokeResult{Unknown, "no answer"} }
			var result CaseResult
			if experiment.Step(t.Context(), testCase(), &result); result.Details.Pod == nil {
				// The Pod appears together with the Deployment, one look later.
				experiment.Step(t.Context(), testCase(), &result)
			}
			if result.Details.Pod == nil {
				t.Fatal("no Pod was seen")
			}
			c := testCase()
			var err error
			if resource == "namespaces" {
				err = experiment.Client.CoreV1().Namespaces().Delete(t.Context(), c.Namespace, metav1.DeleteOptions{})
			} else {
				err = experiment.Client.AppsV1().Deployments(c.Namespace).Delete(t.Context(), c.Deployment.Name, metav1.DeleteOptions{})
			}
			if err != nil {
				t.Fatal(err)
			}
			if !experiment.Step(t.Context(), c, &result) || result.Observation.InfraError == "" {
				t.Errorf("observation = %+v, want the case to end with an infrastructure error", result.Observation)
			}
			if got := created(experiment, "deployments"); got != 1 {
				t.Errorf("created %d deployments, want 1", got)
			}
		})
	}
}

func TestPermanentErrorEndsCaseAtOnce(t *testing.T) {
	experiment := newExperiment(t, ready)
	experiment.CaseTimeout = time.Hour
	experiment.Client.(*fake.Clientset).PrependReactor("create", "deployments", func(clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(corev1.Resource("deployments"), "demo", errors.New("not allowed"))
	})
	var result CaseResult
	if !experiment.Step(t.Context(), testCase(), &result) || result.Observation.InfraError == "" {
		t.Errorf("observation = %+v, want an immediate infrastructure error", result.Observation)
	}
}

func TestResultSurvivesStorage(t *testing.T) {
	for _, want := range []Result{Unknown, Passed, Failed} {
		data, err := json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		var got Result
		if err := json.Unmarshal(data, &got); err != nil || got != want {
			t.Errorf("%s became %q, %v; want %q", data, got, err, want)
		}
	}
	var got Result
	if err := json.Unmarshal([]byte(`"passed "`), &got); err == nil {
		t.Errorf("damaged value was read as %q", got)
	}
}
