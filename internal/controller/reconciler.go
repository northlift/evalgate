// Package controller reconciles AgentEvaluation requests into owned, bounded
// Kubernetes Jobs, independently verifies observations and records evidence.
package controller

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlcontroller "sigs.k8s.io/controller-runtime/pkg/controller"

	apiv1alpha1 "evalgate.northlift.dev/api/v1alpha1"
	"evalgate.northlift.dev/internal/candidate"
	"evalgate.northlift.dev/internal/evidence"
	"evalgate.northlift.dev/internal/metrics"
	"evalgate.northlift.dev/internal/policy"
	"evalgate.northlift.dev/internal/suite"
	"evalgate.northlift.dev/internal/verifier"
)

// Condition types exposed in status.
const (
	ConditionProgressing = "Progressing"
	ConditionReady       = "Ready"
)

// Config contains controller runtime limits and identity configuration.
type Config struct {
	WorkerImage              string
	WorkerImagePullPolicy    string
	WorkerServiceAccount     string
	WatchNamespace           string
	MaxConcurrentEvaluations int
	JobRetentionSeconds      int32
	EvaluatorVersion         string
	KubernetesVersion        string
	ControllerVersion        string
}

// Reconciler reconciles AgentEvaluation objects in one namespace.
type Reconciler struct {
	client.Client
	// APIReader is an uncached reader used for pressure, ownership and
	// identity-sensitive reads so cache lag cannot create duplicate or
	// over-capacity workloads.
	APIReader client.Reader
	Scheme    *runtime.Scheme
	Config    Config
}

func (r *Reconciler) reader() client.Reader {
	if r.APIReader != nil {
		return r.APIReader
	}
	return r.Client
}

type validationFailure struct {
	reason  string
	message string
}

// DefaultEvaluationDeadlineSeconds bounds a complete evaluation lifecycle when
// spec.execution.deadlineSeconds is omitted.
const DefaultEvaluationDeadlineSeconds int32 = 120

type executionPlan struct {
	candidateID     string
	fixtureVersion  string
	candidateDigest string
	suiteDef        suite.Definition
	suiteName       string
	suiteVersion    string
	suiteDigest     string
	policy          apiv1alpha1.PolicySnapshot
	policyDigest    string
	maxRetries      int32
	deadlineSeconds int32
}

// SetupWithManager registers the controller for AgentEvaluation and owned Jobs.
func (r *Reconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&apiv1alpha1.AgentEvaluation{}).
		Owns(&batchv1.Job{}).
		WithOptions(ctrlcontroller.Options{MaxConcurrentReconciles: 1}).
		Complete(r)
}

// Reconcile drives one AgentEvaluation toward a durable terminal decision.
func (r *Reconciler) Reconcile(ctx context.Context, req ctrl.Request) (result ctrl.Result, err error) {
	defer func() {
		if err != nil {
			metrics.IncReconcileError()
		}
	}()

	var ae apiv1alpha1.AgentEvaluation
	if err := r.reader().Get(ctx, req.NamespacedName, &ae); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}
	log := ctrl.Log.WithValues(
		"evaluation", req.NamespacedName.String(),
		"uid", string(ae.UID),
		"generation", ae.Generation,
	)

	if !ae.DeletionTimestamp.IsZero() {
		// Kubernetes ownerReferences garbage-collect owned Jobs and Pods.
		log.Info("evaluation is deleting; owned resources are garbage-collected")
		return ctrl.Result{}, nil
	}

	origStatus := ae.Status.DeepCopy()

	if ae.Status.ObservedGeneration != ae.Generation {
		if err := r.resetForGeneration(ctx, &ae, log); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{Requeue: true}, nil
	}

	if isTerminal(ae.Status.Phase) {
		_ = r.refreshGauges(ctx, req.Namespace)
		return ctrl.Result{}, nil
	}

	if ae.Spec.Cancel {
		if err := r.cancelEvaluation(ctx, &ae, origStatus, log); err != nil {
			return ctrl.Result{}, err
		}
		_ = r.refreshGauges(ctx, req.Namespace)
		return ctrl.Result{}, nil
	}

	plan, failure := r.resolvePlan(&ae)
	if failure != nil {
		log.Info("evaluation request rejected by validation", "reason", failure.reason, "message", failure.message)
		finalizeTerminal(&ae, apiv1alpha1.PhaseRejected, apiv1alpha1.DecisionRejected, failure.reason, failure.message)
		if err := r.updateStatus(ctx, &ae, origStatus); err != nil {
			return ctrl.Result{}, err
		}
		recordTerminal(&ae)
		_ = r.refreshGauges(ctx, req.Namespace)
		return ctrl.Result{}, nil
	}

	if r.evaluationDeadlineExceeded(&ae, plan) {
		if err := r.deleteAllOwnedJobs(ctx, &ae); err != nil {
			return ctrl.Result{}, err
		}
		ae.Status.Evidence = nil
		ae.Status.ResultSummary = nil
		finalizeTerminal(&ae, apiv1alpha1.PhaseInconclusive, apiv1alpha1.DecisionInconclusive,
			apiv1alpha1.ReasonEvaluationDeadlineExceeded,
			fmt.Sprintf("evaluation lifecycle exceeded its %d second deadline across queueing, retries and execution", plan.deadlineSeconds))
		if err := r.updateStatus(ctx, &ae, origStatus); err != nil {
			return ctrl.Result{}, err
		}
		recordTerminal(&ae)
		log.Info("evaluation lifecycle deadline exceeded", "deadlineSeconds", plan.deadlineSeconds)
		_ = r.refreshGauges(ctx, req.Namespace)
		return ctrl.Result{}, nil
	}

	ae.Status.Candidate = &apiv1alpha1.CandidateIdentity{
		ID:                  plan.candidateID,
		FixtureVersion:      plan.fixtureVersion,
		ConfigurationDigest: plan.candidateDigest,
		Image:               r.Config.WorkerImage,
	}
	ae.Status.Suite = &apiv1alpha1.SuiteIdentity{
		Name:    plan.suiteName,
		Version: plan.suiteVersion,
		Digest:  plan.suiteDigest,
	}
	ae.Status.PolicyDigest = plan.policyDigest

	attempt := ae.Status.Attempt
	if attempt < 1 {
		attempt = 1
	}

	jobs, err := r.listOwnedJobs(ctx, &ae)
	if err != nil {
		return ctrl.Result{}, err
	}
	current, err := r.selectCurrentJob(ctx, &ae, jobs, attempt, log)
	if err != nil {
		return ctrl.Result{}, err
	}
	if current != nil {
		return r.observeExistingJob(ctx, &ae, plan, current, origStatus, attempt, log)
	}

	if recordedExecutionMissing(&ae, attempt) {
		log.Info("previously recorded execution Job is missing; failing closed", "reason", apiv1alpha1.ReasonMissingEvidence, "attempt", attempt)
		ae.Status.Evidence = nil
		ae.Status.ResultSummary = nil
		finalizeTerminal(&ae, apiv1alpha1.PhaseInconclusive, apiv1alpha1.DecisionInconclusive,
			apiv1alpha1.ReasonMissingEvidence, "previously recorded execution Job and terminal evidence are no longer available")
		if err := r.updateStatus(ctx, &ae, origStatus); err != nil {
			return ctrl.Result{}, err
		}
		recordTerminal(&ae)
		_ = r.refreshGauges(ctx, req.Namespace)
		return ctrl.Result{}, nil
	}

	active, err := r.countActiveJobs(ctx, req.Namespace)
	if err != nil {
		return ctrl.Result{}, err
	}
	if r.Config.MaxConcurrentEvaluations > 0 && active >= r.Config.MaxConcurrentEvaluations {
		changed := ae.Status.Phase != apiv1alpha1.PhaseQueued ||
			ae.Status.ReasonCode != apiv1alpha1.ReasonCapacityReached ||
			ae.Status.Attempt != attempt
		if changed {
			ae.Status.Attempt = attempt
			ae.Status.Phase = apiv1alpha1.PhaseQueued
			ae.Status.ReasonCode = apiv1alpha1.ReasonCapacityReached
			ae.Status.Message = fmt.Sprintf("waiting for execution capacity (%d active, limit %d)", active, r.Config.MaxConcurrentEvaluations)
			setProgressConditions(&ae)
			if err := r.updateStatus(ctx, &ae, origStatus); err != nil {
				return ctrl.Result{}, err
			}
			log.Info("evaluation queued", "active", active, "limit", r.Config.MaxConcurrentEvaluations)
		}
		_ = r.refreshGauges(ctx, req.Namespace)
		return ctrl.Result{RequeueAfter: time.Second}, nil
	}

	execID := ExecutionID(string(ae.UID), ae.Generation, attempt)
	expectedJobName := ExecutionJobName(string(ae.UID), ae.Generation, attempt)
	// Record durable execution intent before creating the named Job. If the
	// controller is interrupted between creation and observation, a missing Job
	// is recognized from this intent and fails closed.
	ae.Status.ObservedGeneration = ae.Generation
	ae.Status.Attempt = attempt
	ae.Status.ExecutionID = execID
	ae.Status.JobName = expectedJobName
	ae.Status.JobUID = ""
	ae.Status.StartTime = nil
	ae.Status.CompletionTime = nil
	ae.Status.Evidence = nil
	ae.Status.ResultSummary = nil
	ae.Status.Phase = apiv1alpha1.PhasePending
	ae.Status.Decision = ""
	ae.Status.ReasonCode = apiv1alpha1.ReasonExecutionCreated
	ae.Status.Message = "execution identity persisted before workload creation"
	setProgressConditions(&ae)
	if err := r.updateStatus(ctx, &ae, origStatus); err != nil {
		return ctrl.Result{}, err
	}
	job := BuildJob(JobParameters{
		Evaluation:            &ae,
		CandidateID:           plan.candidateID,
		FixtureVersion:        plan.fixtureVersion,
		SuiteName:             plan.suiteName,
		SuiteDigest:           plan.suiteDigest,
		PolicyDigest:          plan.policyDigest,
		Policy:                plan.policy,
		Attempt:               attempt,
		ExecutionID:           execID,
		WorkerImage:           r.Config.WorkerImage,
		WorkerImagePullPolicy: r.Config.WorkerImagePullPolicy,
		WorkerSA:              r.Config.WorkerServiceAccount,
		RetentionSecond:       r.Config.JobRetentionSeconds,
		LifecycleDeadline:     ae.CreationTimestamp.Time.Add(time.Duration(plan.deadlineSeconds) * time.Second),
	})
	if err := r.Create(ctx, job); err != nil {
		if apierrors.IsAlreadyExists(err) {
			return ctrl.Result{Requeue: true}, nil
		}
		return ctrl.Result{}, err
	}
	now := metav1.Now()
	ae.Status.ObservedGeneration = ae.Generation
	ae.Status.Attempt = attempt
	ae.Status.ExecutionID = execID
	ae.Status.JobName = job.Name
	ae.Status.JobUID = string(job.UID)
	ae.Status.StartTime = &now
	ae.Status.CompletionTime = nil
	ae.Status.Evidence = nil
	ae.Status.ResultSummary = nil
	ae.Status.Phase = apiv1alpha1.PhaseRunning
	ae.Status.Decision = ""
	ae.Status.ReasonCode = apiv1alpha1.ReasonExecutionRunning
	ae.Status.Message = "evaluation workload created and running"
	setProgressConditions(&ae)
	if err := r.updateStatus(ctx, &ae, origStatus); err != nil {
		return ctrl.Result{}, err
	}
	log.Info("execution job created", "job", job.Name, "attempt", attempt, "executionId", execID)
	_ = r.refreshGauges(ctx, req.Namespace)
	return ctrl.Result{RequeueAfter: 2 * time.Second}, nil
}

func (r *Reconciler) resetForGeneration(ctx context.Context, ae *apiv1alpha1.AgentEvaluation, log interface{ Info(string, ...any) }) error {
	if err := r.deleteAllOwnedJobs(ctx, ae); err != nil {
		return err
	}
	ae.Status = apiv1alpha1.AgentEvaluationStatus{
		ObservedGeneration: ae.Generation,
		Phase:              apiv1alpha1.PhasePending,
		ReasonCode:         apiv1alpha1.PhasePending,
		Message:            "new evaluation generation observed; prior execution and evidence invalidated",
	}
	setProgressConditions(ae)
	if err := r.Status().Update(ctx, ae); err != nil {
		return err
	}
	log.Info("evaluation status reset for new generation")
	return nil
}

func (r *Reconciler) cancelEvaluation(ctx context.Context, ae *apiv1alpha1.AgentEvaluation, origStatus *apiv1alpha1.AgentEvaluationStatus, log interface{ Info(string, ...any) }) error {
	if err := r.deleteAllOwnedJobs(ctx, ae); err != nil {
		return err
	}
	ae.Status.JobName = ""
	ae.Status.JobUID = ""
	ae.Status.ExecutionID = ""
	ae.Status.ResultSummary = nil
	ae.Status.Evidence = nil
	finalizeTerminal(ae, apiv1alpha1.PhaseCancelled, apiv1alpha1.DecisionCancelled,
		apiv1alpha1.ReasonRequestCancelled, "evaluation cancelled by request; transient workload cleanup requested")
	if err := r.updateStatus(ctx, ae, origStatus); err != nil {
		return err
	}
	recordTerminal(ae)
	log.Info("evaluation cancelled", "reason", apiv1alpha1.ReasonRequestCancelled)
	return nil
}

func (r *Reconciler) resolvePlan(ae *apiv1alpha1.AgentEvaluation) (executionPlan, *validationFailure) {
	var plan executionPlan
	spec := ae.Spec

	version, ok := candidate.Lookup(spec.Candidate.ID)
	if !ok {
		return plan, &validationFailure{
			reason:  apiv1alpha1.ReasonUnsupportedCandidate,
			message: fmt.Sprintf("candidate %q is not in the controller allowlist", spec.Candidate.ID),
		}
	}
	digest, ok := candidate.Digest(spec.Candidate.ID)
	if !ok {
		return plan, &validationFailure{reason: apiv1alpha1.ReasonUnsupportedCandidate, message: "candidate allowlist digest unavailable"}
	}
	if spec.Candidate.Image != "" && spec.Candidate.Image != r.Config.WorkerImage {
		return plan, &validationFailure{
			reason:  apiv1alpha1.ReasonUnsupportedCandidateImage,
			message: fmt.Sprintf("candidate image %q does not match the allowlisted worker image", spec.Candidate.Image),
		}
	}
	if spec.Candidate.ConfigurationDigest != "" && spec.Candidate.ConfigurationDigest != digest {
		return plan, &validationFailure{
			reason:  apiv1alpha1.ReasonCandidateDigestMismatch,
			message: "candidate configuration digest does not match the allowlisted candidate definition",
		}
	}

	def, err := suite.Load()
	if err != nil {
		return plan, &validationFailure{reason: apiv1alpha1.ReasonInvalidRequest, message: "canonical evaluation suite is unavailable"}
	}
	if spec.Suite.Name != suite.Name {
		return plan, &validationFailure{
			reason:  apiv1alpha1.ReasonUnsupportedSuite,
			message: fmt.Sprintf("suite %q is not in the suite allowlist", spec.Suite.Name),
		}
	}
	if spec.Suite.Digest != suite.Digest() {
		return plan, &validationFailure{
			reason:  apiv1alpha1.ReasonSuiteDigestMismatch,
			message: "suite digest does not match the canonical versioned suite definition",
		}
	}

	resolvedPolicy, err := policy.Resolve(spec.Policy)
	if err != nil {
		return plan, &validationFailure{reason: apiv1alpha1.ReasonInvalidRequest, message: err.Error()}
	}
	if spec.Execution.MaxRetries < 0 || spec.Execution.MaxRetries > 5 {
		return plan, &validationFailure{reason: apiv1alpha1.ReasonInvalidRequest, message: "execution.maxRetries must be between 0 and 5"}
	}
	deadlineSeconds := DefaultEvaluationDeadlineSeconds
	if spec.Execution.DeadlineSeconds != 0 {
		if spec.Execution.DeadlineSeconds < 1 || spec.Execution.DeadlineSeconds > 3600 {
			return plan, &validationFailure{reason: apiv1alpha1.ReasonInvalidRequest, message: "execution.deadlineSeconds must be between 1 and 3600"}
		}
		deadlineSeconds = spec.Execution.DeadlineSeconds
	}

	plan = executionPlan{
		candidateID:     spec.Candidate.ID,
		fixtureVersion:  version,
		candidateDigest: digest,
		suiteDef:        def,
		suiteName:       suite.Name,
		suiteVersion:    def.Version,
		suiteDigest:     suite.Digest(),
		policy:          resolvedPolicy,
		policyDigest:    policy.Digest(resolvedPolicy),
		maxRetries:      spec.Execution.MaxRetries,
		deadlineSeconds: deadlineSeconds,
	}
	return plan, nil
}

func (r *Reconciler) evaluationDeadlineExceeded(ae *apiv1alpha1.AgentEvaluation, plan executionPlan) bool {
	start := ae.CreationTimestamp.Time
	if start.IsZero() {
		return false
	}
	return time.Since(start) > time.Duration(plan.deadlineSeconds)*time.Second
}

func recordedExecutionMissing(ae *apiv1alpha1.AgentEvaluation, attempt int32) bool {
	if ae.Status.ObservedGeneration != ae.Generation || ae.Status.Attempt != attempt {
		return false
	}
	intentOnly := ae.Status.JobUID == "" && ae.Status.ReasonCode == apiv1alpha1.ReasonExecutionCreated
	if ae.Status.JobUID == "" && !intentOnly {
		return false
	}
	expectedExecID := ExecutionID(string(ae.UID), ae.Generation, attempt)
	expectedJobName := ExecutionJobName(string(ae.UID), ae.Generation, attempt)
	if ae.Status.ExecutionID != expectedExecID || ae.Status.JobName != expectedJobName {
		return false
	}
	return intentOnly || ae.Status.Phase == apiv1alpha1.PhaseRunning || ae.Status.Phase == apiv1alpha1.PhaseVerifying
}

func ownedByEvaluation(job *batchv1.Job, ae *apiv1alpha1.AgentEvaluation) bool {
	for i := range job.OwnerReferences {
		ref := &job.OwnerReferences[i]
		if ref.Controller != nil && *ref.Controller &&
			ref.APIVersion == apiv1alpha1.GroupVersion.String() &&
			ref.Kind == "AgentEvaluation" &&
			ref.Name == ae.Name &&
			ref.UID == ae.UID {
			return true
		}
	}
	return false
}

func hasEvaluationControllerOwner(job *batchv1.Job) bool {
	for i := range job.OwnerReferences {
		ref := &job.OwnerReferences[i]
		if ref.Controller != nil && *ref.Controller &&
			ref.APIVersion == apiv1alpha1.GroupVersion.String() &&
			ref.Kind == "AgentEvaluation" &&
			ref.UID != "" {
			return true
		}
	}
	return false
}

func ownedByJob(pod *corev1.Pod, job *batchv1.Job) bool {
	for i := range pod.OwnerReferences {
		ref := &pod.OwnerReferences[i]
		if ref.Controller != nil && *ref.Controller &&
			ref.APIVersion == "batch/v1" &&
			ref.Kind == "Job" &&
			ref.Name == job.Name &&
			ref.UID == job.UID {
			return true
		}
	}
	return false
}

func (r *Reconciler) listOwnedJobs(ctx context.Context, ae *apiv1alpha1.AgentEvaluation) ([]batchv1.Job, error) {
	var list batchv1.JobList
	if err := r.reader().List(ctx, &list, client.InNamespace(ae.Namespace),
		client.MatchingLabels{LabelEvaluationUID: string(ae.UID)}); err != nil {
		return nil, err
	}
	owned := make([]batchv1.Job, 0, len(list.Items))
	for i := range list.Items {
		if ownedByEvaluation(&list.Items[i], ae) {
			owned = append(owned, list.Items[i])
		}
	}
	return owned, nil
}

func (r *Reconciler) selectCurrentJob(ctx context.Context, ae *apiv1alpha1.AgentEvaluation, jobs []batchv1.Job, attempt int32, log interface{ Info(string, ...any) }) (*batchv1.Job, error) {
	sort.Slice(jobs, func(i, j int) bool { return jobs[i].Name < jobs[j].Name })
	deterministicName := ExecutionJobName(string(ae.UID), ae.Generation, attempt)
	var current *batchv1.Job
	for i := range jobs {
		job := &jobs[i]
		gen, genOK := parseInt64Label(job.Labels, LabelGeneration)
		att, attOK := parseInt32Label(job.Labels, LabelAttempt)
		if !genOK || !attOK || gen != ae.Generation || att != attempt || job.DeletionTimestamp != nil {
			if err := r.deleteJob(ctx, job, "stale or invalid owned execution job"); err != nil {
				return nil, err
			}
			continue
		}
		if job.Name != deterministicName {
			if err := r.deleteJob(ctx, job, "non-deterministic owned execution job"); err != nil {
				return nil, err
			}
			continue
		}
		if current != nil {
			if err := r.deleteJob(ctx, current, "duplicate execution job for same attempt"); err != nil {
				return nil, err
			}
		}
		current = job
	}
	return current, nil
}

func (r *Reconciler) deleteJob(ctx context.Context, job *batchv1.Job, reason string) error {
	propagation := metav1.DeletePropagationBackground
	uid := job.UID
	if err := r.Delete(ctx, job, client.PropagationPolicy(propagation), client.Preconditions{UID: &uid}); err != nil && !apierrors.IsNotFound(err) {
		metrics.IncCleanupFailure()
		ctrl.Log.Error(err, "failed to delete owned execution job", "job", job.Name, "reason", reason)
		return err
	}
	return nil
}

func (r *Reconciler) deleteAllOwnedJobs(ctx context.Context, ae *apiv1alpha1.AgentEvaluation) error {
	jobs, err := r.listOwnedJobs(ctx, ae)
	if err != nil {
		return err
	}
	for i := range jobs {
		job := &jobs[i]
		if err := r.deleteJob(ctx, job, "evaluation cleanup"); err != nil {
			return err
		}
	}
	return nil
}

func (r *Reconciler) observeExistingJob(ctx context.Context, ae *apiv1alpha1.AgentEvaluation, plan executionPlan, job *batchv1.Job, origStatus *apiv1alpha1.AgentEvaluationStatus, attempt int32, log interface {
	Info(string, ...any)
	Error(error, string, ...any)
}) (ctrl.Result, error) {
	expectedExecID := ExecutionID(string(ae.UID), ae.Generation, attempt)
	if ae.Status.JobUID != "" && ae.Status.JobUID != string(job.UID) {
		ae.Status.Evidence = nil
		ae.Status.ResultSummary = nil
		finalizeTerminal(ae, apiv1alpha1.PhaseInconclusive, apiv1alpha1.DecisionInconclusive,
			apiv1alpha1.ReasonMissingEvidence, "owned execution Job identity changed after observation; refusing to adopt replacement workload")
		if err := r.updateStatus(ctx, ae, origStatus); err != nil {
			return ctrl.Result{}, err
		}
		recordTerminal(ae)
		return ctrl.Result{}, nil
	}
	if job.UID == "" || job.Name != ExecutionJobName(string(ae.UID), ae.Generation, attempt) {
		return ctrl.Result{}, errors.New("owned execution Job lacks a valid immutable identity")
	}
	ae.Status.Attempt = attempt
	ae.Status.ExecutionID = expectedExecID
	ae.Status.JobName = job.Name
	ae.Status.JobUID = string(job.UID)

	if complete := jobCondition(job, batchv1.JobComplete); complete != nil && complete.Status == corev1.ConditionTrue {
		if ae.Status.Phase != apiv1alpha1.PhaseVerifying {
			ae.Status.Phase = apiv1alpha1.PhaseVerifying
			ae.Status.ReasonCode = apiv1alpha1.ReasonVerificationInProgress
			ae.Status.Message = "workload completed; independent verification in progress"
			setProgressConditions(ae)
			if err := r.updateStatus(ctx, ae, origStatus); err != nil {
				return ctrl.Result{}, err
			}
			log.Info("execution job completed; entering verification", "job", job.Name, "attempt", attempt)
			return ctrl.Result{Requeue: true}, nil
		}
		return r.verifyCompletedJob(ctx, ae, plan, job, origStatus, attempt, log)
	}

	if failed := jobCondition(job, batchv1.JobFailed); failed != nil && failed.Status == corev1.ConditionTrue {
		return r.handleFailedJob(ctx, ae, plan, job, origStatus, attempt, log)
	}

	if ae.Status.StartTime == nil {
		if job.Status.StartTime != nil {
			start := job.Status.StartTime.DeepCopy()
			ae.Status.StartTime = start
		} else {
			now := metav1.Now()
			ae.Status.StartTime = &now
		}
	}
	changed := ae.Status.Phase != apiv1alpha1.PhaseRunning ||
		ae.Status.ReasonCode != apiv1alpha1.ReasonExecutionRunning ||
		ae.Status.Message != "evaluation workload running"
	if changed {
		ae.Status.Phase = apiv1alpha1.PhaseRunning
		ae.Status.ReasonCode = apiv1alpha1.ReasonExecutionRunning
		ae.Status.Message = "evaluation workload running"
		setProgressConditions(ae)
	}
	if err := r.updateStatus(ctx, ae, origStatus); err != nil {
		return ctrl.Result{}, err
	}
	if changed {
		log.Info("execution job running", "job", job.Name, "attempt", attempt)
	}
	return ctrl.Result{RequeueAfter: 2 * time.Second}, nil
}

func (r *Reconciler) handleFailedJob(ctx context.Context, ae *apiv1alpha1.AgentEvaluation, plan executionPlan, job *batchv1.Job, origStatus *apiv1alpha1.AgentEvaluationStatus, attempt int32, log interface {
	Info(string, ...any)
	Error(error, string, ...any)
}) (ctrl.Result, error) {
	timedOut, err := r.jobTimedOut(ctx, job)
	if err != nil {
		return ctrl.Result{}, err
	}
	if timedOut {
		log.Info("execution workload deadline exceeded", "job", job.Name, "attempt", attempt)
		finalizeTerminal(ae, apiv1alpha1.PhaseInconclusive, apiv1alpha1.DecisionInconclusive,
			apiv1alpha1.ReasonExecutionTimeout, "workload exceeded the configured execution deadline")
		if err := r.updateStatus(ctx, ae, origStatus); err != nil {
			return ctrl.Result{}, err
		}
		metrics.IncTimeout()
		recordTerminal(ae)
		_ = r.refreshGauges(ctx, ae.Namespace)
		return ctrl.Result{}, nil
	}

	if attempt <= plan.maxRetries {
		next := attempt + 1
		// Persist the incremented attempt before deleting the failed Job so an
		// interruption cannot lose accounting and re-run the same attempt.
		ae.Status.Attempt = next
		ae.Status.Phase = apiv1alpha1.PhasePending
		ae.Status.Decision = ""
		ae.Status.ReasonCode = apiv1alpha1.ReasonRetryPending
		ae.Status.Message = fmt.Sprintf("attempt %d failed; scheduling attempt %d of %d", attempt, next, plan.maxRetries+1)
		ae.Status.ExecutionID = ""
		ae.Status.JobName = ""
		ae.Status.JobUID = ""
		ae.Status.Evidence = nil
		ae.Status.ResultSummary = nil
		ae.Status.CompletionTime = nil
		setProgressConditions(ae)
		if err := r.updateStatus(ctx, ae, origStatus); err != nil {
			return ctrl.Result{}, err
		}
		metrics.IncRetry()
		if err := r.deleteJob(ctx, job, "superseded failed execution attempt"); err != nil {
			return ctrl.Result{}, err
		}
		log.Info("scheduling bounded execution retry", "failedAttempt", attempt, "nextAttempt", next, "maxRetries", plan.maxRetries)
		return ctrl.Result{Requeue: true}, nil
	}

	log.Info("execution worker failed after bounded attempts", "job", job.Name, "attempt", attempt)
	finalizeTerminal(ae, apiv1alpha1.PhaseInconclusive, apiv1alpha1.DecisionInconclusive,
		apiv1alpha1.ReasonWorkerFailed,
		fmt.Sprintf("worker execution failed on attempt %d after %d allowed attempt(s)", attempt, attempt))
	if err := r.updateStatus(ctx, ae, origStatus); err != nil {
		return ctrl.Result{}, err
	}
	recordTerminal(ae)
	_ = r.refreshGauges(ctx, ae.Namespace)
	return ctrl.Result{}, nil
}

func (r *Reconciler) verifyCompletedJob(ctx context.Context, ae *apiv1alpha1.AgentEvaluation, plan executionPlan, job *batchv1.Job, origStatus *apiv1alpha1.AgentEvaluationStatus, attempt int32, log interface {
	Info(string, ...any)
}) (ctrl.Result, error) {
	fail := func(reason, message string) (ctrl.Result, error) {
		log.Info("evaluation verification failed closed", "reason", reason, "message", message)
		finalizeTerminal(ae, apiv1alpha1.PhaseInconclusive, apiv1alpha1.DecisionInconclusive, reason, message)
		if err := r.updateStatus(ctx, ae, origStatus); err != nil {
			return ctrl.Result{}, err
		}
		recordTerminal(ae)
		_ = r.refreshGauges(ctx, ae.Namespace)
		return ctrl.Result{}, nil
	}

	if r.evaluationDeadlineExceeded(ae, plan) {
		if err := r.deleteJob(ctx, job, "evaluation lifecycle deadline exceeded during verification"); err != nil {
			return ctrl.Result{}, err
		}
		return fail(apiv1alpha1.ReasonEvaluationDeadlineExceeded, "evaluation lifecycle deadline exceeded before verification completed")
	}
	pods, err := r.podsForJob(ctx, job)
	if err != nil {
		return ctrl.Result{}, err
	}
	if len(pods) == 0 {
		return fail(apiv1alpha1.ReasonMissingEvidence, "completed workload has no observable Pod evidence")
	}
	if len(pods) > 1 {
		return fail(apiv1alpha1.ReasonConflictingEvidence, "completed workload has multiple Pods; refusing ambiguous evidence")
	}
	pod := pods[0]

	var terminated *corev1.ContainerStateTerminated
	var imageID string
	var observedImage string
	for i := range pod.Status.ContainerStatuses {
		cs := &pod.Status.ContainerStatuses[i]
		if cs.Name == WorkerContainer {
			terminated = cs.State.Terminated
			imageID = cs.ImageID
			break
		}
	}
	for i := range pod.Spec.Containers {
		if pod.Spec.Containers[i].Name == WorkerContainer {
			observedImage = pod.Spec.Containers[i].Image
			break
		}
	}
	if terminated == nil {
		return fail(apiv1alpha1.ReasonMissingEvidence, "worker container termination status is unavailable")
	}
	if terminated.ExitCode != 0 {
		return fail(apiv1alpha1.ReasonWorkerFailed, fmt.Sprintf("completed workload container exited with code %d", terminated.ExitCode))
	}

	workerResult, err := evidence.ParseWorkerResult(terminated.Message)
	if err != nil {
		switch {
		case errors.Is(err, evidence.ErrMissingEvidence):
			return fail(apiv1alpha1.ReasonMissingEvidence, "worker exited without producing required evidence")
		case errors.Is(err, evidence.ErrEvidenceTooLarge):
			return fail(apiv1alpha1.ReasonEvidenceTooLarge, "worker evidence exceeds the bounded termination-message limit")
		default:
			return fail(apiv1alpha1.ReasonMalformedEvidence, "worker evidence is malformed or truncated")
		}
	}
	duration, err := workerResult.ValidateBasic()
	if err != nil {
		return fail(apiv1alpha1.ReasonMalformedEvidence, "worker evidence timestamps or fields are invalid")
	}

	expectedExecID := ExecutionID(string(ae.UID), ae.Generation, attempt)
	if workerResult.Candidate.ID != plan.candidateID ||
		workerResult.Candidate.FixtureVersion != plan.fixtureVersion ||
		workerResult.Suite.Name != plan.suiteName ||
		workerResult.Suite.Digest != plan.suiteDigest ||
		workerResult.PolicyDigest != plan.policyDigest ||
		workerResult.EvaluationUID != string(ae.UID) ||
		workerResult.EvaluationGeneration != ae.Generation ||
		workerResult.Attempt != attempt ||
		workerResult.ExecutionID != expectedExecID {
		return fail(apiv1alpha1.ReasonEvidenceIdentityMismatch,
			"worker evidence does not match the requested candidate, suite, policy or execution identity")
	}
	imageID = normalizeObservedImageID(imageID)
	if imageID == "" || observedImage != r.Config.WorkerImage {
		return fail(apiv1alpha1.ReasonEvidenceIdentityMismatch,
			"observed worker container image identity does not match the allowlisted execution image")
	}

	report, verifyErr := verifier.Verify(workerResult.Scenarios, plan.suiteDef)
	decision := policy.Decide(plan.policy, report, duration, verifyErr)

	candidateIdentity := apiv1alpha1.CandidateIdentity{
		ID:                  plan.candidateID,
		FixtureVersion:      plan.fixtureVersion,
		ConfigurationDigest: plan.candidateDigest,
		Image:               r.Config.WorkerImage,
		ImageID:             imageID,
	}
	suiteIdentity := apiv1alpha1.SuiteIdentity{
		Name:    plan.suiteName,
		Version: plan.suiteVersion,
		Digest:  plan.suiteDigest,
	}
	ev := &apiv1alpha1.EvaluationEvidence{
		SchemaVersion:        apiv1alpha1.EvidenceSchemaVersion,
		Candidate:            candidateIdentity,
		Suite:                suiteIdentity,
		Policy:               plan.policy,
		PolicyDigest:         plan.policyDigest,
		EvaluationUID:        string(ae.UID),
		EvaluationGeneration: ae.Generation,
		Attempt:              attempt,
		ExecutionID:          expectedExecID,
		JobUID:               string(job.UID),
		Evaluator: apiv1alpha1.EvaluatorIdentity{
			Name:    "evalgate-worker",
			Version: r.Config.EvaluatorVersion,
			Image:   r.Config.WorkerImage,
			ImageID: imageID,
		},
		Environment: apiv1alpha1.EnvironmentIdentity{
			KubernetesVersion: r.Config.KubernetesVersion,
			ControllerVersion: r.Config.ControllerVersion,
			WorkerImage:       r.Config.WorkerImage,
			WorkerImageID:     imageID,
		},
		StartedAt:   workerResult.StartedAt,
		CompletedAt: workerResult.CompletedAt,
		Scenarios:   workerResult.Scenarios,
	}
	var storedEvidence *apiv1alpha1.EvaluationEvidence
	if verifyErr == nil {
		if err := evidence.SetEvidenceDigest(ev); err == nil && evidence.ValidateEnvelope(ev) == nil {
			storedEvidence = ev
		} else {
			decision = policy.Decide(plan.policy, report, duration, fmt.Errorf("%w: evidence envelope failed validation", evidence.ErrInvalidEvidence))
		}
	}

	ae.Status.Candidate = &candidateIdentity
	ae.Status.Suite = &suiteIdentity
	ae.Status.PolicyDigest = plan.policyDigest
	ae.Status.Evidence = storedEvidence
	if verifyErr == nil && storedEvidence != nil {
		ae.Status.ResultSummary = &apiv1alpha1.ResultSummary{
			ScenariosTotal:     report.ScenariosTotal,
			ScenariosPassed:    report.ScenariosPassed,
			PassRate:           report.PassRate(),
			ToolCalls:          report.ToolCalls,
			DurationMillis:     duration.Milliseconds(),
			FailedScenarios:    report.FailedScenarios,
			CriticalViolations: report.CriticalViolations,
		}
	} else {
		ae.Status.ResultSummary = nil
	}
	finalizeTerminal(ae, decision.Phase, decision.Decision, decision.ReasonCode, decision.Message)
	if err := r.updateStatus(ctx, ae, origStatus); err != nil {
		return ctrl.Result{}, err
	}
	recordTerminal(ae)
	log.Info("evaluation decision recorded",
		"decision", decision.Decision,
		"reason", decision.ReasonCode,
		"attempt", attempt,
		"toolCalls", report.ToolCalls,
		"passRate", report.PassRate(),
		"durationSeconds", duration.Seconds(),
		"evidenceDigest", evidenceDigestOf(storedEvidence),
	)
	_ = r.refreshGauges(ctx, ae.Namespace)
	return ctrl.Result{}, nil
}

func evidenceDigestOf(ev *apiv1alpha1.EvaluationEvidence) string {
	if ev == nil {
		return ""
	}
	return ev.Digest
}

func (r *Reconciler) jobTimedOut(ctx context.Context, job *batchv1.Job) (bool, error) {
	if failed := jobCondition(job, batchv1.JobFailed); failed != nil && failed.Reason == "DeadlineExceeded" {
		return true, nil
	}
	pods, err := r.podsForJob(ctx, job)
	if err != nil {
		return false, err
	}
	for i := range pods {
		pod := &pods[i]
		if pod.Status.Reason == "DeadlineExceeded" {
			return true, nil
		}
		for _, cs := range pod.Status.ContainerStatuses {
			if cs.State.Terminated != nil && cs.State.Terminated.Reason == "DeadlineExceeded" {
				return true, nil
			}
		}
	}
	return false, nil
}

func (r *Reconciler) podsForJob(ctx context.Context, job *batchv1.Job) ([]corev1.Pod, error) {
	var pods corev1.PodList
	if err := r.reader().List(ctx, &pods, client.InNamespace(job.Namespace),
		client.MatchingLabels{"job-name": job.Name}); err != nil {
		return nil, err
	}
	owned := make([]corev1.Pod, 0, len(pods.Items))
	for i := range pods.Items {
		if ownedByJob(&pods.Items[i], job) {
			owned = append(owned, pods.Items[i])
		}
	}
	return owned, nil
}

func (r *Reconciler) countActiveJobs(ctx context.Context, namespace string) (int, error) {
	var jobs batchv1.JobList
	if err := r.reader().List(ctx, &jobs, client.InNamespace(namespace),
		client.MatchingLabels{LabelComponent: ComponentExecution}); err != nil {
		return 0, err
	}
	active := 0
	for i := range jobs.Items {
		if hasEvaluationControllerOwner(&jobs.Items[i]) && !jobTerminal(&jobs.Items[i]) {
			active++
		}
	}
	return active, nil
}

func (r *Reconciler) refreshGauges(ctx context.Context, namespace string) error {
	active, err := r.countActiveJobs(ctx, namespace)
	if err != nil {
		return err
	}
	metrics.SetActiveEvaluations(float64(active))
	var list apiv1alpha1.AgentEvaluationList
	if err := r.reader().List(ctx, &list, client.InNamespace(namespace)); err != nil {
		return err
	}
	queued := 0
	for i := range list.Items {
		if list.Items[i].Status.Phase == apiv1alpha1.PhaseQueued {
			queued++
		}
	}
	metrics.SetQueueDepth(float64(queued))
	return nil
}

func (r *Reconciler) updateStatus(ctx context.Context, ae *apiv1alpha1.AgentEvaluation, orig *apiv1alpha1.AgentEvaluationStatus) error {
	if orig != nil && reflect.DeepEqual(*orig, ae.Status) {
		return nil
	}
	return r.Status().Update(ctx, ae)
}

func jobCondition(job *batchv1.Job, conditionType batchv1.JobConditionType) *batchv1.JobCondition {
	for i := range job.Status.Conditions {
		if job.Status.Conditions[i].Type == conditionType {
			return &job.Status.Conditions[i]
		}
	}
	return nil
}

func jobTerminal(job *batchv1.Job) bool {
	if job.DeletionTimestamp != nil || job.Status.CompletionTime != nil {
		return true
	}
	if c := jobCondition(job, batchv1.JobComplete); c != nil && c.Status == corev1.ConditionTrue {
		return true
	}
	if c := jobCondition(job, batchv1.JobFailed); c != nil && c.Status == corev1.ConditionTrue {
		return true
	}
	return false
}

func isTerminal(phase string) bool {
	switch phase {
	case apiv1alpha1.PhaseAccepted, apiv1alpha1.PhaseRejected, apiv1alpha1.PhaseInconclusive, apiv1alpha1.PhaseCancelled:
		return true
	default:
		return false
	}
}

func finalizeTerminal(ae *apiv1alpha1.AgentEvaluation, phase, decision, reason, message string) {
	now := metav1.Now()
	ae.Status.Phase = phase
	ae.Status.Decision = decision
	ae.Status.ReasonCode = reason
	ae.Status.Message = message
	ae.Status.CompletionTime = &now
	setProgressConditions(ae)
}

func setProgressConditions(ae *apiv1alpha1.AgentEvaluation) {
	terminal := isTerminal(ae.Status.Phase)
	progressing := metav1.ConditionFalse
	if !terminal {
		progressing = metav1.ConditionTrue
	}
	ready := metav1.ConditionFalse
	if ae.Status.Phase == apiv1alpha1.PhaseAccepted {
		ready = metav1.ConditionTrue
	}
	reason := ae.Status.ReasonCode
	if strings.TrimSpace(reason) == "" {
		reason = ae.Status.Phase
	}
	if strings.TrimSpace(reason) == "" {
		reason = "Reconciling"
	}
	meta.SetStatusCondition(&ae.Status.Conditions, metav1.Condition{
		Type:               ConditionProgressing,
		Status:             progressing,
		ObservedGeneration: ae.Generation,
		Reason:             reason,
		Message:            ae.Status.Message,
	})
	meta.SetStatusCondition(&ae.Status.Conditions, metav1.Condition{
		Type:               ConditionReady,
		Status:             ready,
		ObservedGeneration: ae.Generation,
		Reason:             reason,
		Message:            ae.Status.Message,
	})
}

func recordTerminal(ae *apiv1alpha1.AgentEvaluation) {
	metrics.RecordDecision(ae.Status.Phase)
	start := ae.CreationTimestamp.Time
	if ae.Status.StartTime != nil {
		start = ae.Status.StartTime.Time
	}
	if !start.IsZero() {
		metrics.ObserveDuration(time.Since(start).Seconds())
	}
}

func parseInt64Label(labels map[string]string, key string) (int64, bool) {
	raw, ok := labels[key]
	if !ok {
		return 0, false
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func parseInt32Label(labels map[string]string, key string) (int32, bool) {
	v, ok := parseInt64Label(labels, key)
	if !ok {
		return 0, false
	}
	return int32(v), true
}

var imageDigestPattern = regexp.MustCompile(`sha256:[0-9a-f]{64}`)

// normalizeObservedImageID extracts the immutable digest from CRI image IDs,
// which may be prefixed with a repository reference or runtime scheme.
func normalizeObservedImageID(raw string) string {
	matches := imageDigestPattern.FindAllString(raw, -1)
	if len(matches) == 0 {
		return ""
	}
	return matches[len(matches)-1]
}
