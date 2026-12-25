package controller

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/workqueue"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	"github.com/fahrimert/kube-verdict-2/api/v1alpha1"
	"github.com/fahrimert/kube-verdict-2/internal/verify"
)

const (
	finalizer = "kube-verdict-2.fahrimert.github.io/cleanup"

	// immediately continues with the next phase, once the last one is saved.
	immediately = time.Millisecond
	// cleanupRetry is the pause while the test cluster cannot be cleaned up.
	cleanupRetry = 15 * time.Second
	// maxConcurrentRuns keeps one slow run from delaying all others.
	maxConcurrentRuns = 4
	// Errors are retried after a growing pause. It stays short, because a run
	// has a time limit of its own.
	firstRetry, lastRetry = 100 * time.Millisecond, 15 * time.Second
)

// Reconciler carries out ValidationRuns.
//
// It never waits for a workload. Each call looks at one run, does the next small piece of
// work and saves how far it got in the status of the run. A phase is saved
// before its work begins, so a restarted operator finds the namespaces of its
// predecessor and continues with them instead of starting over.
type Reconciler struct {
	// Client must read ValidationRuns and ConfigMaps from the API server and
	// not from a cache. An outdated status could repeat finished work.
	Client  client.Client
	Sandbox Sandbox
	// Smoke creates the smoke test for a Service.
	Smoke func(kubernetes.Interface, *corev1.Service) func(context.Context, string) verify.SmokeResult
	// Policies judges the workloads of runs with a target policy.
	Policies verify.Policies
	// PollInterval is the pause between two looks at a workload.
	PollInterval time.Duration
}

// SetupWithManager registers the reconciler.
func (r *Reconciler) SetupWithManager(manager ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(manager).
		// Changes to the status are our own and need no reaction.
		For(&v1alpha1.ValidationRun{}, builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		WithOptions(controller.Options{
			MaxConcurrentReconciles: maxConcurrentRuns,
			RateLimiter:             workqueue.NewTypedItemExponentialFailureRateLimiter[ctrl.Request](firstRetry, lastRetry),
		}).
		Named("validationrun").
		Complete(r)
}

// Reconcile moves one run a step forward.
func (r *Reconciler) Reconcile(ctx context.Context, request ctrl.Request) (ctrl.Result, error) {
	run := &v1alpha1.ValidationRun{}
	if err := r.Client.Get(ctx, request.NamespacedName, run); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	before := run.DeepCopy()
	pause, err := r.advance(ctx, run)
	if err != nil {
		return ctrl.Result{}, err
	}

	// Both updates fail if someone else changed the run in the meantime. Then
	// nothing is saved and the same step is done again.
	if !equality.Semantic.DeepEqual(before.Status, run.Status) {
		err = r.Client.Status().Update(ctx, run)
	} else if !equality.Semantic.DeepEqual(before.Finalizers, run.Finalizers) {
		err = r.Client.Update(ctx, run)
	}
	if apierrors.IsConflict(err) {
		return ctrl.Result{RequeueAfter: r.PollInterval}, nil
	}
	if err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if before.Status.Phase != run.Status.Phase {
		log.FromContext(ctx).Info("new phase", "phase", run.Status.Phase, "verdict", run.Status.Verdict, "reason", run.Status.Reason)
	}
	return ctrl.Result{RequeueAfter: pause}, nil
}

// advance does the next piece of work. It changes either the status or the
// finalizers of the run, never both, and returns when to come back. Zero means
// that there is nothing left to do.
func (r *Reconciler) advance(ctx context.Context, run *v1alpha1.ValidationRun) (time.Duration, error) {
	cleaned := meta.IsStatusConditionTrue(run.Status.Conditions, v1alpha1.ConditionCleanedUp)
	switch {
	case !run.DeletionTimestamp.IsZero():
		// Without a baseline the run never got as far as the test cluster.
		if !controllerutil.ContainsFinalizer(run, finalizer) {
			return 0, nil
		}
		if run.Status.Baseline != nil && !cleaned {
			return r.cleanUp(ctx, run), nil
		}
		controllerutil.RemoveFinalizer(run, finalizer)
		return 0, nil
	case run.Status.Phase == v1alpha1.PhaseCompleted && cleaned:
		// Nothing is left that a deletion would have to wait for.
		controllerutil.RemoveFinalizer(run, finalizer)
		return 0, nil
	case run.Status.Phase == v1alpha1.PhaseCompleted:
		return r.cleanUp(ctx, run), nil
	case controllerutil.AddFinalizer(run, finalizer):
		return immediately, nil
	case run.Status.Phase == v1alpha1.PhaseBaseline, run.Status.Phase == v1alpha1.PhaseCandidate:
		return r.runCase(ctx, run)
	}
	return r.begin(ctx, run)
}

// begin checks the inputs and the test cluster before anything is created.
func (r *Reconciler) begin(ctx context.Context, run *v1alpha1.ValidationRun) (time.Duration, error) {
	if run.Status.StartedAt == nil {
		now := metav1.Now()
		run.Status.Phase, run.Status.StartedAt = v1alpha1.PhasePending, &now
	}
	if _, err := parseInputs(run.Spec); err != nil {
		setCondition(run, v1alpha1.ConditionAccepted, metav1.ConditionFalse, "InvalidInput", err.Error())
		return r.stop(ctx, run, "rejected before running: "+err.Error())
	}
	setCondition(run, v1alpha1.ConditionAccepted, metav1.ConditionTrue, "ValidInput", "the patch only changes allowed fields")

	if err := r.Sandbox.check(ctx); err != nil {
		if errors.Is(err, errWrongSandbox) || expired(run, *run.Status.StartedAt) {
			return r.stop(ctx, run, "infrastructure error: "+err.Error())
		}
		return r.PollInterval, nil
	}
	run.Status.Phase = v1alpha1.PhaseBaseline
	run.Status.Baseline = newCase(run, "baseline")
	return immediately, nil
}

// runCase looks after the workload of the current phase.
func (r *Reconciler) runCase(ctx context.Context, run *v1alpha1.ValidationRun) (time.Duration, error) {
	in, err := parseInputs(run.Spec)
	if err != nil {
		// The spec cannot change, but a newer operator may have stricter rules.
		return r.stop(ctx, run, "rejected while running: "+err.Error())
	}
	name, status, deployment := "baseline", &run.Status.Baseline, in.baseline
	if run.Status.Phase == v1alpha1.PhaseCandidate {
		name, status, deployment = run.Name, &run.Status.Candidate, in.candidate.Deployment
	}
	if *status == nil {
		return r.stop(ctx, run, "infrastructure error: the status of the run is damaged")
	}

	result := toResult(name, *status)
	if err := r.Sandbox.check(ctx); err != nil {
		if !errors.Is(err, errWrongSandbox) && !expired(run, (*status).StartedAt) {
			return r.PollInterval, nil
		}
		result.Observation.InfraError = err.Error()
		result.FinishedAt = time.Now().UTC()
	} else {
		experiment := verify.Experiment{
			Client:       r.Sandbox.Client,
			Owner:        string(run.UID),
			Service:      in.service,
			Smoke:        r.Smoke(r.Sandbox.Client, in.service),
			Target:       run.Spec.TargetPolicy,
			Policies:     r.Policies,
			CaseTimeout:  timeout(run),
			PollInterval: r.PollInterval,
			Log:          io.Discard,
		}
		if !experiment.Step(ctx, verify.Case{Name: name, Namespace: result.Namespace, Deployment: deployment}, &result) {
			*status = toStatus(result)
			return r.PollInterval, nil
		}
	}
	*status = toStatus(result)

	if run.Status.Phase == v1alpha1.PhaseCandidate {
		return r.complete(ctx, run, verify.Judge(r.loadBaseline(ctx, run), result))
	}
	if err := r.saveBaseline(ctx, run, result); err != nil {
		return 0, err
	}
	if verify.BaselineProblem(result.Observation) != "" {
		return r.complete(ctx, run, verify.CandidateResult{
			Name:     run.Name,
			Decision: verify.Decide(result.Observation, verify.Observation{}),
		})
	}
	run.Status.Phase = v1alpha1.PhaseCandidate
	run.Status.Candidate = newCase(run, "candidate")
	return immediately, nil
}

// stop ends a run that could not be tried, or not to the end.
func (r *Reconciler) stop(ctx context.Context, run *v1alpha1.ValidationRun, reason string) (time.Duration, error) {
	return r.complete(ctx, run, verify.CandidateResult{
		Name:     run.Name,
		Decision: verify.Decision{Verdict: verify.Inconclusive, Reason: reason},
	})
}

// complete stores the evidence first and the verdict after it, so that a
// verdict never exists without its evidence.
func (r *Reconciler) complete(ctx context.Context, run *v1alpha1.ValidationRun, result verify.CandidateResult) (time.Duration, error) {
	reference, err := r.saveEvidence(ctx, run, result)
	if err != nil {
		return 0, err
	}
	if result.Case != nil {
		run.Status.Candidate = toStatus(*result.Case)
	}
	now := metav1.Now()
	run.Status.Phase = v1alpha1.PhaseCompleted
	run.Status.Verdict = string(result.Verdict)
	run.Status.Reason = result.Reason
	run.Status.CompletedAt = &now
	run.Status.Evidence = reference
	if run.Status.Baseline == nil {
		setCondition(run, v1alpha1.ConditionCleanedUp, metav1.ConditionTrue, "NothingCreated", "nothing was created in the test cluster")
	}
	return immediately, nil
}

// cleanUp removes the namespaces of the run and records the result as a
// condition.
func (r *Reconciler) cleanUp(ctx context.Context, run *v1alpha1.ValidationRun) time.Duration {
	left, err := r.Sandbox.deleteNamespaces(ctx, run)
	if err != nil {
		setCondition(run, v1alpha1.ConditionCleanedUp, metav1.ConditionFalse, "Failed", fmt.Sprintf(
			"%v; the operator keeps trying. If the test cluster no longer exists, remove the finalizer %s to delete this run", err, finalizer))
		return cleanupRetry
	}
	if left > 0 {
		setCondition(run, v1alpha1.ConditionCleanedUp, metav1.ConditionFalse, "Deleting", "waiting for the test namespaces to disappear")
		return r.PollInterval
	}
	setCondition(run, v1alpha1.ConditionCleanedUp, metav1.ConditionTrue, "Deleted", "the test namespaces were deleted")
	return immediately
}

func newCase(run *v1alpha1.ValidationRun, suffix string) *v1alpha1.CaseStatus {
	return &v1alpha1.CaseStatus{
		Namespace: fmt.Sprintf("kube-verdict-2-%s-%s", run.UID, suffix),
		StartedAt: metav1.Now(),
	}
}

func timeout(run *v1alpha1.ValidationRun) time.Duration {
	return time.Duration(run.Spec.TimeoutSeconds) * time.Second
}

func expired(run *v1alpha1.ValidationRun, since metav1.Time) bool {
	return time.Since(since.Time) >= timeout(run)
}

func setCondition(run *v1alpha1.ValidationRun, kind string, status metav1.ConditionStatus, reason, message string) {
	meta.SetStatusCondition(&run.Status.Conditions, metav1.Condition{
		Type: kind, Status: status, Reason: reason, Message: message, ObservedGeneration: run.Generation,
	})
}
