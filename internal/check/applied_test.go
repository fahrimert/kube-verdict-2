package check

import (
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"
)

func TestMissingFields(t *testing.T) {
	yes, no := true, false
	intended := func() corev1.PodSpec {
		return corev1.PodSpec{Containers: []corev1.Container{{
			Name:            "app",
			Image:           "app:1",
			SecurityContext: &corev1.SecurityContext{ReadOnlyRootFilesystem: &yes},
			VolumeMounts:    []corev1.VolumeMount{{Name: "tmp", MountPath: "/tmp"}},
		}}}
	}
	tests := []struct {
		name   string
		change func(*corev1.PodSpec)
		want   []string
	}{
		{"identical", func(*corev1.PodSpec) {}, nil},
		{"defaults added by the cluster", func(s *corev1.PodSpec) {
			s.RestartPolicy = corev1.RestartPolicyAlways
			s.Containers[0].TerminationMessagePath = "/dev/termination-log"
			s.Containers[0].VolumeMounts = append(s.Containers[0].VolumeMounts, corev1.VolumeMount{Name: "extra", MountPath: "/extra"})
		}, nil},
		{"setting turned off", func(s *corev1.PodSpec) { s.Containers[0].SecurityContext.ReadOnlyRootFilesystem = &no }, []string{"spec.containers[0].securityContext.readOnlyRootFilesystem"}},
		{"setting removed", func(s *corev1.PodSpec) { s.Containers[0].SecurityContext = nil }, []string{"spec.containers[0].securityContext"}},
		{"mount removed", func(s *corev1.PodSpec) { s.Containers[0].VolumeMounts = nil }, []string{"spec.containers[0].volumeMounts"}},
		{"other image", func(s *corev1.PodSpec) { s.Containers[0].Image = "app:2" }, []string{"spec.containers[0].image"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			live := intended()
			tt.change(&live)
			got, err := MissingFields(intended(), live)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}
