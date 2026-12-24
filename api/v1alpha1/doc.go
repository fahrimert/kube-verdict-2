// Package v1alpha1 defines the KubeVerdict API.
//
// +kubebuilder:object:generate=true
// +groupName=kube-verdict-2.fahrimert.github.io
package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// GroupVersion identifies this API.
var GroupVersion = schema.GroupVersion{Group: "kube-verdict-2.fahrimert.github.io", Version: "v1alpha1"}

// AddToScheme registers the types of this package.
func AddToScheme(scheme *runtime.Scheme) error {
	scheme.AddKnownTypes(GroupVersion, &ValidationRun{}, &ValidationRunList{})
	metav1.AddToGroupVersion(scheme, GroupVersion)
	return nil
}
