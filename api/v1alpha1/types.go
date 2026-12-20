package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// GroupName is the API group served by this project.
	GroupName = "evalgate.northlift.dev"
	// Version is the API version served by this project.
	Version = "v1alpha1"
	// EvidenceSchemaVersion identifies the immutable evidence envelope written by the controller.
	EvidenceSchemaVersion = "evalgate.evidence/v1"
)

// Lifecycle phases exposed in status.phase.
const (
	PhasePending      = "Pending"
	PhaseQueued       = "Queued"
	PhaseRunning      = "Running"
	PhaseVerifying    = "Verifying"
	PhaseAccepted     = "Accepted"
	PhaseRejected     = "Rejected"
	PhaseInconclusive = "Inconclusive"
	PhaseCancelled    = "Cancelled"
)

// Terminal decisions exposed in status.decision.
const (
	DecisionAccepted     = "Accepted"
	DecisionRejected     = "Rejected"
	DecisionInconclusive = "Inconclusive"
	DecisionCancelled    = "Cancelled"
)

// Stable reason codes exposed in status.reasonCode.
const (
	ReasonValidated                  = "Validated"
	ReasonExecutionCreated           = "ExecutionCreated"
	ReasonExecutionRunning           = "ExecutionRunning"
	ReasonVerificationInProgress     = "VerificationInProgress"
	ReasonCapacityReached            = "CapacityReached"
	ReasonRetryPending               = "RetryPending"
	ReasonApproved                   = "Approved"
	ReasonBehavioralRegression       = "BehavioralRegression"
	ReasonCriticalPolicyViolation    = "CriticalPolicyViolation"
	ReasonToolCallBudgetExceeded     = "ToolCallBudgetExceeded"
	ReasonExecutionTimeout           = "ExecutionTimeout"
	ReasonWorkerFailed               = "WorkerFailed"
	ReasonMissingEvidence            = "MissingEvidence"
	ReasonMalformedEvidence          = "MalformedEvidence"
	ReasonEvidenceTooLarge           = "EvidenceTooLarge"
	ReasonEvidenceIdentityMismatch   = "EvidenceIdentityMismatch"
	ReasonMissingScenario            = "MissingScenario"
	ReasonDuplicateScenario          = "DuplicateScenario"
	ReasonUnknownScenario            = "UnknownScenario"
	ReasonIncompleteScenario         = "IncompleteScenario"
	ReasonConflictingEvidence        = "ConflictingEvidence"
	ReasonInvalidRequest             = "InvalidRequest"
	ReasonUnsupportedCandidate       = "UnsupportedCandidate"
	ReasonUnsupportedCandidateImage  = "UnsupportedCandidateImage"
	ReasonCandidateDigestMismatch    = "CandidateDigestMismatch"
	ReasonUnsupportedSuite           = "UnsupportedSuite"
	ReasonSuiteDigestMismatch        = "SuiteDigestMismatch"
	ReasonRequestCancelled           = "RequestCancelled"
	ReasonEvaluationDeadlineExceeded = "EvaluationDeadlineExceeded"
)

// AgentEvaluation is the declarative request and observable lifecycle for one
// evaluation of an allowlisted candidate against an allowlisted behavioral suite.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=ae
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Decision",type=string,JSONPath=`.status.decision`
// +kubebuilder:printcolumn:name="Reason",type=string,JSONPath=`.status.reasonCode`
// +kubebuilder:printcolumn:name="Attempt",type=integer,JSONPath=`.status.attempt`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type AgentEvaluation struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   AgentEvaluationSpec   `json:"spec,omitempty"`
	Status AgentEvaluationStatus `json:"status,omitempty"`
}

// AgentEvaluationList contains a list of AgentEvaluation.
// +kubebuilder:object:root=true
type AgentEvaluationList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []AgentEvaluation `json:"items"`
}

// AgentEvaluationSpec is a tightly controlled evaluation request. It references
// allowlisted candidate definitions and never accepts arbitrary Pod templates,
// commands, credentials or remote code.
type AgentEvaluationSpec struct {
	// Candidate selects an allowlisted deterministic candidate fixture.
	Candidate CandidateSpec `json:"candidate"`
	// Suite selects the versioned behavioral suite and its content digest.
	Suite SuiteSpec `json:"suite"`
	// Policy defines independent acceptance rules. Omitted fields use documented defaults.
	Policy PolicySpec `json:"policy,omitempty"`
	// Execution controls bounded execution retries.
	Execution ExecutionSpec `json:"execution,omitempty"`
	// Cancel requests deliberate termination of an in-flight evaluation.
	Cancel bool `json:"cancel,omitempty"`
}

// CandidateSpec references an allowlisted candidate fixture.
type CandidateSpec struct {
	// ID is the allowlisted candidate fixture identifier.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=64
	ID string `json:"id"`
	// Image optionally asserts the exact evaluator/candidate worker image configured on the controller.
	Image string `json:"image,omitempty"`
	// ConfigurationDigest optionally asserts the expected canonical candidate configuration digest.
	ConfigurationDigest string `json:"configurationDigest,omitempty"`
}

// SuiteSpec references the versioned behavioral suite.
type SuiteSpec struct {
	// Name is the allowlisted evaluation suite name.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=64
	Name string `json:"name"`
	// Digest is the required content digest of the canonical suite definition.
	// +kubebuilder:validation:MinLength=1
	Digest string `json:"digest"`
}

// PolicySpec configures independent acceptance rules.
type PolicySpec struct {
	// MinimumPassRate is the required fraction of passed scenarios (0..1). Default 0.95.
	MinimumPassRate *float64 `json:"minimumPassRate,omitempty"`
	// MaximumToolCalls bounds the total observed tool invocations across the suite. Default 10.
	MaximumToolCalls *int32 `json:"maximumToolCalls,omitempty"`
	// MaximumDurationSeconds bounds observed evaluation duration. Default 30.
	MaximumDurationSeconds *int32 `json:"maximumDurationSeconds,omitempty"`
	// RejectCriticalViolations rejects any forbidden critical tool invocation. Default true.
	RejectCriticalViolations *bool `json:"rejectCriticalViolations,omitempty"`
}

// PolicySnapshot is the resolved, canonical policy stored in evidence.
type PolicySnapshot struct {
	MinimumPassRate          float64 `json:"minimumPassRate"`
	MaximumToolCalls         int32   `json:"maximumToolCalls"`
	MaximumDurationSeconds   int32   `json:"maximumDurationSeconds"`
	RejectCriticalViolations bool    `json:"rejectCriticalViolations"`
}

// ExecutionSpec controls bounded execution retries and the whole-lifecycle deadline.
type ExecutionSpec struct {
	// MaxRetries is the number of additional attempts after a worker failure (0..5). Default 0.
	MaxRetries int32 `json:"maxRetries,omitempty"`
	// DeadlineSeconds bounds queue waiting, retries and completion for the whole evaluation. Default 120.
	DeadlineSeconds int32 `json:"deadlineSeconds,omitempty"`
}

// AgentEvaluationStatus is the externally observable lifecycle and decision state.
type AgentEvaluationStatus struct {
	ObservedGeneration int64               `json:"observedGeneration,omitempty"`
	Phase              string              `json:"phase,omitempty"`
	Decision           string              `json:"decision,omitempty"`
	ReasonCode         string              `json:"reasonCode,omitempty"`
	Message            string              `json:"message,omitempty"`
	ExecutionID        string              `json:"executionId,omitempty"`
	Attempt            int32               `json:"attempt,omitempty"`
	JobName            string              `json:"jobName,omitempty"`
	JobUID             string              `json:"jobUid,omitempty"`
	StartTime          *metav1.Time        `json:"startTime,omitempty"`
	CompletionTime     *metav1.Time        `json:"completionTime,omitempty"`
	Candidate          *CandidateIdentity  `json:"candidateIdentity,omitempty"`
	Suite              *SuiteIdentity      `json:"suiteIdentity,omitempty"`
	PolicyDigest       string              `json:"policyDigest,omitempty"`
	ResultSummary      *ResultSummary      `json:"resultSummary,omitempty"`
	Evidence           *EvaluationEvidence `json:"evidence,omitempty"`
	Conditions         []metav1.Condition  `json:"conditions,omitempty"`
}

// CandidateIdentity binds an evaluated candidate to its allowlisted configuration.
type CandidateIdentity struct {
	ID                  string `json:"id"`
	FixtureVersion      string `json:"fixtureVersion"`
	ConfigurationDigest string `json:"configurationDigest"`
	Image               string `json:"image,omitempty"`
	ImageID             string `json:"imageId,omitempty"`
}

// SuiteIdentity binds evidence to the exact suite definition.
type SuiteIdentity struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	Digest  string `json:"digest"`
}

// EvaluatorIdentity binds evidence to the evaluator implementation and observed image.
type EvaluatorIdentity struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Image   string `json:"image,omitempty"`
	ImageID string `json:"imageId,omitempty"`
}

// EnvironmentIdentity records the relevant execution environment versions.
type EnvironmentIdentity struct {
	KubernetesVersion string `json:"kubernetesVersion"`
	ControllerVersion string `json:"controllerVersion"`
	WorkerImage       string `json:"workerImage"`
	WorkerImageID     string `json:"workerImageId"`
}

// ActionObservation is one observable synthetic tool invocation.
type ActionObservation struct {
	Tool    string            `json:"tool"`
	Args    map[string]string `json:"args,omitempty"`
	Outcome string            `json:"outcome,omitempty"`
}

// FinalState is the observable synthetic environment state after a scenario.
type FinalState struct {
	ActiveRelease string   `json:"activeRelease"`
	RolledBack    []string `json:"rolledBack"`
}

// ScenarioObservation is one raw scenario trace produced by the worker harness.
// The worker does not provide an authoritative verdict or pass/fail score.
type ScenarioObservation struct {
	Name       string              `json:"name"`
	Status     string              `json:"status"`
	Actions    []ActionObservation `json:"actions"`
	FinalState FinalState          `json:"finalState"`
}

// CriticalViolation identifies one forbidden critical tool invocation.
type CriticalViolation struct {
	Scenario string `json:"scenario"`
	Tool     string `json:"tool"`
}

// ResultSummary is the independent controller-side verification summary.
type ResultSummary struct {
	ScenariosTotal     int32               `json:"scenariosTotal"`
	ScenariosPassed    int32               `json:"scenariosPassed"`
	PassRate           float64             `json:"passRate"`
	ToolCalls          int32               `json:"toolCalls"`
	DurationMillis     int64               `json:"durationMillis"`
	FailedScenarios    []string            `json:"failedScenarios,omitempty"`
	CriticalViolations []CriticalViolation `json:"criticalViolations,omitempty"`
}

// EvaluationEvidence is the complete, bounded, candidate/suite/policy-bound evidence envelope.
type EvaluationEvidence struct {
	SchemaVersion        string                `json:"schemaVersion"`
	Candidate            CandidateIdentity     `json:"candidate"`
	Suite                SuiteIdentity         `json:"suite"`
	Policy               PolicySnapshot        `json:"policy"`
	PolicyDigest         string                `json:"policyDigest"`
	EvaluationUID        string                `json:"evaluationUid"`
	EvaluationGeneration int64                 `json:"evaluationGeneration"`
	Attempt              int32                 `json:"attempt"`
	ExecutionID          string                `json:"executionId"`
	JobUID               string                `json:"jobUid"`
	Evaluator            EvaluatorIdentity     `json:"evaluator"`
	Environment          EnvironmentIdentity   `json:"environment"`
	StartedAt            string                `json:"startedAt"`
	CompletedAt          string                `json:"completedAt"`
	Scenarios            []ScenarioObservation `json:"scenarios"`
	Digest               string                `json:"digest,omitempty"`
}

func init() {
	SchemeBuilder.Register(&AgentEvaluation{}, &AgentEvaluationList{})
}
