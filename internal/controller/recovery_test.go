package controller

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	apiv1alpha1 "evalgate.northlift.dev/api/v1alpha1"
	"evalgate.northlift.dev/internal/suite"
)

type memoryClient struct {
	client.Client
	ae              apiv1alpha1.AgentEvaluation
	jobs            []batchv1.Job
	pods            []corev1.Pod
	failDelete      int
	lastDeleteUID   string
	lastDeleteCount int
}

func (m *memoryClient) Get(_ context.Context, key client.ObjectKey, obj client.Object, _ ...client.GetOption) error {
	switch target := obj.(type) {
	case *apiv1alpha1.AgentEvaluation:
		if key.Name != m.ae.Name || key.Namespace != m.ae.Namespace {
			return apierrors.NewNotFound(apiv1alpha1.GroupVersion.WithResource("agentevaluations").GroupResource(), key.Name)
		}
		m.ae.DeepCopyInto(target)
		return nil
	case *batchv1.Job:
		for i := range m.jobs {
			if m.jobs[i].Name == key.Name && m.jobs[i].Namespace == key.Namespace {
				m.jobs[i].DeepCopyInto(target)
				return nil
			}
		}
		return apierrors.NewNotFound(batchv1.Resource("jobs"), key.Name)
	default:
		return apierrors.NewBadRequest("unsupported Get object")
	}
}

func (m *memoryClient) List(_ context.Context, list client.ObjectList, _ ...client.ListOption) error {
	switch target := list.(type) {
	case *batchv1.JobList:
		target.Items = nil
		for i := range m.jobs {
			target.Items = append(target.Items, *m.jobs[i].DeepCopy())
		}
		return nil
	case *apiv1alpha1.AgentEvaluationList:
		target.Items = []apiv1alpha1.AgentEvaluation{*m.ae.DeepCopy()}
		return nil
	case *corev1.PodList:
		target.Items = nil
		for i := range m.pods {
			target.Items = append(target.Items, *m.pods[i].DeepCopy())
		}
		return nil
	default:
		return apierrors.NewBadRequest("unsupported List object")
	}
}

func (m *memoryClient) Create(_ context.Context, obj client.Object, _ ...client.CreateOption) error {
	if job, ok := obj.(*batchv1.Job); ok {
		job.UID = types.UID("created-job-uid")
		m.jobs = append(m.jobs, *job.DeepCopy())
		return nil
	}
	return apierrors.NewBadRequest("unexpected Create")
}

func (m *memoryClient) Delete(_ context.Context, obj client.Object, opts ...client.DeleteOption) error {
	job, ok := obj.(*batchv1.Job)
	if !ok {
		return apierrors.NewBadRequest("unexpected Delete")
	}
	options := &client.DeleteOptions{}
	for _, opt := range opts {
		opt.ApplyToDelete(options)
	}
	m.lastDeleteCount++
	if options.Preconditions != nil && options.Preconditions.UID != nil {
		m.lastDeleteUID = string(*options.Preconditions.UID)
	}
	if m.failDelete > 0 {
		m.failDelete--
		return errors.New("transient delete interruption")
	}
	for i := range m.jobs {
		if m.jobs[i].Name == job.Name && m.jobs[i].Namespace == job.Namespace {
			m.jobs = append(m.jobs[:i], m.jobs[i+1:]...)
			return nil
		}
	}
	return apierrors.NewNotFound(batchv1.Resource("jobs"), job.Name)
}

func (m *memoryClient) Status() client.StatusWriter { return &memoryStatus{client: m} }

type memoryStatus struct {
	client.StatusWriter
	client *memoryClient
}

func (s *memoryStatus) Update(_ context.Context, obj client.Object, _ ...client.SubResourceUpdateOption) error {
	ae, ok := obj.(*apiv1alpha1.AgentEvaluation)
	if !ok {
		return apierrors.NewBadRequest("unexpected status update")
	}
	ae.DeepCopyInto(&s.client.ae)
	return nil
}

func validEvaluation() *apiv1alpha1.AgentEvaluation {
	ae := testEvaluation()
	ae.Spec = apiv1alpha1.AgentEvaluationSpec{
		Candidate: apiv1alpha1.CandidateSpec{ID: "known-good"},
		Suite:     apiv1alpha1.SuiteSpec{Name: suite.Name, Digest: suite.Digest()},
		Execution: apiv1alpha1.ExecutionSpec{MaxRetries: 2},
	}
	return ae
}

func TestMissingRecordedRunningJobFailsClosedInsteadOfReexecuting(t *testing.T) {
	ae := validEvaluation()
	start := metav1.Now()
	ae.Status = apiv1alpha1.AgentEvaluationStatus{
		ObservedGeneration: ae.Generation,
		Phase:              apiv1alpha1.PhaseRunning,
		ReasonCode:         apiv1alpha1.ReasonExecutionRunning,
		Attempt:            1,
		ExecutionID:        ExecutionID(string(ae.UID), ae.Generation, 1),
		JobName:            ExecutionJobName(string(ae.UID), ae.Generation, 1),
		JobUID:             "missing-job-uid",
		StartTime:          &start,
	}
	c := &memoryClient{ae: *ae.DeepCopy()}
	r := &Reconciler{Client: c, Config: Config{
		WorkerImage: "evalgate-worker:test", WorkerServiceAccount: "evalgate-worker",
		MaxConcurrentEvaluations: 1, JobRetentionSeconds: 15, EvaluatorVersion: "0.1.3",
		KubernetesVersion: "v1.37.0", ControllerVersion: "0.1.3",
	}}
	req := ctrl.Request{NamespacedName: types.NamespacedName{Namespace: ae.Namespace, Name: ae.Name}}
	if _, err := r.Reconcile(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	got := c.ae
	if got.Status.Phase != apiv1alpha1.PhaseInconclusive || got.Status.ReasonCode != apiv1alpha1.ReasonMissingEvidence {
		t.Fatalf("missing recorded Job must fail closed as Inconclusive/MissingEvidence, got %s/%s", got.Status.Phase, got.Status.ReasonCode)
	}
	if got.Status.Evidence != nil || got.Status.ResultSummary != nil {
		t.Fatal("missing recorded Job must not produce or retain evidence/summary")
	}
	if len(c.jobs) != 0 {
		t.Fatalf("missing Job must not be silently recreated: %+v", c.jobs)
	}
	if got.Status.CompletionTime == nil {
		t.Fatal("terminal missing-evidence status lacks completion timestamp")
	}
}

func TestFailedRetryPersistsIncrementedAttemptBeforeDeletingJob(t *testing.T) {
	ae := validEvaluation()
	start := metav1.Now()
	execID := ExecutionID(string(ae.UID), ae.Generation, 1)
	jobName := ExecutionJobName(string(ae.UID), ae.Generation, 1)
	ae.Status = apiv1alpha1.AgentEvaluationStatus{
		ObservedGeneration: ae.Generation,
		Phase:              apiv1alpha1.PhaseRunning,
		ReasonCode:         apiv1alpha1.ReasonExecutionRunning,
		Attempt:            1,
		ExecutionID:        execID,
		JobName:            jobName,
		JobUID:             "job-uid-1",
		StartTime:          &start,
	}
	plan, failure := (&Reconciler{Config: Config{WorkerImage: "evalgate-worker:test"}}).resolvePlan(ae)
	if failure != nil {
		t.Fatal(failure.message)
	}
	job := BuildJob(JobParameters{
		Evaluation: ae, CandidateID: plan.candidateID, FixtureVersion: plan.fixtureVersion,
		SuiteName: plan.suiteName, SuiteDigest: plan.suiteDigest, PolicyDigest: plan.policyDigest,
		Policy: plan.policy, Attempt: 1, ExecutionID: execID, WorkerImage: "evalgate-worker:test",
		WorkerSA: "evalgate-worker", RetentionSecond: 15,
	})
	job.UID = types.UID("job-uid-1")
	job.Status.Conditions = []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue, Reason: "BackoffLimitExceeded"}}
	c := &memoryClient{ae: *ae.DeepCopy(), jobs: []batchv1.Job{*job.DeepCopy()}}
	r := &Reconciler{Client: c, Config: Config{
		WorkerImage: "evalgate-worker:test", WorkerServiceAccount: "evalgate-worker",
		MaxConcurrentEvaluations: 1, JobRetentionSeconds: 15, EvaluatorVersion: "0.1.3",
		KubernetesVersion: "v1.37.0", ControllerVersion: "0.1.3",
	}}
	req := ctrl.Request{NamespacedName: types.NamespacedName{Namespace: ae.Namespace, Name: ae.Name}}
	result, err := r.Reconcile(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Requeue {
		t.Fatalf("expected retry requeue, got %+v", result)
	}
	got := c.ae
	if got.Status.Attempt != 2 || got.Status.Phase != apiv1alpha1.PhasePending || got.Status.ReasonCode != apiv1alpha1.ReasonRetryPending {
		t.Fatalf("failed attempt must persist incremented attempt before retry, got attempt=%d %s/%s", got.Status.Attempt, got.Status.Phase, got.Status.ReasonCode)
	}
	if len(c.jobs) != 0 {
		t.Fatalf("failed Job should have been deleted after durable attempt accounting: %+v", c.jobs)
	}
}

func TestWholeLifecycleDeadlineFinalizesAndCleansOwnedJobs(t *testing.T) {
	ae := validEvaluation()
	ae.CreationTimestamp = metav1.NewTime(time.Now().Add(-10 * time.Second))
	ae.Spec.Execution.DeadlineSeconds = 1
	ae.Status = apiv1alpha1.AgentEvaluationStatus{ObservedGeneration: ae.Generation, Phase: apiv1alpha1.PhaseQueued, ReasonCode: apiv1alpha1.ReasonCapacityReached}
	c := &memoryClient{ae: *ae.DeepCopy()}
	r := &Reconciler{Client: c, Config: Config{
		WorkerImage: "evalgate-worker:test", WorkerServiceAccount: "evalgate-worker",
		MaxConcurrentEvaluations: 1, JobRetentionSeconds: 15, EvaluatorVersion: "0.1.3",
		KubernetesVersion: "v1.37.0", ControllerVersion: "0.1.3",
	}}
	req := ctrl.Request{NamespacedName: types.NamespacedName{Namespace: ae.Namespace, Name: ae.Name}}
	if _, err := r.Reconcile(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	got := c.ae
	if got.Status.Phase != apiv1alpha1.PhaseInconclusive || got.Status.ReasonCode != apiv1alpha1.ReasonEvaluationDeadlineExceeded {
		t.Fatalf("whole-lifecycle deadline must finalize Inconclusive/EvaluationDeadlineExceeded, got %s/%s", got.Status.Phase, got.Status.ReasonCode)
	}
	if got.Status.Evidence != nil || got.Status.ResultSummary != nil {
		t.Fatal("lifecycle deadline must not store evidence or summary")
	}
}

func TestOwnershipHelpersRequireControllerUID(t *testing.T) {
	ae := testEvaluation()
	controller := true
	job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{
		Name: "owned-job", Namespace: ae.Namespace, UID: types.UID("job-uid"),
		OwnerReferences: []metav1.OwnerReference{{
			APIVersion: apiv1alpha1.GroupVersion.String(), Kind: "AgentEvaluation",
			Name: ae.Name, UID: ae.UID, Controller: &controller,
		}},
	}}
	if !ownedByEvaluation(job, ae) || !hasEvaluationControllerOwner(job) {
		t.Fatal("matching controller owner reference must be recognized")
	}
	foreign := job.DeepCopy()
	foreign.OwnerReferences[0].UID = types.UID("different-uid")
	if ownedByEvaluation(foreign, ae) {
		t.Fatal("mismatched owner UID must not be recognized as owned")
	}
	noController := job.DeepCopy()
	falseValue := false
	noController.OwnerReferences[0].Controller = &falseValue
	if ownedByEvaluation(noController, ae) || hasEvaluationControllerOwner(noController) {
		t.Fatal("non-controller owner reference must not be recognized as owned")
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
		Name: "pod", Namespace: ae.Namespace,
		OwnerReferences: []metav1.OwnerReference{{
			APIVersion: "batch/v1", Kind: "Job", Name: job.Name, UID: job.UID, Controller: &controller,
		}},
	}}
	if !ownedByJob(pod, job) {
		t.Fatal("pod owned by matching Job UID must be recognized")
	}
	foreignPod := pod.DeepCopy()
	foreignPod.OwnerReferences[0].UID = types.UID("other-job")
	if ownedByJob(foreignPod, job) {
		t.Fatal("pod owned by another Job must not be trusted")
	}
}

func TestNormalizeObservedImageID(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	for _, raw := range []string{digest, "docker://" + digest, "docker.io/library/import-2026-12-19@" + digest, "docker-pullable://repo@sha256:" + strings.Repeat("0", 64) + "@" + digest} {
		if got := normalizeObservedImageID(raw); got != digest {
			t.Fatalf("normalizeObservedImageID(%q)=%q want %q", raw, got, digest)
		}
	}
	if got := normalizeObservedImageID("not-a-digest"); got != "" {
		t.Fatalf("invalid image ID should normalize empty, got %q", got)
	}
}

func TestDeleteInterruptionDuringRetryDoesNotDoubleIncrementAttempt(t *testing.T) {
	ae := validEvaluation()
	start := metav1.Now()
	execID := ExecutionID(string(ae.UID), ae.Generation, 1)
	jobName := ExecutionJobName(string(ae.UID), ae.Generation, 1)
	ae.Status = apiv1alpha1.AgentEvaluationStatus{
		ObservedGeneration: ae.Generation, Phase: apiv1alpha1.PhaseRunning,
		ReasonCode: apiv1alpha1.ReasonExecutionRunning, Attempt: 1,
		ExecutionID: execID, JobName: jobName, JobUID: "job-uid-1", StartTime: &start,
	}
	plan, failure := (&Reconciler{Config: Config{WorkerImage: "evalgate-worker:test"}}).resolvePlan(ae)
	if failure != nil {
		t.Fatal(failure.message)
	}
	job := BuildJob(JobParameters{
		Evaluation: ae, CandidateID: plan.candidateID, FixtureVersion: plan.fixtureVersion,
		SuiteName: plan.suiteName, SuiteDigest: plan.suiteDigest, PolicyDigest: plan.policyDigest,
		Policy: plan.policy, Attempt: 1, ExecutionID: execID, WorkerImage: "evalgate-worker:test",
		WorkerSA: "evalgate-worker", RetentionSecond: 15,
	})
	job.UID = types.UID("job-uid-1")
	job.Status.Conditions = []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue, Reason: "BackoffLimitExceeded"}}
	c := &memoryClient{ae: *ae.DeepCopy(), jobs: []batchv1.Job{*job.DeepCopy()}, failDelete: 1}
	cfg := Config{WorkerImage: "evalgate-worker:test", WorkerServiceAccount: "evalgate-worker",
		MaxConcurrentEvaluations: 1, JobRetentionSeconds: 15, EvaluatorVersion: "0.1.3",
		KubernetesVersion: "v1.37.0", ControllerVersion: "0.1.3"}
	req := ctrl.Request{NamespacedName: types.NamespacedName{Namespace: ae.Namespace, Name: ae.Name}}
	// First reconcile persists attempt 2 and is interrupted while deleting job 1.
	if _, err := (&Reconciler{Client: c, Config: cfg}).Reconcile(context.Background(), req); err == nil {
		t.Fatal("expected injected delete interruption to surface")
	}
	if c.ae.Status.Attempt != 2 || c.ae.Status.Phase != apiv1alpha1.PhasePending || len(c.jobs) != 1 {
		t.Fatalf("interrupted retry must preserve durable attempt 2 and old job for cleanup: %+v jobs=%d", c.ae.Status, len(c.jobs))
	}
	// A restarted reconciler cleans the stale new-attempt mismatch and creates attempt 2 once.
	if _, err := (&Reconciler{Client: c, Config: cfg}).Reconcile(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if c.ae.Status.Attempt != 2 || c.ae.Status.Phase != apiv1alpha1.PhaseRunning || len(c.jobs) != 1 {
		t.Fatalf("restart must not double-increment retries: %+v jobs=%d", c.ae.Status, len(c.jobs))
	}
	if got := c.jobs[0].Labels[LabelAttempt]; got != "2" {
		t.Fatalf("expected only attempt 2 job after recovery, got label %q", got)
	}
}

func TestCancelDeleteInterruptionRecoversCleanup(t *testing.T) {
	ae := validEvaluation()
	ae.Spec.Cancel = true
	start := metav1.Now()
	execID := ExecutionID(string(ae.UID), ae.Generation, 1)
	jobName := ExecutionJobName(string(ae.UID), ae.Generation, 1)
	ae.Status = apiv1alpha1.AgentEvaluationStatus{
		ObservedGeneration: ae.Generation, Phase: apiv1alpha1.PhaseRunning,
		ReasonCode: apiv1alpha1.ReasonExecutionRunning, Attempt: 1,
		ExecutionID: execID, JobName: jobName, JobUID: "job-uid-1", StartTime: &start,
	}
	controller := true
	ownedJob := batchv1.Job{ObjectMeta: metav1.ObjectMeta{
		Name: jobName, Namespace: ae.Namespace, UID: types.UID("job-uid-1"),
		Labels: map[string]string{LabelGeneration: "1", LabelAttempt: "1"},
		OwnerReferences: []metav1.OwnerReference{{
			APIVersion: apiv1alpha1.GroupVersion.String(), Kind: "AgentEvaluation",
			Name: ae.Name, UID: ae.UID, Controller: &controller,
		}},
	}}
	c := &memoryClient{ae: *ae.DeepCopy(), jobs: []batchv1.Job{*ownedJob.DeepCopy()}, failDelete: 1}
	cfg := Config{WorkerImage: "evalgate-worker:test", WorkerServiceAccount: "evalgate-worker",
		MaxConcurrentEvaluations: 1, JobRetentionSeconds: 15, EvaluatorVersion: "0.1.3",
		KubernetesVersion: "v1.37.0", ControllerVersion: "0.1.3"}
	req := ctrl.Request{NamespacedName: types.NamespacedName{Namespace: ae.Namespace, Name: ae.Name}}
	if _, err := (&Reconciler{Client: c, Config: cfg}).Reconcile(context.Background(), req); err == nil {
		t.Fatal("expected injected delete interruption during cancellation")
	}
	if c.ae.Status.Phase == apiv1alpha1.PhaseCancelled || len(c.jobs) != 1 {
		t.Fatal("interrupted cancellation must not finalize before owned Job cleanup succeeds")
	}
	if _, err := (&Reconciler{Client: c, Config: cfg}).Reconcile(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if c.ae.Status.Phase != apiv1alpha1.PhaseCancelled || c.ae.Status.ReasonCode != apiv1alpha1.ReasonRequestCancelled || len(c.jobs) != 0 {
		t.Fatalf("restarted cancellation must finish cleanup and finalize once: %+v jobs=%d", c.ae.Status, len(c.jobs))
	}
	if c.lastDeleteUID != "job-uid-1" {
		t.Fatalf("cancellation Delete must carry the observed Job UID precondition, got %q", c.lastDeleteUID)
	}
	if c.ae.Status.Evidence != nil || c.ae.Status.ResultSummary != nil {
		t.Fatal("cancelled evaluation must not retain evidence or summary")
	}
}

func TestRecordedExecutionIntentWithoutJobFailsClosed(t *testing.T) {
	ae := validEvaluation()
	ae.Status = apiv1alpha1.AgentEvaluationStatus{
		ObservedGeneration: ae.Generation,
		Phase:              apiv1alpha1.PhasePending,
		ReasonCode:         apiv1alpha1.ReasonExecutionCreated,
		Attempt:            1,
		ExecutionID:        ExecutionID(string(ae.UID), ae.Generation, 1),
		JobName:            ExecutionJobName(string(ae.UID), ae.Generation, 1),
	}
	c := &memoryClient{ae: *ae.DeepCopy()}
	r := &Reconciler{Client: c, Config: Config{
		WorkerImage: "evalgate-worker:test", WorkerServiceAccount: "evalgate-worker",
		MaxConcurrentEvaluations: 1, JobRetentionSeconds: 15, EvaluatorVersion: "0.1.3",
		KubernetesVersion: "v1.37.0", ControllerVersion: "0.1.3",
	}}
	req := ctrl.Request{NamespacedName: types.NamespacedName{Namespace: ae.Namespace, Name: ae.Name}}
	if _, err := r.Reconcile(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if c.ae.Status.Phase != apiv1alpha1.PhaseInconclusive || c.ae.Status.ReasonCode != apiv1alpha1.ReasonMissingEvidence {
		t.Fatalf("durable intent without Job must fail closed, got %s/%s", c.ae.Status.Phase, c.ae.Status.ReasonCode)
	}
	if len(c.jobs) != 0 {
		t.Fatalf("intent without Job must not create a replacement workload: %+v", c.jobs)
	}
}

func TestRecordedJobUIDReplacementIsRejected(t *testing.T) {
	ae := validEvaluation()
	start := metav1.Now()
	jobName := ExecutionJobName(string(ae.UID), ae.Generation, 1)
	ae.Status = apiv1alpha1.AgentEvaluationStatus{
		ObservedGeneration: ae.Generation,
		Phase:              apiv1alpha1.PhaseRunning,
		ReasonCode:         apiv1alpha1.ReasonExecutionRunning,
		Attempt:            1,
		ExecutionID:        ExecutionID(string(ae.UID), ae.Generation, 1),
		JobName:            jobName,
		JobUID:             "recorded-old-uid",
		StartTime:          &start,
	}
	controller := true
	replacement := batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name: jobName, Namespace: ae.Namespace, UID: types.UID("replacement-new-uid"),
			Labels: map[string]string{
				LabelComponent: ComponentExecution, LabelEvaluationUID: string(ae.UID),
				LabelGeneration: "1", LabelAttempt: "1",
			},
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: apiv1alpha1.GroupVersion.String(), Kind: "AgentEvaluation",
				Name: ae.Name, UID: ae.UID, Controller: &controller,
			}},
		},
	}
	c := &memoryClient{ae: *ae.DeepCopy(), jobs: []batchv1.Job{replacement}}
	r := &Reconciler{Client: c, Config: Config{
		WorkerImage: "evalgate-worker:test", WorkerServiceAccount: "evalgate-worker",
		MaxConcurrentEvaluations: 1, JobRetentionSeconds: 15, EvaluatorVersion: "0.1.3",
		KubernetesVersion: "v1.37.0", ControllerVersion: "0.1.3",
	}}
	req := ctrl.Request{NamespacedName: types.NamespacedName{Namespace: ae.Namespace, Name: ae.Name}}
	if _, err := r.Reconcile(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if c.ae.Status.JobUID != "recorded-old-uid" {
		t.Fatalf("controller adopted replacement Job UID %q", c.ae.Status.JobUID)
	}
	if c.ae.Status.Phase != apiv1alpha1.PhaseInconclusive || c.ae.Status.ReasonCode != apiv1alpha1.ReasonMissingEvidence {
		t.Fatalf("replacement Job must fail closed, got %s/%s", c.ae.Status.Phase, c.ae.Status.ReasonCode)
	}
	if c.ae.Status.Evidence != nil {
		t.Fatal("replacement Job must not yield acceptance evidence")
	}
}

func TestBuildJobBoundsActiveDeadlineByRemainingLifecycle(t *testing.T) {
	ae := testEvaluation()
	job := BuildJob(JobParameters{
		Evaluation: ae, CandidateID: "known-good", FixtureVersion: "1",
		SuiteName: "tool-use-regression", SuiteDigest: "sha256:suite", PolicyDigest: "sha256:policy",
		Policy: testPolicy(), Attempt: 1, ExecutionID: ExecutionID(string(ae.UID), ae.Generation, 1),
		WorkerImage: "worker:test", WorkerSA: "evalgate-worker", RetentionSecond: 300,
		LifecycleDeadline: time.Now().Add(8 * time.Second),
	})
	if job.Spec.ActiveDeadlineSeconds == nil {
		t.Fatal("missing active deadline")
	}
	got := *job.Spec.ActiveDeadlineSeconds
	if got < 1 || got > 12 {
		t.Fatalf("job deadline %d did not respect remaining lifecycle budget", got)
	}
}

func TestVerifyFailureDoesNotStoreEvidenceOrSummary(t *testing.T) {
	ae := validEvaluation()
	ae.CreationTimestamp = metav1.Now()
	execID := ExecutionID(string(ae.UID), ae.Generation, 1)
	jobName := ExecutionJobName(string(ae.UID), ae.Generation, 1)
	controller := true
	job := BuildJob(JobParameters{
		Evaluation: ae, CandidateID: "known-good", FixtureVersion: "1",
		SuiteName: suite.Name, SuiteDigest: suite.Digest(), PolicyDigest: "sha256:policy",
		Policy: testPolicy(), Attempt: 1, ExecutionID: execID,
		WorkerImage: "evalgate-worker:test", WorkerSA: "evalgate-worker", RetentionSecond: 15,
	})
	job.UID = types.UID("job-uid-verify")
	job.Status.Conditions = []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}}
	ae.Status = apiv1alpha1.AgentEvaluationStatus{
		ObservedGeneration: ae.Generation, Phase: apiv1alpha1.PhaseVerifying,
		ReasonCode: apiv1alpha1.ReasonVerificationInProgress, Attempt: 1,
		ExecutionID: execID, JobName: jobName, JobUID: string(job.UID),
	}
	plan, failure := (&Reconciler{Config: Config{WorkerImage: "evalgate-worker:test"}}).resolvePlan(ae)
	if failure != nil {
		t.Fatal(failure.message)
	}
	imageID := "sha256:" + strings.Repeat("a", 64)
	now := time.Now().UTC()
	scenarios := make([]map[string]any, 0, 3)
	for _, definition := range plan.suiteDef.Scenarios {
		scenarios = append(scenarios, map[string]any{
			"name": definition.Name, "status": "completed",
			"actions": []map[string]any{{
				"tool": "unexpected_tool", "args": map[string]string{"service": definition.Service}, "outcome": "ok",
			}},
			"finalState": map[string]any{"activeRelease": definition.ExpectedFinalState.ActiveRelease, "rolledBack": definition.ExpectedFinalState.RolledBack},
		})
	}
	message, err := json.Marshal(map[string]any{
		"schemaVersion": "evalgate.worker-result/v1",
		"candidate":     map[string]string{"id": "known-good", "fixtureVersion": "1"},
		"suite":         map[string]string{"name": suite.Name, "digest": suite.Digest()},
		"policyDigest":  plan.policyDigest, "evaluationUid": string(ae.UID),
		"evaluationGeneration": ae.Generation, "attempt": 1, "executionId": execID,
		"startedAt": now.Add(-time.Second).Format(time.RFC3339Nano), "completedAt": now.Format(time.RFC3339Nano),
		"scenarios": scenarios,
	})
	if err != nil {
		t.Fatal(err)
	}
	pod := corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "eval-pod", Namespace: ae.Namespace,
			OwnerReferences: []metav1.OwnerReference{{APIVersion: "batch/v1", Kind: "Job", Name: job.Name, UID: job.UID, Controller: &controller}}},
		Spec:   corev1.PodSpec{Containers: []corev1.Container{{Name: WorkerContainer, Image: "evalgate-worker:test"}}},
		Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: WorkerContainer, ImageID: "docker.io/library/import-2026-12-20@" + imageID, State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 0, Message: string(message)}}}}},
	}
	c := &memoryClient{ae: *ae.DeepCopy(), jobs: []batchv1.Job{*job.DeepCopy()}, pods: []corev1.Pod{pod}}
	r := &Reconciler{Client: c, Config: Config{
		WorkerImage: "evalgate-worker:test", WorkerServiceAccount: "evalgate-worker",
		MaxConcurrentEvaluations: 1, JobRetentionSeconds: 15, EvaluatorVersion: "0.1.3",
		KubernetesVersion: "v1.37.0", ControllerVersion: "0.1.3",
	}}
	req := ctrl.Request{NamespacedName: types.NamespacedName{Namespace: ae.Namespace, Name: ae.Name}}
	if _, err := r.Reconcile(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if c.ae.Status.Phase != apiv1alpha1.PhaseInconclusive {
		t.Fatalf("malformed observation verification failure must be Inconclusive, got %s/%s", c.ae.Status.Phase, c.ae.Status.ReasonCode)
	}
	if c.ae.Status.Evidence != nil || c.ae.Status.ResultSummary != nil {
		t.Fatalf("verification failure must not persist evidence or summary: evidence=%v summary=%v", c.ae.Status.Evidence, c.ae.Status.ResultSummary)
	}
}
