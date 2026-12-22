package check

import (
	"fmt"
	"reflect"
	"sort"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// MissingFields returns the paths of all fields of the intended Pod spec that
// the live one lacks or sets differently. Extra fields in the live spec are
// fine, because Kubernetes fills in defaults.
func MissingFields(intended, live corev1.PodSpec) ([]string, error) {
	want, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&intended)
	if err != nil {
		return nil, fmt.Errorf("convert intended pod spec: %w", err)
	}
	got, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&live)
	if err != nil {
		return nil, fmt.Errorf("convert live pod spec: %w", err)
	}
	var missing []string
	compare("spec", want, got, &missing)
	sort.Strings(missing)
	return missing, nil
}

func compare(path string, want, got any, missing *[]string) {
	switch wanted := want.(type) {
	case map[string]any:
		actual, ok := got.(map[string]any)
		if !ok {
			*missing = append(*missing, path)
			return
		}
		for key, value := range wanted {
			compare(path+"."+key, value, actual[key], missing)
		}
	case []any:
		actual, ok := got.([]any)
		if !ok || len(actual) < len(wanted) {
			*missing = append(*missing, path)
			return
		}
		for i, value := range wanted {
			compare(fmt.Sprintf("%s[%d]", path, i), value, actual[i], missing)
		}
	default:
		if !reflect.DeepEqual(want, got) {
			*missing = append(*missing, path)
		}
	}
}
