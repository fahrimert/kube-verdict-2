package candidate

import (
	"fmt"
	"path"
	"regexp"
	"strings"

	corev1 "k8s.io/api/core/v1"
)

// WritableAreas describes for people and models where a patch may mount an
// empty directory. writablePath enforces it.
const WritableAreas = "/tmp, /var/tmp, or a directory below /tmp, /var/tmp, /var/cache, /var/lib, /var/log or /run, but not /run/secrets"

const maxPathLength = 200

var plainPath = regexp.MustCompile(`^(/[A-Za-z0-9._-]+)+$`)

// WritablePath refuses a directory that a patch must not cover with an empty
// one. It is a list of places that applications write to, not of places that
// are dangerous, so an unknown path is refused.
func WritablePath(dir string) error {
	if len(dir) > maxPathLength || !plainPath.MatchString(dir) || path.Clean(dir) != dir {
		return fmt.Errorf("%.200q is not a plain absolute path", dir)
	}
	if within(dir, "/run/secrets") {
		return fmt.Errorf("%s holds credentials", dir)
	}
	if dir == "/tmp" || dir == "/var/tmp" {
		return nil
	}
	for _, area := range []string{"/tmp", "/var/tmp", "/var/cache", "/var/lib", "/var/log", "/run"} {
		if dir != area && within(dir, area) {
			return nil
		}
	}
	return fmt.Errorf("%s is outside the allowed places: %s", dir, WritableAreas)
}

// hidesMount reports whether a new mount would cover, or sit inside, something
// that the baseline mounts.
func hidesMount(dir string, existing []corev1.VolumeMount) bool {
	for _, mount := range existing {
		other := path.Clean(mount.MountPath)
		// Images usually link /var/run to /run.
		if within(other, "/var/run") {
			other = strings.TrimPrefix(other, "/var")
		}
		if within(dir, other) || within(other, dir) {
			return true
		}
	}
	return false
}

// within reports whether dir is parent or somewhere below it.
func within(dir, parent string) bool {
	return dir == parent || strings.HasPrefix(dir, strings.TrimSuffix(parent, "/")+"/")
}
