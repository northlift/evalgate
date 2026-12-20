package controller

import (
	"strings"
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	apiv1alpha1 "evalgate.northlift.dev/api/v1alpha1"
)

func testEvaluation() *apiv1alpha1.AgentEvaluation {
	return &apiv1alpha1.AgentEvaluation{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-eval",
			Namespace:  "evalgate-system",
			UID:        types.UID("6f1a2b3c-1111-2222-3333-444455556666"),
			Generation: 1,
		},
	}
}

func testPolicy() apiv1alpha1.PolicySnapshot {
	return apiv1alpha1.PolicySnapshot{
		MinimumPassRate:          0.95,
		MaximumToolCalls:         10,
		MaximumDurationSeconds:   30,
		RejectCriticalViolations: true,
	}
}

func TestExecutionIdentityIsStableAndDNSBounded(t *testing.T) {
	ae := testEvaluation()
	name := ExecutionJobName(string(ae.UID), ae.Generation, 2)
	if name != "eval-6f1a2b3c-g1-a2" {
		t.Fatalf("unexpected deterministic job name %q", name)
	}
	if len(name) > 63 {
		t.Fatalf("job name exceeds DNS label limit: %q", name)
	}
	if got := ExecutionID(string(ae.UID), 1, 2); got != "6f1a2b3c-1111-2222-3333-444455556666-g1-a2" {
		t.Fatalf("unexpected execution identity %q", got)
	}
}

func TestBuildJobEnforcesRestrictedBoundedWorkload(t *testing.T) {
	ae := testEvaluation()
	job := BuildJob(JobParameters{
		Evaluation:      ae,
		CandidateID:     "known-good",
		FixtureVersion:  "1",
		SuiteName:       "tool-use-regression",
		SuiteDigest:     "sha256:suite",
		PolicyDigest:    "sha256:policy",
		Policy:          testPolicy(),
		Attempt:         1,
		ExecutionID:     ExecutionID(string(ae.UID), ae.Generation, 1),
		WorkerImage:     "worker:test",
		WorkerSA:        "evalgate-worker",
		RetentionSecond: 300,
	})

	if job.Namespace != "evalgate-system" || job.Labels[LabelEvaluationUID] != string(ae.UID) {
		t.Fatal("job must be bound to the originating evaluation identity and namespace")
	}
	if job.Labels[LabelComponent] != ComponentExecution || job.Labels[LabelGeneration] != "1" || job.Labels[LabelAttempt] != "1" {
		t.Fatalf("missing bounded ownership labels: %+v", job.Labels)
	}
	if len(job.OwnerReferences) != 1 || job.OwnerReferences[0].UID != ae.UID || job.OwnerReferences[0].Controller == nil || !*job.OwnerReferences[0].Controller {
		t.Fatal("job must be controller-owned by its AgentEvaluation")
	}
	if job.Spec.BackoffLimit == nil || *job.Spec.BackoffLimit != 0 {
		t.Fatal("Kubernetes Job internal retries must be disabled so controller bounds attempts")
	}
	if job.Spec.ActiveDeadlineSeconds == nil || *job.Spec.ActiveDeadlineSeconds != 32 {
		t.Fatalf("unexpected active deadline: %v", job.Spec.ActiveDeadlineSeconds)
	}
	if job.Spec.TTLSecondsAfterFinished == nil || *job.Spec.TTLSecondsAfterFinished != 300 {
		t.Fatal("completed jobs must have a bounded retention TTL")
	}
	if job.Spec.Template.Spec.RestartPolicy != corev1.RestartPolicyNever {
		t.Fatal("worker pod must never restart in place")
	}
	if job.Spec.Template.Spec.TerminationGracePeriodSeconds == nil || *job.Spec.Template.Spec.TerminationGracePeriodSeconds > 5 {
		t.Fatal("worker pod must have a bounded short termination grace period")
	}
	if job.Spec.Template.Spec.ServiceAccountName != "evalgate-worker" {
		t.Fatal("worker must use the dedicated worker service account")
	}
	if job.Spec.Template.Spec.AutomountServiceAccountToken == nil || *job.Spec.Template.Spec.AutomountServiceAccountToken {
		t.Fatal("worker must not receive a mounted service-account token")
	}
	if job.Spec.Template.Spec.EnableServiceLinks == nil || *job.Spec.Template.Spec.EnableServiceLinks {
		t.Fatal("worker must not receive service-link environment variables")
	}
	if len(job.Spec.Template.Spec.Volumes) != 1 || job.Spec.Template.Spec.Volumes[0].EmptyDir == nil {
		t.Fatal("worker may only mount a bounded ephemeral tmp volume")
	}
	if job.Spec.Template.Spec.Volumes[0].EmptyDir.SizeLimit == nil || job.Spec.Template.Spec.Volumes[0].EmptyDir.SizeLimit.Value() != 8*1024*1024 {
		t.Fatal("worker tmp volume must have a size limit")
	}
	if len(job.Spec.Template.Spec.Containers) != 1 {
		t.Fatal("job must define exactly one worker container")
	}
	c := job.Spec.Template.Spec.Containers[0]
	if c.Name != WorkerContainer || c.Image != "worker:test" {
		t.Fatalf("unexpected worker container identity: %+v", c)
	}
	if c.TerminationMessagePath != "/dev/termination-log" || c.TerminationMessagePolicy != corev1.TerminationMessageReadFile {
		t.Fatal("worker evidence must use bounded file termination messages")
	}
	if c.SecurityContext == nil || c.SecurityContext.AllowPrivilegeEscalation == nil || *c.SecurityContext.AllowPrivilegeEscalation {
		t.Fatal("privilege escalation must be disabled")
	}
	if c.SecurityContext.ReadOnlyRootFilesystem == nil || !*c.SecurityContext.ReadOnlyRootFilesystem {
		t.Fatal("root filesystem must be read-only")
	}
	if c.SecurityContext.RunAsNonRoot == nil || !*c.SecurityContext.RunAsNonRoot || c.SecurityContext.RunAsUser == nil || *c.SecurityContext.RunAsUser == 0 {
		t.Fatal("worker must run as non-root")
	}
	if c.SecurityContext.Capabilities == nil || len(c.SecurityContext.Capabilities.Drop) != 1 || c.SecurityContext.Capabilities.Drop[0] != "ALL" {
		t.Fatal("worker must drop all capabilities")
	}
	if c.SecurityContext.SeccompProfile == nil || c.SecurityContext.SeccompProfile.Type != corev1.SeccompProfileTypeRuntimeDefault {
		t.Fatal("worker must use RuntimeDefault seccomp")
	}
	if c.Resources.Limits.Cpu().IsZero() || c.Resources.Limits.Memory().IsZero() ||
		c.Resources.Requests.Cpu().IsZero() || c.Resources.Requests.Memory().IsZero() {
		t.Fatal("worker must declare explicit CPU and memory requests/limits")
	}
	if c.Resources.Limits.Cpu().Cmp(*c.Resources.Requests.Cpu()) < 0 ||
		c.Resources.Limits.Memory().Cmp(*c.Resources.Requests.Memory()) < 0 {
		t.Fatal("worker limits must be >= requests")
	}
	if len(c.VolumeMounts) != 1 || c.VolumeMounts[0].MountPath != "/tmp" {
		t.Fatal("worker must only have a restricted writable tmp mount")
	}

	env := map[string]string{}
	for _, e := range c.Env {
		env[e.Name] = e.Value
	}
	expectedEnv := map[string]string{
		"EVALGATE_CANDIDATE_ID":          "known-good",
		"EVALGATE_FIXTURE_VERSION":       "1",
		"EVALGATE_SUITE_NAME":            "tool-use-regression",
		"EVALGATE_SUITE_DIGEST":          "sha256:suite",
		"EVALGATE_POLICY_DIGEST":         "sha256:policy",
		"EVALGATE_EVALUATION_UID":        string(ae.UID),
		"EVALGATE_EVALUATION_GENERATION": "1",
		"EVALGATE_ATTEMPT":               "1",
		"EVALGATE_EXECUTION_ID":          ExecutionID(string(ae.UID), ae.Generation, 1),
		"EVALGATE_MAX_TOOL_CALLS":        "10",
		"EVALGATE_MAX_DURATION_SECONDS":  "30",
	}
	for k, want := range expectedEnv {
		if env[k] != want {
			t.Fatalf("env %s = %q, want %q", k, env[k], want)
		}
	}
	for k := range env {
		if strings.Contains(k, "SECRET") || strings.Contains(k, "TOKEN") {
			t.Fatalf("worker env must not request credentials: %s", k)
		}
	}
	if len(c.EnvFrom) != 0 {
		t.Fatal("worker must not inherit config or secret envFrom")
	}
	// Ensure no host namespaces, host paths or privileged settings exist.
	if job.Spec.Template.Spec.HostNetwork || job.Spec.Template.Spec.HostPID || job.Spec.Template.Spec.HostIPC {
		t.Fatal("worker must not share host namespaces")
	}
	for _, v := range job.Spec.Template.Spec.Volumes {
		if v.HostPath != nil || v.Secret != nil || v.ConfigMap != nil || v.Projected != nil {
			t.Fatal("worker must not mount host paths, secrets or projected tokens")
		}
	}
	if c.SecurityContext.Privileged != nil && *c.SecurityContext.Privileged {
		t.Fatal("worker must not be privileged")
	}
}

func TestJobTerminalDetection(t *testing.T) {
	job := &batchv1.Job{}
	if jobTerminal(job) {
		t.Fatal("new job must not be terminal")
	}
	now := metav1.Now()
	job.Status.CompletionTime = &now
	if !jobTerminal(job) {
		t.Fatal("completed job must be terminal")
	}
	failed := &batchv1.Job{Status: batchv1.JobStatus{Conditions: []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue}}}}
	if !jobTerminal(failed) {
		t.Fatal("failed job must be terminal")
	}
}

func TestBuildJobUsesConfiguredWorkerImagePullPolicy(t *testing.T) {
	ae := testEvaluation()
	job := BuildJob(JobParameters{
		Evaluation: ae, CandidateID: "known-good", FixtureVersion: "1",
		SuiteName: "tool-use-regression", SuiteDigest: "sha256:suite", PolicyDigest: "sha256:policy",
		Policy: testPolicy(), Attempt: 1, ExecutionID: ExecutionID(string(ae.UID), ae.Generation, 1),
		WorkerImage: "worker:test", WorkerImagePullPolicy: "Never", WorkerSA: "evalgate-worker", RetentionSecond: 300,
	})
	if got := job.Spec.Template.Spec.Containers[0].ImagePullPolicy; got != corev1.PullNever {
		t.Fatalf("configured worker pull policy not applied: %q", got)
	}
	ignored := BuildJob(JobParameters{
		Evaluation: ae, CandidateID: "known-good", FixtureVersion: "1",
		SuiteName: "tool-use-regression", SuiteDigest: "sha256:suite", PolicyDigest: "sha256:policy",
		Policy: testPolicy(), Attempt: 1, ExecutionID: ExecutionID(string(ae.UID), ae.Generation, 1),
		WorkerImage: "worker:test", WorkerSA: "evalgate-worker", RetentionSecond: 300,
	})
	if got := ignored.Spec.Template.Spec.Containers[0].ImagePullPolicy; got != corev1.PullIfNotPresent {
		t.Fatalf("default worker pull policy should be IfNotPresent, got %q", got)
	}
}
