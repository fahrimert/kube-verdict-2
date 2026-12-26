package candidate

import (
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/fahrimert/kube-verdict-2/internal/policy"
)

// maxNewVolumes caps how many writable volumes a patch may add.
const maxNewVolumes = 4

// maxVolumeSize caps each of them.
var maxVolumeSize = resource.MustParse("64Mi")

// withoutAllowedChanges returns a copy of patched with every allowed change
// undone. Whatever still differs from the baseline is not allowed, so a field
// this code does not know about is denied by default.
//
// Allowed changes:
//   - turning readOnlyRootFilesystem on for an existing container
//   - mounting a new, size-limited, disk-backed emptyDir where WritablePath allows
//     it and the baseline mounts nothing
//   - only if the target is that nothing runs as root: turning runAsNonRoot on
//     and setting runAsUser, for the Pod or an existing container. The user may
//     even be root, because the policies are there to find that out.
func withoutAllowedChanges(baseline, patched *appsv1.Deployment, target string) *appsv1.Deployment {
	users := target == policy.NonRoot
	rest := patched.DeepCopy()
	basePod, restPod := &baseline.Spec.Template.Spec, &rest.Spec.Template.Spec

	existing := map[string]bool{}
	for _, volume := range basePod.Volumes {
		existing[volume.Name] = true
	}
	eligible := map[string]bool{}
	for _, volume := range restPod.Volumes {
		if !existing[volume.Name] && isSmallEmptyDir(volume) {
			eligible[volume.Name] = true
		}
	}

	if len(eligible) > maxNewVolumes {
		eligible = nil
	}

	mounted := map[string]bool{}
	undoContainerChanges(basePod.Containers, restPod.Containers, eligible, mounted, users)
	undoContainerChanges(basePod.InitContainers, restPod.InitContainers, eligible, mounted, users)
	if users {
		undoPodUser(basePod.SecurityContext, restPod)
	}

	var volumes []corev1.Volume
	for _, volume := range restPod.Volumes {
		if !mounted[volume.Name] {
			volumes = append(volumes, volume)
		}
	}
	restPod.Volumes = volumes
	return rest
}

func undoContainerChanges(base, rest []corev1.Container, eligible, mounted map[string]bool, users bool) {
	baseByName := map[string]corev1.Container{}
	for _, container := range base {
		baseByName[container.Name] = container
	}
	for i := range rest {
		container := &rest[i]
		original, ok := baseByName[container.Name]
		if !ok {
			continue
		}
		undoSecurityContext(original.SecurityContext, container, users)

		var mounts []corev1.VolumeMount
		for _, mount := range container.VolumeMounts {
			plain := corev1.VolumeMount{Name: mount.Name, MountPath: mount.MountPath}
			if eligible[mount.Name] && equality.Semantic.DeepEqual(mount, plain) &&
				WritablePath(mount.MountPath) == nil && !hidesMount(mount.MountPath, original.VolumeMounts) {
				mounted[mount.Name] = true
				continue
			}
			mounts = append(mounts, mount)
		}
		container.VolumeMounts = mounts
	}
}

func undoSecurityContext(original *corev1.SecurityContext, container *corev1.Container, users bool) {
	current, before := container.SecurityContext, corev1.SecurityContext{}
	if current == nil || equality.Semantic.DeepEqual(*current, corev1.SecurityContext{}) {
		return
	}
	if original != nil {
		before = *original
	}
	if isTrue(current.ReadOnlyRootFilesystem) {
		current.ReadOnlyRootFilesystem = before.ReadOnlyRootFilesystem
	}
	if users {
		undoUser(&current.RunAsNonRoot, before.RunAsNonRoot, &current.RunAsUser, before.RunAsUser)
	}
	if original == nil && equality.Semantic.DeepEqual(*current, corev1.SecurityContext{}) {
		container.SecurityContext = nil
	}
}

func undoPodUser(original *corev1.PodSecurityContext, pod *corev1.PodSpec) {
	current, before := pod.SecurityContext, corev1.PodSecurityContext{}
	if current == nil || equality.Semantic.DeepEqual(*current, corev1.PodSecurityContext{}) {
		return
	}
	if original != nil {
		before = *original
	}
	undoUser(&current.RunAsNonRoot, before.RunAsNonRoot, &current.RunAsUser, before.RunAsUser)
	if original == nil && equality.Semantic.DeepEqual(*current, corev1.PodSecurityContext{}) {
		pod.SecurityContext = nil
	}
}

// undoUser keeps a removed setting as a difference. Only setting one is allowed.
func undoUser(nonRoot **bool, nonRootBefore *bool, user **int64, userBefore *int64) {
	if isTrue(*nonRoot) {
		*nonRoot = nonRootBefore
	}
	if *user != nil {
		*user = userBefore
	}
}

func isTrue(value *bool) bool { return value != nil && *value }

func isSmallEmptyDir(volume corev1.Volume) bool {
	if volume.EmptyDir == nil || volume.EmptyDir.SizeLimit == nil {
		return false
	}
	limit := volume.EmptyDir.SizeLimit
	want := corev1.Volume{
		Name:         volume.Name,
		VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{SizeLimit: limit}},
	}
	return equality.Semantic.DeepEqual(volume, want) && limit.Sign() > 0 && limit.Cmp(maxVolumeSize) <= 0
}
