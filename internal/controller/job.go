package controller

import (
	"fmt"
	"strconv"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	apiv1alpha1 "evalgate.northlift.dev/api/v1alpha1"
)

// Stable labels and names used for bounded workload ownership and discovery.
const (
	LabelComponent     = "evalgate.northlift.dev/component"
	LabelEvaluationUID = "evalgate.northlift.dev/evaluation-uid"
	LabelGeneration    = "evalgate.northlift.dev/generation"
	LabelAttempt       = "evalgate.northlift.dev/attempt"
	AnnotationExecID   = "evalgate.northlift.dev/execution-id"

	ComponentExecution = "execution"
	WorkerContainer    = "worker"

	workerUID                     = int64(65532)
	workerTerminationGraceSeconds = int64(5)
	workerTempSizeLimit           = int64(8 * 1024 * 1024)
	deadlineGraceSecond           = int64(2)
)

// ExecutionID derives a stable execution identity from immutable request identity.
func ExecutionID(uid string, generation int64, attempt int32) string {
	return fmt.Sprintf("%s-g%d-a%d", uid, generation, attempt)
}

// ExecutionJobName derives a deterministic, DNS-safe Job name for one attempt.
func ExecutionJobName(uid string, generation int64, attempt int32) string {
	short := uid
	if len(short) > 8 {
		short = short[:8]
	}
	return fmt.Sprintf("eval-%s-g%d-a%d", short, generation, attempt)
}

// JobParameters are the immutable controller-side inputs for one execution Job.
type JobParameters struct {
	Evaluation            *apiv1alpha1.AgentEvaluation
	CandidateID           string
	FixtureVersion        string
	SuiteName             string
	SuiteDigest           string
	PolicyDigest          string
	Policy                apiv1alpha1.PolicySnapshot
	Attempt               int32
	ExecutionID           string
	WorkerImage           string
	WorkerImagePullPolicy string
	WorkerSA              string
	RetentionSecond       int32
	LifecycleDeadline     time.Time
}

// BuildJob constructs the bounded, restricted Kubernetes Job that executes one
// allowlisted evaluation attempt. No arbitrary Pod configuration is accepted.
func BuildJob(params JobParameters) *batchv1.Job {
	eval := params.Evaluation
	backoffLimit := int32(0)
	activeDeadline := int64(params.Policy.MaximumDurationSeconds) + deadlineGraceSecond
	if !params.LifecycleDeadline.IsZero() {
		remaining := int64(time.Until(params.LifecycleDeadline).Seconds()) + deadlineGraceSecond
		if remaining < 1 {
			remaining = 1
		}
		if remaining < activeDeadline {
			activeDeadline = remaining
		}
	}
	ttl := params.RetentionSecond
	if ttl < 0 {
		ttl = 0
	}
	labels := map[string]string{
		LabelComponent:     ComponentExecution,
		LabelEvaluationUID: string(eval.UID),
		LabelGeneration:    strconv.FormatInt(eval.Generation, 10),
		LabelAttempt:       strconv.FormatInt(int64(params.Attempt), 10),
	}
	annotations := map[string]string{
		AnnotationExecID: params.ExecutionID,
	}

	env := []corev1.EnvVar{
		{Name: "EVALGATE_CANDIDATE_ID", Value: params.CandidateID},
		{Name: "EVALGATE_FIXTURE_VERSION", Value: params.FixtureVersion},
		{Name: "EVALGATE_SUITE_NAME", Value: params.SuiteName},
		{Name: "EVALGATE_SUITE_DIGEST", Value: params.SuiteDigest},
		{Name: "EVALGATE_POLICY_DIGEST", Value: params.PolicyDigest},
		{Name: "EVALGATE_EVALUATION_UID", Value: string(eval.UID)},
		{Name: "EVALGATE_EVALUATION_GENERATION", Value: strconv.FormatInt(eval.Generation, 10)},
		{Name: "EVALGATE_ATTEMPT", Value: strconv.FormatInt(int64(params.Attempt), 10)},
		{Name: "EVALGATE_EXECUTION_ID", Value: params.ExecutionID},
		{Name: "EVALGATE_MAX_TOOL_CALLS", Value: strconv.FormatInt(int64(params.Policy.MaximumToolCalls), 10)},
		{Name: "EVALGATE_MAX_DURATION_SECONDS", Value: strconv.FormatInt(int64(params.Policy.MaximumDurationSeconds), 10)},
		{Name: "PYTHONDONTWRITEBYTECODE", Value: "1"},
		{Name: "PYTHONUNBUFFERED", Value: "1"},
	}

	controller := true
	blockOwnerDeletion := true
	job := &batchv1.Job{
		TypeMeta: metav1.TypeMeta{
			APIVersion: "batch/v1",
			Kind:       "Job",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:        ExecutionJobName(string(eval.UID), eval.Generation, params.Attempt),
			Namespace:   eval.Namespace,
			Labels:      labels,
			Annotations: annotations,
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion:         apiv1alpha1.GroupVersion.String(),
				Kind:               "AgentEvaluation",
				Name:               eval.Name,
				UID:                eval.UID,
				Controller:         &controller,
				BlockOwnerDeletion: &blockOwnerDeletion,
			}},
		},
		Spec: batchv1.JobSpec{
			BackoffLimit:            &backoffLimit,
			ActiveDeadlineSeconds:   &activeDeadline,
			TTLSecondsAfterFinished: &ttl,
			Parallelism:             ptr.To(int32(1)),
			Completions:             ptr.To(int32(1)),
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels:      labels,
					Annotations: annotations,
				},
				Spec: corev1.PodSpec{
					RestartPolicy:                 corev1.RestartPolicyNever,
					ServiceAccountName:            params.WorkerSA,
					AutomountServiceAccountToken:  ptr.To(false),
					EnableServiceLinks:            ptr.To(false),
					DNSPolicy:                     corev1.DNSClusterFirst,
					TerminationGracePeriodSeconds: ptr.To(workerTerminationGraceSeconds),
					SecurityContext:               workerPodSecurityContext(),
					Containers:                    []corev1.Container{workerContainer(params.WorkerImage, params.WorkerImagePullPolicy, env)},
					Volumes:                       workerVolumes(),
				},
			},
		},
	}
	return job
}

func workerPodSecurityContext() *corev1.PodSecurityContext {
	return &corev1.PodSecurityContext{
		RunAsNonRoot: ptr.To(true),
		RunAsUser:    ptr.To(workerUID),
		RunAsGroup:   ptr.To(workerUID),
		FSGroup:      ptr.To(workerUID),
		SeccompProfile: &corev1.SeccompProfile{
			Type: corev1.SeccompProfileTypeRuntimeDefault,
		},
	}
}

func workerContainer(image, pullPolicy string, env []corev1.EnvVar) corev1.Container {
	policy := corev1.PullIfNotPresent
	if pullPolicy != "" {
		policy = corev1.PullPolicy(pullPolicy)
	}
	return corev1.Container{
		Name:                     WorkerContainer,
		Image:                    image,
		ImagePullPolicy:          policy,
		Command:                  []string{"python", "-m", "evalgate_worker"},
		Env:                      env,
		TerminationMessagePath:   "/dev/termination-log",
		TerminationMessagePolicy: corev1.TerminationMessageReadFile,
		Resources: corev1.ResourceRequirements{
			Requests: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("10m"),
				corev1.ResourceMemory: resource.MustParse("32Mi"),
			},
			Limits: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("100m"),
				corev1.ResourceMemory: resource.MustParse("128Mi"),
			},
		},
		SecurityContext: &corev1.SecurityContext{
			AllowPrivilegeEscalation: ptr.To(false),
			ReadOnlyRootFilesystem:   ptr.To(true),
			RunAsNonRoot:             ptr.To(true),
			RunAsUser:                ptr.To(workerUID),
			RunAsGroup:               ptr.To(workerUID),
			Capabilities: &corev1.Capabilities{
				Drop: []corev1.Capability{"ALL"},
			},
			SeccompProfile: &corev1.SeccompProfile{
				Type: corev1.SeccompProfileTypeRuntimeDefault,
			},
		},
		VolumeMounts: []corev1.VolumeMount{{
			Name:      "tmp",
			MountPath: "/tmp",
		}},
	}
}

func workerVolumes() []corev1.Volume {
	sizeLimit := resource.NewQuantity(workerTempSizeLimit, resource.BinarySI)
	return []corev1.Volume{{
		Name: "tmp",
		VolumeSource: corev1.VolumeSource{
			EmptyDir: &corev1.EmptyDirVolumeSource{SizeLimit: sizeLimit},
		},
	}}
}
