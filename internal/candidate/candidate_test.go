package candidate

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"

	"github.com/fahrimert/kube-verdict-2/internal/policy"
)

const manifests = "../../demo/manifests"

func readManifest(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(manifests, name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func demoBaseline(t *testing.T) *appsv1.Deployment {
	t.Helper()
	baseline, err := ParseBaseline(readManifest(t, "baseline.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return baseline
}

// podPatch wraps a pod spec fragment, indented by six spaces, in a patch.
func podPatch(podSpec string) []byte {
	return []byte("spec:\n  template:\n    spec:\n" + podSpec)
}

func TestBuildAcceptsDemoPatches(t *testing.T) {
	const (
		container = "spec.template.spec.containers[0]"
		user      = container + ".securityContext.runAsUser"
		nonRoot   = container + ".securityContext.runAsNonRoot"
	)
	tests := []struct {
		baseline, file, target string
		want                   []string
	}{
		{"baseline.yaml", "patch-a.yaml", "", []string{container + ".securityContext.readOnlyRootFilesystem"}},
		{"baseline.yaml", "patch-b.yaml", policy.ReadOnlyRoot, []string{
			container + ".securityContext.readOnlyRootFilesystem",
			container + ".volumeMounts",
			"spec.template.spec.volumes",
		}},
		{"baseline-root.yaml", "patch-b.yaml", policy.NonRoot, []string{
			container + ".securityContext.readOnlyRootFilesystem",
			container + ".volumeMounts",
			"spec.template.spec.volumes",
		}},
		{"baseline-root.yaml", "patch-c.yaml", policy.NonRoot, []string{nonRoot}},
		{"baseline-root.yaml", "patch-d.yaml", policy.NonRoot, []string{nonRoot, user}},
		{"baseline-root.yaml", "patch-e.yaml", policy.NonRoot, []string{nonRoot, user, "spec.template.spec.securityContext.runAsUser"}},
	}
	for _, tt := range tests {
		t.Run(tt.file+" "+tt.target, func(t *testing.T) {
			baseline, err := ParseBaseline(readManifest(t, tt.baseline))
			if err != nil {
				t.Fatal(err)
			}
			before := baseline.DeepCopy()
			got, err := Build(baseline, readManifest(t, tt.file), tt.target)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Changes, tt.want) {
				t.Errorf("changes = %v, want %v", got.Changes, tt.want)
			}
			if !reflect.DeepEqual(baseline, before) {
				t.Error("Build modified the baseline")
			}
			image := got.Deployment.Spec.Template.Spec.Containers[0].Image
			if image != before.Spec.Template.Spec.Containers[0].Image {
				t.Errorf("image changed to %q", image)
			}
		})
	}
}

func TestBuildRejectsOtherChanges(t *testing.T) {
	const (
		container = "spec.template.spec.containers[0]"
		volumes   = "spec.template.spec.volumes"
		mounts    = container + ".volumeMounts"
	)
	tmpVolume := func(source string) []byte {
		return podPatch(`      containers:
        - name: demo
          volumeMounts: [{name: tmp, mountPath: /tmp}]
      volumes:
        - name: tmp
          ` + source + "\n")
	}
	tests := []struct {
		name  string
		patch []byte
		field string
	}{
		{"different image", podPatch("      containers: [{name: demo, image: other}]\n"), container + ".image"},
		{"privileged container", podPatch("      containers: [{name: demo, securityContext: {privileged: true}}]\n"), container + ".securityContext.privileged"},
		{"allowed change hiding a denied one", podPatch("      containers: [{name: demo, securityContext: {readOnlyRootFilesystem: true, runAsUser: 0}}]\n"), container + ".securityContext.runAsUser"},
		{"removed security context", podPatch("      containers: [{name: demo, securityContext: null}]\n"), container + ".securityContext"},
		{"removed readiness probe", podPatch("      containers: [{name: demo, readinessProbe: null}]\n"), container + ".readinessProbe"},
		{"extra container", podPatch("      containers: [{name: extra, image: other}]\n"), "spec.template.spec.containers["},
		{"host network", podPatch("      hostNetwork: true\n"), "spec.template.spec.hostNetwork"},
		{"more replicas", []byte("spec: {replicas: 3}\n"), "spec.replicas"},
		{"different name", []byte("metadata: {name: other}\n"), "metadata.name"},
		{"hostPath at /tmp", tmpVolume("hostPath: {path: /}"), volumes},
		{"emptyDir without a size limit", tmpVolume("emptyDir: {}"), volumes},
		{"emptyDir above the size cap", tmpVolume("emptyDir: {sizeLimit: 1Gi}"), volumes},
		{"emptyDir in memory", tmpVolume("emptyDir: {sizeLimit: 16Mi, medium: Memory}"), volumes},
		{"emptyDir nobody mounts", podPatch("      volumes: [{name: tmp, emptyDir: {sizeLimit: 16Mi}}]\n"), volumes},
		{"emptyDir outside /tmp", podPatch(`      containers:
        - name: demo
          volumeMounts: [{name: data, mountPath: /etc}]
      volumes: [{name: data, emptyDir: {sizeLimit: 16Mi}}]
`), mounts},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Build(demoBaseline(t), tt.patch, policy.ReadOnlyRoot)
			var denied *NotAllowedError
			if !errors.As(err, &denied) {
				t.Fatalf("error = %v, want NotAllowedError", err)
			}
			for _, field := range denied.Fields {
				if strings.HasPrefix(field, tt.field) {
					return
				}
			}
			t.Fatalf("denied fields = %v, want one starting with %q", denied.Fields, tt.field)
		})
	}
}

// TestUserChanges allows a patch to choose the user, but only if that is what the
// run is about, and never to remove a protection.
func TestUserChanges(t *testing.T) {
	const (
		podSecurity = "spec.template.spec.securityContext"
		security    = "spec.template.spec.containers[0].securityContext"
	)
	container := func(fields string) string {
		return "      containers: [{name: demo, securityContext: {" + fields + "}}]\n"
	}
	pod := func(fields string) string { return "      securityContext: {" + fields + "}\n" }
	tests := []struct{ name, target, patch, denied string }{
		{"no target", "", container("runAsNonRoot: true"), security + ".runAsNonRoot"},
		{"other target", policy.ReadOnlyRoot, container("runAsUser: 1000"), security + ".runAsUser"},
		{"other target, whole Pod", policy.ReadOnlyRoot, pod("runAsUser: 1000"), podSecurity + ".runAsUser"},
		{"container", policy.NonRoot, container("runAsNonRoot: true, runAsUser: 1000"), ""},
		{"whole Pod", policy.NonRoot, pod("runAsNonRoot: true, runAsUser: 1000"), ""},
		{"root by number", policy.NonRoot, container("runAsUser: 0"), ""},
		{"root allowed again", policy.NonRoot, container("runAsNonRoot: false"), security + ".runAsNonRoot"},
		{"root allowed again for the Pod", policy.NonRoot, pod("runAsNonRoot: false"), podSecurity + ".runAsNonRoot"},
		{"user removed", policy.NonRoot, container("runAsUser: null"), security + ".runAsUser"},
		{"group", policy.NonRoot, container("runAsNonRoot: true, runAsGroup: 0"), security + ".runAsGroup"},
		{"group for files", policy.NonRoot, pod("fsGroup: 0"), podSecurity + ".fsGroup"},
		{"privileged", policy.NonRoot, container("runAsUser: 0, privileged: true"), security + ".privileged"},
		{"capabilities", policy.NonRoot, container("capabilities: {add: [SYS_ADMIN]}"), security + ".capabilities.add"},
		{"seccomp off", policy.NonRoot, pod("seccompProfile: {type: Unconfined}"), podSecurity + ".seccompProfile.type"},
		{"host users", policy.NonRoot, "      hostUsers: true\n", "spec.template.spec.hostUsers"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			baseline := demoBaseline(t)
			user := int64(2000)
			baseline.Spec.Template.Spec.SecurityContext.RunAsNonRoot = nil
			if tt.name == "user removed" {
				baseline.Spec.Template.Spec.Containers[0].SecurityContext.RunAsUser = &user
			}
			_, err := Build(baseline, podPatch(tt.patch), tt.target)
			var denied *NotAllowedError
			switch {
			case tt.denied == "" && err != nil:
				t.Fatal(err)
			case tt.denied != "" && (!errors.As(err, &denied) || !slices.Equal(denied.Fields, []string{tt.denied})):
				t.Fatalf("error = %v, want only %s to be denied", err, tt.denied)
			}
		})
	}
	t.Run("workload without security contexts", func(t *testing.T) {
		baseline := demoBaseline(t)
		baseline.Spec.Template.Spec.SecurityContext = nil
		baseline.Spec.Template.Spec.Containers[0].SecurityContext = nil
		if _, err := Build(baseline, readManifest(t, "patch-e.yaml"), policy.NonRoot); err != nil {
			t.Fatal(err)
		}
	})
}

func TestBuildRejectsWeakening(t *testing.T) {
	hardened, err := Build(demoBaseline(t), readManifest(t, "patch-a.yaml"), "")
	if err != nil {
		t.Fatal(err)
	}
	patch := podPatch("      containers: [{name: demo, securityContext: {readOnlyRootFilesystem: false}}]\n")
	var denied *NotAllowedError
	if _, err := Build(hardened.Deployment, patch, ""); !errors.As(err, &denied) {
		t.Fatalf("error = %v, want NotAllowedError", err)
	}
}

func TestBuildAcceptsContainerWithoutSecurityContext(t *testing.T) {
	baseline := demoBaseline(t)
	baseline.Spec.Template.Spec.Containers[0].SecurityContext = nil
	if _, err := Build(baseline, readManifest(t, "patch-b.yaml"), ""); err != nil {
		t.Fatal(err)
	}
}

func TestBuildRejectsInvalidPatches(t *testing.T) {
	tests := []struct {
		name, patch, want string
	}{
		{"empty", "", "exactly one YAML document"},
		{"two documents", "spec: {replicas: 1}\n---\nspec: {replicas: 3}\n", "exactly one YAML document"},
		{"misspelled field", string(podPatch("      containers: [{name: demo, securityContext: {readOnlyRootFileSystem: true}}]\n")), "unknown field"},
		{"delete directive", string(podPatch("      containers: [{name: demo, $patch: delete}]\n")), "unknown field"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Build(demoBaseline(t), []byte(tt.patch), "")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
	t.Run("no change", func(t *testing.T) {
		if _, err := Build(demoBaseline(t), []byte("spec: {replicas: 1}\n"), ""); !errors.Is(err, ErrNoChange) {
			t.Fatalf("error = %v, want ErrNoChange", err)
		}
	})
}

func TestParseBaselineRejectsInvalidInput(t *testing.T) {
	tests := []struct {
		name, manifest, want string
	}{
		{"other kind", "apiVersion: apps/v1\nkind: StatefulSet\n", "want apps/v1 Deployment"},
		{"wrong letter case", "apiVersion: apps/v1\nkind: Deployment\nSpec: {}\n", "unknown field"},
		{"duplicate key", "apiVersion: apps/v1\nkind: Deployment\nkind: Deployment\n", "already set"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseBaseline([]byte(tt.manifest))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}
