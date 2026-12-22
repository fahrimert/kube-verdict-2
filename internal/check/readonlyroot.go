// Package check holds the security checks KubeVerdict runs on live Pods.
package check

import corev1 "k8s.io/api/core/v1"

// WritableRootContainers returns the names of all containers, init containers
// included, that do not set readOnlyRootFilesystem to true. An empty result
// means the finding is fixed.
//
// Pass the spec of a Pod read back from the cluster, not of a local file.
func WritableRootContainers(spec corev1.PodSpec) []string {
	var writable []string
	for _, containers := range [][]corev1.Container{spec.InitContainers, spec.Containers} {
		for _, container := range containers {
			security := container.SecurityContext
			if security == nil || security.ReadOnlyRootFilesystem == nil || !*security.ReadOnlyRootFilesystem {
				writable = append(writable, container.Name)
			}
		}
	}
	return writable
}
