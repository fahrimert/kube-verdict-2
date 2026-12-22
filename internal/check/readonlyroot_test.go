package check

import (
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"
)

func TestWritableRootContainers(t *testing.T) {
	container := func(name string, readOnly *bool) corev1.Container {
		return corev1.Container{Name: name, SecurityContext: &corev1.SecurityContext{ReadOnlyRootFilesystem: readOnly}}
	}
	yes, no := true, false
	tests := []struct {
		name string
		spec corev1.PodSpec
		want []string
	}{
		{"enabled", corev1.PodSpec{Containers: []corev1.Container{container("app", &yes)}}, nil},
		{"disabled", corev1.PodSpec{Containers: []corev1.Container{container("app", &no)}}, []string{"app"}},
		{"not set", corev1.PodSpec{Containers: []corev1.Container{container("app", nil)}}, []string{"app"}},
		{"no security context", corev1.PodSpec{Containers: []corev1.Container{{Name: "app"}}}, []string{"app"}},
		{"one of two containers", corev1.PodSpec{Containers: []corev1.Container{container("app", &yes), container("sidecar", &no)}}, []string{"sidecar"}},
		{"init container", corev1.PodSpec{
			InitContainers: []corev1.Container{container("setup", &no)},
			Containers:     []corev1.Container{container("app", &yes)},
		}, []string{"setup"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := WritableRootContainers(tt.spec); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}
