package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// ValidationRunSpec says what to try. Manifests are stored as written, so the
// operator can reject misspelled fields instead of losing them silently.
type ValidationRunSpec struct {
	// Baseline is the apps/v1 Deployment to use as the healthy starting point.
	// +required
	// +kubebuilder:pruning:PreserveUnknownFields
	// +kubebuilder:validation:EmbeddedResource
	// +kubebuilder:validation:XValidation:rule="self.apiVersion == 'apps/v1' && self.kind == 'Deployment'",message="baseline must be an apps/v1 Deployment"
	Baseline runtime.RawExtension `json:"baseline"`

	// Service is the v1 Service that exposes the Deployment to the smoke test.
	// +required
	// +kubebuilder:pruning:PreserveUnknownFields
	// +kubebuilder:validation:EmbeddedResource
	// +kubebuilder:validation:XValidation:rule="self.apiVersion == 'v1' && self.kind == 'Service'",message="service must be a v1 Service"
	Service runtime.RawExtension `json:"service"`

	// Patch is the strategic merge patch to verify against the baseline.
	// +required
	// +kubebuilder:pruning:PreserveUnknownFields
	Patch runtime.RawExtension `json:"patch"`

	// TimeoutSeconds limits the baseline and the patched workload, each on its
	// own.
	// +optional
	// +kubebuilder:default=90
	// +kubebuilder:validation:Minimum=10
	// +kubebuilder:validation:Maximum=600
	TimeoutSeconds int32 `json:"timeoutSeconds,omitempty"`
}

// Phase tells how far a run has come.
// +kubebuilder:validation:Enum=Pending;Baseline;Candidate;Completed
type Phase string

const (
	// PhasePending means that nothing was started yet.
	PhasePending Phase = "Pending"
	// PhaseBaseline means that the workload is being tried without the patch.
	PhaseBaseline Phase = "Baseline"
	// PhaseCandidate means that the workload is being tried with the patch.
	PhaseCandidate Phase = "Candidate"
	// PhaseCompleted means that the verdict is final.
	PhaseCompleted Phase = "Completed"
)

// ValidationRunStatus says what happened.
type ValidationRunStatus struct {
	// Phase tells how far the run has come.
	// +optional
	Phase Phase `json:"phase,omitempty"`

	// Verdict is set once the run is completed. PASS means that the checks
	// passed under the recorded test conditions, not that the patch is safe
	// everywhere.
	// +optional
	// +kubebuilder:validation:Enum=PASS;FAIL;INCONCLUSIVE
	Verdict string `json:"verdict,omitempty"`

	// Reason explains the verdict.
	// +optional
	Reason string `json:"reason,omitempty"`

	// StartedAt is when the operator began to work on the run.
	// +optional
	StartedAt *metav1.Time `json:"startedAt,omitempty"`

	// CompletedAt is when the verdict was reached.
	// +optional
	CompletedAt *metav1.Time `json:"completedAt,omitempty"`

	// Evidence names the ConfigMap in the same namespace that holds the report.
	// +optional
	Evidence *corev1.LocalObjectReference `json:"evidence,omitempty"`

	// Conditions describe the run in more detail.
	// +optional
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// ValidationRun asks KubeVerdict to try one patch.
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Verdict",type=string,JSONPath=`.status.verdict`
// +kubebuilder:printcolumn:name="Reason",type=string,JSONPath=`.status.reason`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type ValidationRun struct {
	metav1.TypeMeta `json:",inline"`
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// Spec cannot change: a verdict must always belong to the inputs next to it.
	// +required
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="spec cannot be changed; create a new ValidationRun instead"
	Spec ValidationRunSpec `json:"spec"`
	// +optional
	Status ValidationRunStatus `json:"status,omitzero"`
}

// ValidationRunList is a list of ValidationRuns.
//
// +kubebuilder:object:root=true
type ValidationRunList struct {
	metav1.TypeMeta `json:",inline"`
	// +optional
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []ValidationRun `json:"items"`
}
