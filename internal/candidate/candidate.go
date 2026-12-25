// Package candidate turns a baseline Deployment and a patch into a candidate
// Deployment, and rejects patches that change anything outside a small
// allowlist.
package candidate

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/strategicpatch"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	strictjson "sigs.k8s.io/json"
	"sigs.k8s.io/yaml"
)

// ErrNoChange reports a patch that leaves the baseline as it was.
var ErrNoChange = errors.New("patch does not change the baseline")

// NotAllowedError lists the changed fields that are outside the allowlist.
type NotAllowedError struct {
	Fields []string
}

func (e *NotAllowedError) Error() string {
	return "patch changes fields that are not allowed: " + strings.Join(e.Fields, ", ")
}

// Candidate is a patched Deployment that passed the allowlist.
type Candidate struct {
	Deployment *appsv1.Deployment
	// Changes lists every field that differs from the baseline.
	Changes []string
}

// ParseBaseline reads exactly one apps/v1 Deployment from YAML.
func ParseBaseline(data []byte) (*appsv1.Deployment, error) {
	deployment := &appsv1.Deployment{}
	if err := decode(data, deployment); err != nil {
		return nil, fmt.Errorf("baseline: %w", err)
	}
	if deployment.APIVersion != "apps/v1" || deployment.Kind != "Deployment" {
		return nil, fmt.Errorf("baseline: want apps/v1 Deployment, got %q %q", deployment.APIVersion, deployment.Kind)
	}
	// Only one Pod is observed per case, so more replicas would go unchecked.
	if replicas := deployment.Spec.Replicas; replicas != nil && *replicas != 1 {
		return nil, fmt.Errorf("baseline: want 1 replica, got %d", *replicas)
	}
	return deployment, nil
}

// ParseService reads exactly one v1 Service with at least one port from YAML.
func ParseService(data []byte) (*corev1.Service, error) {
	service := &corev1.Service{}
	if err := decode(data, service); err != nil {
		return nil, fmt.Errorf("service: %w", err)
	}
	if service.APIVersion != "v1" || service.Kind != "Service" {
		return nil, fmt.Errorf("service: want v1 Service, got %q %q", service.APIVersion, service.Kind)
	}
	if len(service.Spec.Ports) == 0 {
		return nil, errors.New("service: want at least one port")
	}
	return service, nil
}

// Build applies a strategic merge patch, written as YAML, to the baseline.
// The baseline is not modified. The target policy, which may be empty, decides
// which changes are allowed.
func Build(baseline *appsv1.Deployment, patch []byte, target string) (*Candidate, error) {
	// Strict decoding catches misspelled fields, which would otherwise be
	// dropped silently, and patch directives such as "$patch: delete".
	if err := decode(patch, &appsv1.Deployment{}); err != nil {
		return nil, fmt.Errorf("patch: %w", err)
	}
	patchJSON, err := yaml.YAMLToJSON(patch)
	if err != nil {
		return nil, fmt.Errorf("patch: %w", err)
	}
	baselineJSON, err := json.Marshal(baseline)
	if err != nil {
		return nil, fmt.Errorf("encode baseline: %w", err)
	}
	patchedJSON, err := strategicpatch.StrategicMergePatch(baselineJSON, patchJSON, appsv1.Deployment{})
	if err != nil {
		return nil, fmt.Errorf("apply patch: %w", err)
	}
	patched := &appsv1.Deployment{}
	if err := unmarshalStrict(patchedJSON, patched); err != nil {
		return nil, fmt.Errorf("decode patched deployment: %w", err)
	}

	changes, err := diff(baseline, patched)
	if err != nil {
		return nil, err
	}
	if len(changes) == 0 {
		return nil, ErrNoChange
	}
	denied, err := diff(baseline, withoutAllowedChanges(baseline, patched, target))
	if err != nil {
		return nil, err
	}
	if len(denied) > 0 {
		return nil, &NotAllowedError{Fields: denied}
	}
	return &Candidate{Deployment: patched, Changes: changes}, nil
}

// decode strictly reads one YAML document. A second document is an error
// because the YAML decoder would ignore it without saying so.
func decode(data []byte, into any) error {
	reader := utilyaml.NewYAMLReader(bufio.NewReader(bytes.NewReader(data)))
	documents := 0
	for {
		document, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read YAML: %w", err)
		}
		if len(bytes.TrimSpace(document)) > 0 {
			documents++
		}
	}
	if documents != 1 {
		return fmt.Errorf("want exactly one YAML document, got %d", documents)
	}
	asJSON, err := yaml.YAMLToJSONStrict(data)
	if err != nil {
		return fmt.Errorf("read YAML: %w", err)
	}
	if err := unmarshalStrict(asJSON, into); err != nil {
		return fmt.Errorf("decode YAML: %w", err)
	}
	return nil
}

// unmarshalStrict matches field names case-sensitively, as the Kubernetes API
// does. encoding/json would accept readOnlyRootFileSystem as a valid name.
func unmarshalStrict(data []byte, into any) error {
	strictErrs, err := strictjson.UnmarshalStrict(data, into)
	return errors.Join(append(strictErrs, err)...)
}
