package suggest

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	strictjson "sigs.k8s.io/json"
	"sigs.k8s.io/yaml"
)

const (
	maxAnswerBytes = 16 << 10
	maxReasonRunes = 500
	volumeSize     = "16Mi"
	volumePrefix   = "kube-verdict-2-writable-"
)

// Proposal is a model's idea for a patch, limited to what it may decide.
type Proposal struct {
	// CanFix is false if the model sees no solution.
	CanFix     bool             `json:"can_fix"`
	Containers []ContainerFixes `json:"containers"`
	// Reason is the model's own unverified claim. It is only shown to people.
	Reason string `json:"reason,omitempty"`
}

// ContainerFixes are the changes for one container. There is no way to express
// that a protection is turned off.
type ContainerFixes struct {
	Name                   string   `json:"name"`
	ReadOnlyRootFilesystem bool     `json:"read_only_root_filesystem"`
	WritableDirs           []string `json:"writable_dirs"`
	RunAsNonRoot           bool     `json:"run_as_non_root"`
	RunAsUser              *int64   `json:"run_as_user"`
}

// schema describes a Proposal for the containers of one workload.
func schema(names []string) map[string]any {
	object := func(properties map[string]any, required ...string) map[string]any {
		return map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
	}
	kind := func(name string) map[string]any { return map[string]any{"type": name} }
	container := object(map[string]any{
		"name":                      map[string]any{"type": "string", "enum": names},
		"read_only_root_filesystem": kind("boolean"),
		"writable_dirs":             map[string]any{"type": "array", "items": kind("string")},
		"run_as_non_root":           kind("boolean"),
		"run_as_user":               map[string]any{"type": []string{"integer", "null"}},
	}, "name", "read_only_root_filesystem", "writable_dirs", "run_as_non_root", "run_as_user")
	return object(map[string]any{
		"can_fix":    kind("boolean"),
		"containers": map[string]any{"type": "array", "items": container},
		"reason":     kind("string"),
	}, "can_fix", "containers", "reason")
}

// Parse reads a model's answer. It does not rely on the provider to enforce the
// schema.
func Parse(text string) (Proposal, error) {
	if len(text) > maxAnswerBytes {
		return Proposal{}, fmt.Errorf("answer is longer than %d bytes", maxAnswerBytes)
	}
	// Pointers tell a missing field from a false one.
	var answer struct {
		CanFix     *bool `json:"can_fix"`
		Containers *[]struct {
			Name                   *string   `json:"name"`
			ReadOnlyRootFilesystem *bool     `json:"read_only_root_filesystem"`
			WritableDirs           *[]string `json:"writable_dirs"`
			RunAsNonRoot           *bool     `json:"run_as_non_root"`
			RunAsUser              *int64    `json:"run_as_user"`
		} `json:"containers"`
		Reason *string `json:"reason"`
	}
	strictErrs, err := strictjson.UnmarshalStrict([]byte(text), &answer)
	if err := errors.Join(append(strictErrs, err)...); err != nil {
		return Proposal{}, fmt.Errorf("answer does not match the schema: %w", err)
	}
	if answer.CanFix == nil || answer.Containers == nil || answer.Reason == nil {
		return Proposal{}, errors.New("answer does not match the schema: a field is missing")
	}
	proposal := Proposal{CanFix: *answer.CanFix, Reason: plainText(*answer.Reason)}
	for _, c := range *answer.Containers {
		if c.Name == nil || c.ReadOnlyRootFilesystem == nil || c.WritableDirs == nil || c.RunAsNonRoot == nil {
			return Proposal{}, errors.New("answer does not match the schema: a container field is missing")
		}
		dirs := slices.Clone(*c.WritableDirs)
		slices.Sort(dirs)
		proposal.Containers = append(proposal.Containers, ContainerFixes{
			Name: *c.Name, ReadOnlyRootFilesystem: *c.ReadOnlyRootFilesystem,
			WritableDirs: slices.Compact(dirs), RunAsNonRoot: *c.RunAsNonRoot, RunAsUser: c.RunAsUser,
		})
	}
	// The order means nothing. Sorting makes equal proposals look equal.
	slices.SortStableFunc(proposal.Containers, func(a, b ContainerFixes) int { return strings.Compare(a.Name, b.Name) })
	return proposal, nil
}

// plainText makes a model's words safe to print in one line.
func plainText(text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, text)
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) > maxReasonRunes {
		return string(runes[:maxReasonRunes]) + "..."
	}
	return string(runes)
}

// Patch writes the proposal as a strategic merge patch for the baseline. The
// result is not trusted: candidate.Build still has to accept it.
func (p Proposal) Patch(baseline *appsv1.Deployment) ([]byte, error) {
	if !p.CanFix {
		return nil, errors.New("the proposal contains no fix")
	}
	pod := baseline.Spec.Template.Spec
	lists := map[string][]any{}
	var volumes []any
	seen := map[string]bool{}
	for _, fixes := range p.Containers {
		if seen[fixes.Name] {
			return nil, fmt.Errorf("container %q appears twice", fixes.Name)
		}
		seen[fixes.Name] = true
		named := func(c corev1.Container) bool { return c.Name == fixes.Name }
		list := "containers"
		if slices.ContainsFunc(pod.InitContainers, named) {
			list = "initContainers"
		} else if !slices.ContainsFunc(pod.Containers, named) {
			return nil, fmt.Errorf("the workload has no container %q", fixes.Name)
		}

		container := map[string]any{"name": fixes.Name}
		security := map[string]any{}
		if fixes.ReadOnlyRootFilesystem {
			security["readOnlyRootFilesystem"] = true
		}
		if fixes.RunAsNonRoot {
			security["runAsNonRoot"] = true
		}
		if fixes.RunAsUser != nil {
			security["runAsUser"] = *fixes.RunAsUser
		}
		if len(security) > 0 {
			container["securityContext"] = security
		}
		var mounts []any
		for _, dir := range fixes.WritableDirs {
			volume := fmt.Sprintf("%s%d", volumePrefix, len(volumes)+1)
			volumes = append(volumes, map[string]any{"name": volume, "emptyDir": map[string]any{"sizeLimit": volumeSize}})
			mounts = append(mounts, map[string]any{"name": volume, "mountPath": dir})
		}
		if len(mounts) > 0 {
			container["volumeMounts"] = mounts
		}
		lists[list] = append(lists[list], container)
	}

	spec := map[string]any{}
	for list, containers := range lists {
		spec[list] = containers
	}
	if len(volumes) > 0 {
		spec["volumes"] = volumes
	}
	return yaml.Marshal(map[string]any{"spec": map[string]any{"template": map[string]any{"spec": spec}}})
}
