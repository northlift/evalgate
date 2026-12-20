// Package evidence parses bounded worker termination messages, builds complete
// evidence envelopes and verifies canonical evidence digests.
package evidence

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	apiv1alpha1 "evalgate.northlift.dev/api/v1alpha1"
	"evalgate.northlift.dev/internal/policy"
	"evalgate.northlift.dev/internal/strictjson"
)

// MaxMessageBytes is the Kubernetes termination-message size boundary enforced
// for accepted evidence. Oversized or truncated messages fail closed.
const MaxMessageBytes = 4096

// WorkerResultSchemaVersion identifies the raw worker observation envelope.
const WorkerResultSchemaVersion = "evalgate.worker-result/v1"

// Sentinel parse/evidence failures.
var (
	ErrMissingEvidence   = errors.New("worker produced no evidence")
	ErrEvidenceTooLarge  = errors.New("worker evidence exceeds termination message limit")
	ErrMalformedEvidence = errors.New("worker evidence is malformed")
	ErrInvalidEvidence   = errors.New("evidence envelope is invalid")
)

// WorkerCandidate identifies the fixture that produced observations.
type WorkerCandidate struct {
	ID             string `json:"id"`
	FixtureVersion string `json:"fixtureVersion"`
}

// WorkerSuite identifies the suite the worker executed.
type WorkerSuite struct {
	Name   string `json:"name"`
	Digest string `json:"digest"`
}

// WorkerResult is the non-authoritative raw observation envelope emitted by the
// worker. It intentionally contains no verdict or pass/fail score.
type WorkerResult struct {
	SchemaVersion        string                            `json:"schemaVersion"`
	Candidate            WorkerCandidate                   `json:"candidate"`
	Suite                WorkerSuite                       `json:"suite"`
	PolicyDigest         string                            `json:"policyDigest"`
	EvaluationUID        string                            `json:"evaluationUid"`
	EvaluationGeneration int64                             `json:"evaluationGeneration"`
	Attempt              int32                             `json:"attempt"`
	ExecutionID          string                            `json:"executionId"`
	StartedAt            string                            `json:"startedAt"`
	CompletedAt          string                            `json:"completedAt"`
	Scenarios            []apiv1alpha1.ScenarioObservation `json:"scenarios"`
}

// ParseWorkerResult strictly parses a bounded termination message.
func ParseWorkerResult(message string) (*WorkerResult, error) {
	if strings.TrimSpace(message) == "" {
		return nil, ErrMissingEvidence
	}
	if len(message) > MaxMessageBytes {
		return nil, fmt.Errorf("%w: %d bytes exceeds %d", ErrEvidenceTooLarge, len(message), MaxMessageBytes)
	}
	var result WorkerResult
	if err := strictjson.Decode([]byte(message), &result); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMalformedEvidence, err)
	}
	return &result, nil
}

var imageDigestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// ValidateBasic checks structural completeness and returns observed duration.
func (r *WorkerResult) ValidateBasic() (time.Duration, error) {
	if r == nil {
		return 0, fmt.Errorf("%w: nil result", ErrInvalidEvidence)
	}
	if r.SchemaVersion == "" || r.Candidate == (WorkerCandidate{}) || r.Suite == (WorkerSuite{}) ||
		r.PolicyDigest == "" || r.EvaluationUID == "" || r.ExecutionID == "" || r.StartedAt == "" || r.CompletedAt == "" || r.Scenarios == nil {
		return 0, fmt.Errorf("%w: required worker result fields are absent", ErrInvalidEvidence)
	}
	if r.SchemaVersion != WorkerResultSchemaVersion {
		return 0, fmt.Errorf("%w: unsupported schemaVersion %q", ErrInvalidEvidence, r.SchemaVersion)
	}
	if strings.TrimSpace(r.Candidate.ID) == "" || strings.TrimSpace(r.Candidate.FixtureVersion) == "" {
		return 0, fmt.Errorf("%w: candidate identity is incomplete", ErrInvalidEvidence)
	}
	if strings.TrimSpace(r.Suite.Name) == "" || strings.TrimSpace(r.Suite.Digest) == "" {
		return 0, fmt.Errorf("%w: suite identity is incomplete", ErrInvalidEvidence)
	}
	if strings.TrimSpace(r.PolicyDigest) == "" {
		return 0, fmt.Errorf("%w: policy digest is missing", ErrInvalidEvidence)
	}
	if strings.TrimSpace(r.EvaluationUID) == "" {
		return 0, fmt.Errorf("%w: evaluation UID is missing", ErrInvalidEvidence)
	}
	if r.EvaluationGeneration < 1 {
		return 0, fmt.Errorf("%w: evaluation generation is invalid", ErrInvalidEvidence)
	}
	if r.Attempt < 1 {
		return 0, fmt.Errorf("%w: attempt is invalid", ErrInvalidEvidence)
	}
	if strings.TrimSpace(r.ExecutionID) == "" {
		return 0, fmt.Errorf("%w: execution identity is missing", ErrInvalidEvidence)
	}
	started, err := time.Parse(time.RFC3339Nano, r.StartedAt)
	if err != nil {
		return 0, fmt.Errorf("%w: invalid startedAt: %v", ErrInvalidEvidence, err)
	}
	completed, err := time.Parse(time.RFC3339Nano, r.CompletedAt)
	if err != nil {
		return 0, fmt.Errorf("%w: invalid completedAt: %v", ErrInvalidEvidence, err)
	}
	if completed.Before(started) {
		return 0, fmt.Errorf("%w: completedAt precedes startedAt", ErrInvalidEvidence)
	}
	if len(r.Scenarios) == 0 {
		return 0, fmt.Errorf("%w: no scenario observations", ErrInvalidEvidence)
	}
	for _, scenario := range r.Scenarios {
		if strings.TrimSpace(scenario.Name) == "" {
			return 0, fmt.Errorf("%w: scenario name missing", ErrInvalidEvidence)
		}
		if strings.TrimSpace(scenario.Status) == "" {
			return 0, fmt.Errorf("%w: scenario %q status missing", ErrInvalidEvidence, scenario.Name)
		}
		if scenario.Actions == nil {
			return 0, fmt.Errorf("%w: scenario %q actions missing", ErrInvalidEvidence, scenario.Name)
		}
		if scenario.FinalState.ActiveRelease == "" || scenario.FinalState.RolledBack == nil {
			return 0, fmt.Errorf("%w: scenario %q final state incomplete", ErrInvalidEvidence, scenario.Name)
		}
		for _, action := range scenario.Actions {
			if strings.TrimSpace(action.Tool) == "" || strings.TrimSpace(action.Outcome) == "" {
				return 0, fmt.Errorf("%w: scenario %q action tool or outcome missing", ErrInvalidEvidence, scenario.Name)
			}
		}
	}
	return completed.Sub(started), nil
}

// ComputeEvidenceDigest computes the canonical SHA-256 digest of an evidence envelope.
func ComputeEvidenceDigest(ev *apiv1alpha1.EvaluationEvidence) (string, error) {
	if ev == nil {
		return "", fmt.Errorf("%w: nil evidence", ErrInvalidEvidence)
	}
	copyEv := *ev
	copyEv.Digest = ""
	b, err := json.Marshal(&copyEv)
	if err != nil {
		return "", fmt.Errorf("marshal evidence: %w", err)
	}
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// SetEvidenceDigest computes and stores the canonical evidence digest.
func SetEvidenceDigest(ev *apiv1alpha1.EvaluationEvidence) error {
	digest, err := ComputeEvidenceDigest(ev)
	if err != nil {
		return err
	}
	ev.Digest = digest
	return nil
}

// ValidateEnvelope verifies structural completeness, policy binding and digest integrity.
func ValidateEnvelope(ev *apiv1alpha1.EvaluationEvidence) error {
	if ev == nil {
		return fmt.Errorf("%w: evidence is absent", ErrInvalidEvidence)
	}
	if ev.SchemaVersion != apiv1alpha1.EvidenceSchemaVersion {
		return fmt.Errorf("%w: unsupported schemaVersion %q", ErrInvalidEvidence, ev.SchemaVersion)
	}
	if ev.Candidate.ID == "" || ev.Candidate.FixtureVersion == "" || ev.Candidate.ConfigurationDigest == "" {
		return fmt.Errorf("%w: candidate identity is incomplete", ErrInvalidEvidence)
	}
	if ev.Candidate.Image == "" || !imageDigestPattern.MatchString(ev.Candidate.ImageID) {
		return fmt.Errorf("%w: candidate execution image identity is incomplete", ErrInvalidEvidence)
	}
	if ev.Suite.Name == "" || ev.Suite.Digest == "" || ev.Suite.Version == "" {
		return fmt.Errorf("%w: suite identity is incomplete", ErrInvalidEvidence)
	}
	if ev.PolicyDigest == "" || ev.PolicyDigest != policy.Digest(ev.Policy) {
		return fmt.Errorf("%w: policy digest does not match embedded policy", ErrInvalidEvidence)
	}
	if ev.EvaluationUID == "" || ev.EvaluationGeneration < 1 || ev.Attempt < 1 || ev.ExecutionID == "" || ev.JobUID == "" {
		return fmt.Errorf("%w: execution binding is incomplete", ErrInvalidEvidence)
	}
	if ev.Evaluator.Name == "" || ev.Evaluator.Version == "" || ev.Evaluator.Image == "" || !imageDigestPattern.MatchString(ev.Evaluator.ImageID) {
		return fmt.Errorf("%w: evaluator identity is incomplete", ErrInvalidEvidence)
	}
	if ev.Environment.KubernetesVersion == "" || ev.Environment.ControllerVersion == "" || ev.Environment.WorkerImage == "" || !imageDigestPattern.MatchString(ev.Environment.WorkerImageID) {
		return fmt.Errorf("%w: environment identity is incomplete", ErrInvalidEvidence)
	}
	started, err := time.Parse(time.RFC3339Nano, ev.StartedAt)
	if err != nil {
		return fmt.Errorf("%w: invalid startedAt", ErrInvalidEvidence)
	}
	completed, err := time.Parse(time.RFC3339Nano, ev.CompletedAt)
	if err != nil || completed.Before(started) {
		return fmt.Errorf("%w: invalid completion timestamps", ErrInvalidEvidence)
	}
	if len(ev.Scenarios) == 0 {
		return fmt.Errorf("%w: scenarios are absent", ErrInvalidEvidence)
	}
	computed, err := ComputeEvidenceDigest(ev)
	if err != nil {
		return err
	}
	if ev.Digest == "" || ev.Digest != computed {
		return fmt.Errorf("%w: evidence digest mismatch", ErrInvalidEvidence)
	}
	return nil
}
