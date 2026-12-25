package v1alpha1

import (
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

	// TargetPolicy is the Kyverno policy that the patch is meant to satisfy. The
	// patch must also not violate any other built-in policy that the baseline
	// passes. Without a target, only readOnlyRootFilesystem is checked. With
	// require-run-as-nonroot, the patch may also set runAsNonRoot and runAsUser,
	// and the workload may run as root in the test cluster.
	// +optional
	// +kubebuilder:validation:Enum=require-ro-rootfs;require-run-as-nonroot
	TargetPolicy string `json:"targetPolicy,omitempty"`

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

const (
	// ConditionAccepted tells whether the inputs may be run at all.
	ConditionAccepted = "Accepted"
	// ConditionCleanedUp tells whether everything the run created in the test
	// cluster is gone.
	ConditionCleanedUp = "CleanedUp"
)

// CheckResult is the outcome of one check.
// +kubebuilder:validation:Enum=passed;failed;unknown
type CheckResult string

// CaseStatus is what was observed when the workload was tried once, with or
// without the patch. The operator also uses it to continue after a restart.
type CaseStatus struct {
	// Namespace is where the workload runs in the test cluster.
	// +required
	Namespace string `json:"namespace"`
	// StartedAt is when the operator decided to start the workload.
	// +required
	StartedAt metav1.Time `json:"startedAt"`
	// ReadyAt is when the Pod was first seen ready.
	// +optional
	ReadyAt *metav1.Time `json:"readyAt,omitempty"`
	// FinishedAt is when all checks had a final result.
	// +optional
	FinishedAt *metav1.Time `json:"finishedAt,omitempty"`
	// Pod is the name of the observed Pod.
	// +optional
	Pod string `json:"pod,omitempty"`
	// ImageIDs are the images that really ran, by container name.
	// +optional
	ImageIDs map[string]string `json:"imageIDs,omitempty"`
	// Applied tells whether the live Pod has the intended configuration.
	// +optional
	Applied CheckResult `json:"applied,omitempty"`
	// Security tells whether the live Pod passes the target policy, or the
	// readOnlyRootFilesystem check if there is none.
	// +optional
	Security CheckResult `json:"security,omitempty"`
	// Violations names every policy that the live Pod violates.
	// +optional
	// +listType=set
	Violations []string `json:"violations,omitempty"`
	// PolicySet names the policies that were evaluated.
	// +optional
	PolicySet string `json:"policySet,omitempty"`
	// Ready tells whether the Pod became ready.
	// +optional
	Ready CheckResult `json:"ready,omitempty"`
	// Smoke tells whether the application answered the smoke test correctly.
	// +optional
	Smoke CheckResult `json:"smoke,omitempty"`
	// Refused is why Kubernetes does not start a container that must not run as
	// root.
	// +optional
	Refused string `json:"refused,omitempty"`
	// ExitCode is the last non-zero container exit code.
	// +optional
	ExitCode int32 `json:"exitCode,omitempty"`
	// InfraError is a problem outside the application.
	// +optional
	InfraError string `json:"infraError,omitempty"`
}

// EvidenceReference points to the report of a run.
type EvidenceReference struct {
	// ConfigMap is the name of a ConfigMap in the namespace of the run. Its key
	// report.md is for reading, evidence.json for tools.
	// +required
	ConfigMap string `json:"configMap"`
	// SHA256 is the checksum of evidence.json. It shows whether the ConfigMap
	// was changed afterwards.
	// +required
	SHA256 string `json:"sha256"`
}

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

	// Baseline is what was observed without the patch.
	// +optional
	Baseline *CaseStatus `json:"baseline,omitempty"`

	// Candidate is what was observed with the patch.
	// +optional
	Candidate *CaseStatus `json:"candidate,omitempty"`

	// Evidence points to the report.
	// +optional
	Evidence *EvidenceReference `json:"evidence,omitempty"`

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
// +kubebuilder:printcolumn:name="Target",type=string,priority=1,JSONPath=`.spec.targetPolicy`
// +kubebuilder:printcolumn:name="Reason",type=string,JSONPath=`.status.reason`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
// +kubebuilder:validation:XValidation:rule="size(self.metadata.name) <= 63",message="name must be no more than 63 characters"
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
