//go:build envtest

package controller

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/yaml"

	"github.com/fahrimert/kube-verdict-2/api/v1alpha1"
	"github.com/fahrimert/kube-verdict-2/internal/candidate"
	"github.com/fahrimert/kube-verdict-2/internal/policy"
)

const demo = "../../demo"

// apiClient talks to a real API server without any nodes. It is started for
// these tests only.
var (
	apiConfig *rest.Config
	apiClient client.WithWatch
)

func TestMain(m *testing.M) {
	os.Exit(runTests(m))
}

func runTests(m *testing.M) int {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		log.Print("KUBEBUILDER_ASSETS is not set; use 'make tools' and 'make check'")
		return 1
	}
	server := &envtest.Environment{CRDDirectoryPaths: []string{"../../config/crd"}, ErrorIfCRDPathMissing: true}
	var err error
	if apiConfig, err = server.Start(); err != nil {
		log.Printf("start API server: %v", err)
		return 1
	}
	defer func() { _ = server.Stop() }()
	scheme, err := newScheme()
	if err != nil {
		log.Print(err)
		return 1
	}
	if apiClient, err = client.NewWithWatch(apiConfig, client.Options{Scheme: scheme}); err != nil {
		log.Print(err)
		return 1
	}
	return m.Run()
}

func readDemo(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(demo, name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// sample returns a demo ValidationRun under a name of its own.
func sample(t *testing.T, file, name string) *v1alpha1.ValidationRun {
	t.Helper()
	run := &v1alpha1.ValidationRun{}
	if err := yaml.UnmarshalStrict(readDemo(t, "validationruns/"+file), run); err != nil {
		t.Fatal(err)
	}
	run.Name, run.Namespace = name, "default"
	return run
}

// create stores a run and deletes it after the test.
func create(t *testing.T, run *v1alpha1.ValidationRun) error {
	t.Helper()
	err := apiClient.Create(t.Context(), run)
	if err == nil {
		// The test's own context is already cancelled at this point.
		t.Cleanup(func() {
			if err := apiClient.Delete(context.Background(), run); client.IgnoreNotFound(err) != nil {
				t.Errorf("delete run: %v", err)
			}
		})
	}
	return err
}

func read(t *testing.T, name string) *v1alpha1.ValidationRun {
	t.Helper()
	run := &v1alpha1.ValidationRun{}
	if err := apiClient.Get(t.Context(), client.ObjectKey{Namespace: "default", Name: name}, run); err != nil {
		t.Fatal(err)
	}
	return run
}

// TestSamplesMatchTheCommandLine stores each sample, reads it back, and expects
// exactly the workload that the command line builds from the demo files.
func TestSamplesMatchTheCommandLine(t *testing.T) {
	service, err := candidate.ParseService(readDemo(t, "manifests/service.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ file, baseline, target string }{
		{"patch-a.yaml", "baseline.yaml", ""},
		{"patch-b.yaml", "baseline.yaml", ""},
		{"patch-c.yaml", "baseline-root.yaml", policy.NonRoot},
		{"patch-d.yaml", "baseline-root.yaml", policy.NonRoot},
		{"patch-e.yaml", "baseline-root.yaml", policy.NonRoot},
	} {
		file := tt.file
		t.Run(file, func(t *testing.T) {
			baseline, err := candidate.ParseBaseline(readDemo(t, "manifests/"+tt.baseline))
			if err != nil {
				t.Fatal(err)
			}
			want, err := candidate.Build(baseline, readDemo(t, "manifests/"+file), tt.target)
			if err != nil {
				t.Fatal(err)
			}
			name := "sample-" + strings.TrimSuffix(file, ".yaml")
			if err := create(t, sample(t, file, name)); err != nil {
				t.Fatal(err)
			}
			stored := read(t, name)
			if stored.Spec.TargetPolicy != tt.target {
				t.Errorf("target = %q, want %q", stored.Spec.TargetPolicy, tt.target)
			}
			if stored.Spec.TimeoutSeconds != 90 {
				t.Errorf("timeout = %d, want the default of 90", stored.Spec.TimeoutSeconds)
			}
			got, err := parseInputs(stored.Spec)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.baseline, baseline) || !reflect.DeepEqual(got.service, service) || !reflect.DeepEqual(got.candidate, want) {
				t.Error("the stored sample differs from the demo files")
			}
		})
	}
}

func TestAPIRejectsInvalidRuns(t *testing.T) {
	tests := []struct {
		name, want string
		change     func(*v1alpha1.ValidationRunSpec)
	}{
		{"no-baseline", "spec.baseline", func(s *v1alpha1.ValidationRunSpec) { s.Baseline.Raw = nil }},
		{"no-patch", "spec.patch", func(s *v1alpha1.ValidationRunSpec) { s.Patch.Raw = nil }},
		{"patch-is-text", "spec.patch", func(s *v1alpha1.ValidationRunSpec) { s.Patch.Raw = []byte(`"text"`) }},
		{"statefulset", "baseline must be an apps/v1 Deployment", func(s *v1alpha1.ValidationRunSpec) {
			s.Baseline.Raw = []byte(`{"apiVersion":"apps/v1","kind":"StatefulSet","metadata":{"name":"x"}}`)
		}},
		{"baseline-without-kind", "kind", func(s *v1alpha1.ValidationRunSpec) { s.Baseline.Raw = []byte(`{"apiVersion":"apps/v1"}`) }},
		{"ingress-as-service", "service must be a v1 Service", func(s *v1alpha1.ValidationRunSpec) {
			s.Service.Raw = []byte(`{"apiVersion":"networking.k8s.io/v1","kind":"Ingress","metadata":{"name":"x"}}`)
		}},
		{"unknown-policy", "spec.targetPolicy", func(s *v1alpha1.ValidationRunSpec) { s.TargetPolicy = "mine" }},
		{"timeout-too-short", "timeoutSeconds", func(s *v1alpha1.ValidationRunSpec) { s.TimeoutSeconds = 1 }},
		{"timeout-too-long", "timeoutSeconds", func(s *v1alpha1.ValidationRunSpec) { s.TimeoutSeconds = 3600 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := sample(t, "patch-a.yaml", tt.name)
			tt.change(&run.Spec)
			if err := create(t, run); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

// TestOperatorRejectsWhatTheAPICannot covers mistakes deep inside the
// manifests. The API server has to keep them as written for us to see them.
func TestOperatorRejectsWhatTheAPICannot(t *testing.T) {
	tests := []struct{ name, patch, want string }{
		{"denied-field", `{"spec":{"template":{"spec":{"hostNetwork":true}}}}`, "not allowed: spec.template.spec.hostNetwork"},
		{"misspelled-field", `{"spec":{"template":{"spec":{"containers":[{"name":"demo","securityContext":{"readOnlyRootFileSystem":true}}]}}}}`, "unknown field"},
		{"empty-patch", `{}`, "does not change"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := sample(t, "patch-a.yaml", tt.name)
			run.Spec.Patch.Raw = []byte(tt.patch)
			if err := create(t, run); err != nil {
				t.Fatal(err)
			}
			if _, err := parseInputs(read(t, tt.name).Spec); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestSpecCannotChange(t *testing.T) {
	const name = "immutable"
	if err := create(t, sample(t, "patch-a.yaml", name)); err != nil {
		t.Fatal(err)
	}
	changes := map[string]func(*v1alpha1.ValidationRun){
		"target":  func(r *v1alpha1.ValidationRun) { r.Spec.TargetPolicy = "require-ro-rootfs" },
		"timeout": func(r *v1alpha1.ValidationRun) { r.Spec.TimeoutSeconds = 60 },
		"patch":   func(r *v1alpha1.ValidationRun) { r.Spec.Patch = sample(t, "patch-b.yaml", name).Spec.Patch },
		// The schema does not know this field, so the rule has to compare
		// content that the API server does not understand.
		"image inside the baseline": func(r *v1alpha1.ValidationRun) {
			r.Spec.Baseline.Raw = []byte(strings.Replace(string(r.Spec.Baseline.Raw), "kube-verdict-2/demo:dev", "other:dev", 1))
		},
	}
	for what, change := range changes {
		t.Run(what, func(t *testing.T) {
			run := read(t, name)
			before := run.DeepCopy()
			change(run)
			if reflect.DeepEqual(run.Spec, before.Spec) {
				t.Fatal("the test did not change anything")
			}
			if err := apiClient.Update(t.Context(), run); err == nil || !strings.Contains(err.Error(), "spec cannot be changed") {
				t.Fatalf("error = %v, want the spec to be immutable", err)
			}
		})
	}
	run := read(t, name)
	run.Labels = map[string]string{"team": "a"}
	if err := apiClient.Update(t.Context(), run); err != nil {
		t.Errorf("labels should stay editable: %v", err)
	}
}

func TestStatus(t *testing.T) {
	const name = "status"
	run := sample(t, "patch-a.yaml", name)
	run.Status = v1alpha1.ValidationRunStatus{Phase: v1alpha1.PhaseCompleted, Verdict: "PASS"}
	if err := create(t, run); err != nil {
		t.Fatal(err)
	}
	if got := read(t, name).Status; !reflect.DeepEqual(got, v1alpha1.ValidationRunStatus{}) {
		t.Fatalf("a user could create a run with the verdict %q", got.Verdict)
	}

	run = read(t, name)
	run.Status.Verdict = "SAFE"
	if err := apiClient.Status().Update(t.Context(), run); err == nil {
		t.Error("an unknown verdict was accepted")
	}
	now := metav1.Now().Rfc3339Copy()
	want := v1alpha1.ValidationRunStatus{Phase: v1alpha1.PhaseCompleted, Verdict: "FAIL", Reason: "it crashed", CompletedAt: &now}
	run = read(t, name)
	run.Status = want
	if err := apiClient.Status().Update(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	if got := read(t, name).Status; got.Verdict != want.Verdict || got.Reason != want.Reason || !got.CompletedAt.Equal(want.CompletedAt) {
		t.Errorf("status = %+v, want %+v", got, want)
	}
}
