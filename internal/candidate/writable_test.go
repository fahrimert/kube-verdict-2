package candidate

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
)

func TestWritablePath(t *testing.T) {
	for _, dir := range []string{"/tmp", "/tmp/a", "/var/tmp", "/var/cache/demo", "/var/lib/app/data", "/var/log/nginx", "/run/app", "/run/secrets-cache"} {
		if err := WritablePath(dir); err != nil {
			t.Errorf("%s: %v", dir, err)
		}
	}
	for _, dir := range []string{
		"", "/", "tmp", "/etc", "/usr/bin", "/app", "/proc/1", "/tmpfoo", "/var", "/var/cache", "/var/lib", "/var/log", "/run",
		"/run/secrets", "/run/secrets/kubernetes.io", "/var/run/secrets/kubernetes.io", "/tmp/", "/tmp//a", "/tmp/../etc", "/tmp/./a",
		"/var/cache/..", "/tmp/a:b", "/tmp/a b", "/tmp/a\nb", "/tmp/" + strings.Repeat("a", 300),
	} {
		if WritablePath(dir) == nil {
			t.Errorf("%q was allowed", dir)
		}
	}
}

func mountPatch(dirs ...string) []byte {
	mounts, volumes := "", ""
	for i, dir := range dirs {
		mounts += fmt.Sprintf("            - {name: new-%d, mountPath: %s}\n", i, dir)
		volumes += fmt.Sprintf("        - {name: new-%d, emptyDir: {sizeLimit: 16Mi}}\n", i)
	}
	return podPatch("      containers:\n        - name: demo\n          volumeMounts:\n" + mounts + "      volumes:\n" + volumes)
}

func TestBuildLimitsNewMounts(t *testing.T) {
	tests := []struct {
		name, existing string
		dirs           []string
		allowed        bool
	}{
		{"several places", "", []string{"/tmp", "/var/cache/demo", "/var/lib/demo", "/run/demo"}, true},
		{"too many", "", []string{"/tmp", "/var/tmp", "/var/cache/a", "/var/cache/b", "/var/cache/c"}, false},
		{"one bad place among good ones", "", []string{"/tmp", "/etc"}, false},
		{"next to an existing mount", "/var/lib/data", []string{"/var/lib/database"}, true},
		{"on an existing mount", "/var/lib/data", []string{"/var/lib/data"}, false},
		{"over an existing mount", "/var/lib/app/data", []string{"/var/lib/app"}, false},
		{"inside an existing mount", "/var/lib/app/", []string{"/var/lib/app/data"}, false},
		{"over a mount by its other name", "/var/run/app/socket", []string{"/run/app"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			baseline := demoBaseline(t)
			if tt.existing != "" {
				pod := &baseline.Spec.Template.Spec
				pod.Volumes = []corev1.Volume{{Name: "data"}}
				pod.Containers[0].VolumeMounts = []corev1.VolumeMount{{Name: "data", MountPath: tt.existing}}
			}
			_, err := Build(baseline, mountPatch(tt.dirs...), "")
			var denied *NotAllowedError
			if tt.allowed && err != nil || !tt.allowed && !errors.As(err, &denied) {
				t.Fatalf("error = %v, want allowed = %v", err, tt.allowed)
			}
		})
	}
}
