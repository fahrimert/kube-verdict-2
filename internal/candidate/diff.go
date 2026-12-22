package candidate

import (
	"fmt"
	"reflect"
	"sort"

	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// diff returns the sorted paths of all fields that differ.
func diff(a, b *appsv1.Deployment) ([]string, error) {
	left, err := runtime.DefaultUnstructuredConverter.ToUnstructured(a)
	if err != nil {
		return nil, fmt.Errorf("convert deployment: %w", err)
	}
	right, err := runtime.DefaultUnstructuredConverter.ToUnstructured(b)
	if err != nil {
		return nil, fmt.Errorf("convert deployment: %w", err)
	}
	var paths []string
	diffValues("", left, right, &paths)
	sort.Strings(paths)
	return paths, nil
}

func diffValues(path string, a, b any, paths *[]string) {
	switch left := a.(type) {
	case map[string]any:
		if right, ok := b.(map[string]any); ok {
			diffMaps(path, left, right, paths)
			return
		}
	case []any:
		if right, ok := b.([]any); ok {
			diffLists(path, left, right, paths)
			return
		}
	}
	if !reflect.DeepEqual(a, b) {
		*paths = append(*paths, path)
	}
}

func diffMaps(path string, a, b map[string]any, paths *[]string) {
	keys := map[string]bool{}
	for key := range a {
		keys[key] = true
	}
	for key := range b {
		keys[key] = true
	}
	for key := range keys {
		child := key
		if path != "" {
			child = path + "." + key
		}
		left, inA := a[key]
		right, inB := b[key]
		if inA != inB {
			*paths = append(*paths, child)
			continue
		}
		diffValues(child, left, right, paths)
	}
}

func diffLists(path string, a, b []any, paths *[]string) {
	for i := range max(len(a), len(b)) {
		child := fmt.Sprintf("%s[%d]", path, i)
		if i >= len(a) || i >= len(b) {
			*paths = append(*paths, child)
			continue
		}
		diffValues(child, a[i], b[i], paths)
	}
}
