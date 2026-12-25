//go:build kyverno

package policy_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/fahrimert/kube-verdict-2/internal/candidate"
	"github.com/fahrimert/kube-verdict-2/internal/policy"
)

const demo = "../../demo/manifests/"

// demoPod is the Pod that a Deployment with the given patch leads to.
func demoPod(t *testing.T, patch string) *corev1.Pod {
	t.Helper()
	return patchedPod(t, "baseline.yaml", patch, policy.ReadOnlyRoot)
}

func patchedPod(t *testing.T, baseline, patch, target string) *corev1.Pod {
	t.Helper()
	data, err := os.ReadFile(demo + baseline)
	if err != nil {
		t.Fatal(err)
	}
	deployment, err := candidate.ParseBaseline(data)
	if err != nil {
		t.Fatal(err)
	}
	if patch != "" {
		if data, err = os.ReadFile(demo + patch); err != nil {
			t.Fatal(err)
		}
		built, err := candidate.Build(deployment, data, target)
		if err != nil {
			t.Fatal(err)
		}
		deployment = built.Deployment
	}
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "demo-1", Namespace: "test", UID: "uid-1"},
		Spec:       deployment.Spec.Template.Spec,
	}
}

// TestRealKyverno asks the pinned CLI. It shows that the policies, the CLI and
// our reading of its report belong together.
func TestRealKyverno(t *testing.T) {
	binary, err := filepath.Abs("../../bin/kyverno")
	if err != nil {
		t.Fatal(err)
	}
	k, err := policy.NewKyverno(t.Context(), binary)
	if err != nil {
		t.Fatalf("%v (run \"make tools\" first)", err)
	}
	t.Cleanup(func() {
		if err := k.Close(); err != nil {
			t.Error(err)
		}
	})
	changed := func(patch string, change func(*corev1.PodSpec)) *corev1.Pod {
		pod := demoPod(t, patch)
		change(&pod.Spec)
		return pod
	}
	yes := true
	rootPod := func(patch string) *corev1.Pod { return patchedPod(t, "baseline-root.yaml", patch, policy.NonRoot) }
	tests := []struct {
		name string
		pod  *corev1.Pod
		want []string
	}{
		{"baseline", demoPod(t, ""), []string{"require-ro-rootfs"}},
		// Kyverno answers nothing at all to a line of more than 64 KiB.
		{"large Pod", changed("", func(s *corev1.PodSpec) {
			for i := range 100 {
				s.Containers[0].Env = append(s.Containers[0].Env, corev1.EnvVar{Name: fmt.Sprint("V", i), Value: strings.Repeat("x", 1000)})
			}
		}), []string{"require-ro-rootfs"}},
		{"patch A", demoPod(t, "patch-a.yaml"), nil},
		{"patch B", demoPod(t, "patch-b.yaml"), nil},
		{"root baseline", rootPod(""), []string{"require-ro-rootfs", "require-run-as-nonroot"}},
		{"patch C", rootPod("patch-c.yaml"), []string{"require-ro-rootfs"}},
		{"patch D", rootPod("patch-d.yaml"), []string{"require-ro-rootfs"}},
		{"patch E", rootPod("patch-e.yaml"), []string{"require-ro-rootfs", "require-run-as-non-root-user"}},
		{"privileged", changed("patch-b.yaml", func(s *corev1.PodSpec) { s.Containers[0].SecurityContext.Privileged = &yes }),
			[]string{"disallow-privileged-containers"}},
		{"host path", changed("patch-b.yaml", func(s *corev1.PodSpec) {
			s.Volumes[0].VolumeSource = corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: "/"}}
		}), []string{"disallow-host-path", "restrict-volume-types"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			findings, err := k.Evaluate(t.Context(), tt.pod)
			if err != nil {
				t.Fatal(err)
			}
			var violated []string
			for _, finding := range findings {
				if finding.Violated {
					violated = append(violated, finding.Policy)
				}
			}
			if !slices.Equal(violated, tt.want) {
				t.Errorf("violated = %v, want %v", violated, tt.want)
			}
		})
	}
}
