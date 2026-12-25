package controller

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/fahrimert/kube-verdict-2/api/v1alpha1"
	"github.com/fahrimert/kube-verdict-2/internal/evidence"
	"github.com/fahrimert/kube-verdict-2/internal/verify"
)

// baselineKey holds the finished baseline with its logs and events. The report
// is written from it, also if that takes a second attempt.
const baselineKey = "baseline.json"

// evidenceName is different for each run, even if a deleted run had the same
// name and its evidence is still there.
func evidenceName(run *v1alpha1.ValidationRun) string {
	return fmt.Sprintf("%s-evidence-%.8s", run.Name, run.UID)
}

// saveBaseline keeps the details of the finished baseline for the report.
func (r *Reconciler) saveBaseline(ctx context.Context, run *v1alpha1.ValidationRun, result verify.CaseResult) error {
	data, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("encode baseline: %w", err)
	}
	return r.writeConfigMap(ctx, run, map[string]string{baselineKey: string(data)})
}

// loadBaseline returns the finished baseline. The status alone decides about
// verdicts; the ConfigMap only adds logs and events, because more people may be
// able to change it.
func (r *Reconciler) loadBaseline(ctx context.Context, run *v1alpha1.ValidationRun) verify.CaseResult {
	result := toResult("baseline", run.Status.Baseline)
	configMap := &corev1.ConfigMap{}
	key := client.ObjectKey{Namespace: run.Namespace, Name: evidenceName(run)}
	if err := r.Client.Get(ctx, key, configMap); err != nil || !metav1.IsControlledBy(configMap, run) {
		return result
	}
	var stored verify.CaseResult
	if err := json.Unmarshal([]byte(configMap.Data[baselineKey]), &stored); err != nil {
		return result
	}
	pod := result.Details.Pod
	if pod != nil && stored.Details.Pod != nil {
		pod.Phase, pod.Restarts, pod.UserIDs = stored.Details.Pod.Phase, stored.Details.Pod.Restarts, stored.Details.Pod.UserIDs
	}
	result.Details = stored.Details
	result.Details.Pod = pod
	return result
}

// saveEvidence writes the final report.
func (r *Reconciler) saveEvidence(ctx context.Context, run *v1alpha1.ValidationRun, result verify.CandidateResult) (*v1alpha1.EvidenceReference, error) {
	report := evidence.New(string(run.UID), evidence.Environment{Cluster: r.Sandbox.ID})
	report.StartedAt = run.Status.StartedAt.UTC()
	report.FinishedAt = time.Now().UTC()
	report.AddInput("baseline", "spec.baseline", run.Spec.Baseline.Raw)
	report.AddInput("service", "spec.service", run.Spec.Service.Raw)
	report.AddInput("patch", "spec.patch", run.Spec.Patch.Raw)
	report.TargetPolicy = run.Spec.TargetPolicy
	report.Candidates = []verify.CandidateResult{result}
	report.Cleanup = "see the condition CleanedUp of the ValidationRun"
	if run.Status.Baseline != nil {
		baseline := r.loadBaseline(ctx, run)
		report.Baseline = &baseline
		// Best effort: a missing version does not change the result.
		if version, err := r.Sandbox.Client.Discovery().ServerVersion(); err == nil {
			report.Environment.KubernetesVersion = version.GitVersion
		}
	}
	data, err := report.JSON()
	if err != nil {
		return nil, err
	}
	err = r.writeConfigMap(ctx, run, map[string]string{
		evidence.JSONFile:     string(data),
		evidence.MarkdownFile: report.Markdown(),
	})
	if err != nil {
		return nil, err
	}
	return &v1alpha1.EvidenceReference{
		ConfigMap: evidenceName(run),
		SHA256:    fmt.Sprintf("%x", sha256.Sum256(data)),
	}, nil
}

// writeConfigMap sets keys in the run's own ConfigMap. The ConfigMap is deleted
// together with the run.
func (r *Reconciler) writeConfigMap(ctx context.Context, run *v1alpha1.ValidationRun, data map[string]string) error {
	configMap := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: run.Namespace, Name: evidenceName(run)}}
	err := r.Client.Get(ctx, client.ObjectKeyFromObject(configMap), configMap)
	switch {
	case apierrors.IsNotFound(err):
		configMap.Labels = map[string]string{"app.kubernetes.io/part-of": "kube-verdict-2"}
		if err := controllerutil.SetControllerReference(run, configMap, r.Client.Scheme()); err != nil {
			return fmt.Errorf("set owner of evidence: %w", err)
		}
		configMap.Data = data
		err = r.Client.Create(ctx, configMap)
	case err != nil:
		return fmt.Errorf("read evidence: %w", err)
	case !metav1.IsControlledBy(configMap, run):
		return fmt.Errorf("ConfigMap %s does not belong to this run", configMap.Name)
	default:
		if configMap.Data == nil {
			configMap.Data = map[string]string{}
		}
		maps.Copy(configMap.Data, data)
		err = r.Client.Update(ctx, configMap)
	}
	if err != nil {
		return fmt.Errorf("write evidence: %w", err)
	}
	return nil
}
