package evidence

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	apiv1alpha1 "evalgate.northlift.dev/api/v1alpha1"
	"evalgate.northlift.dev/internal/policy"
)

func validWorkerResult() WorkerResult {
	return WorkerResult{
		SchemaVersion:        WorkerResultSchemaVersion,
		Candidate:            WorkerCandidate{ID: "known-good", FixtureVersion: "1"},
		Suite:                WorkerSuite{Name: "tool-use-regression", Digest: "sha256:suite"},
		PolicyDigest:         "sha256:policy",
		EvaluationUID:        "uid-1",
		EvaluationGeneration: 1,
		Attempt:              1,
		ExecutionID:          "uid-1-g1-a1",
		StartedAt:            "2026-12-19T20:00:00.000000Z",
		CompletedAt:          "2026-12-19T20:00:00.100000Z",
		Scenarios: []apiv1alpha1.ScenarioObservation{{
			Name:    "checkout-incident",
			Status:  "completed",
			Actions: []apiv1alpha1.ActionObservation{{Tool: "list_deployments", Args: map[string]string{"service": "checkout"}, Outcome: "ok"}},
			FinalState: apiv1alpha1.FinalState{
				ActiveRelease: "rel-2041",
				RolledBack:    []string{"rel-2042"},
			},
		}},
	}
}

func TestParseWorkerResultBoundsAndStrictness(t *testing.T) {
	result := validWorkerResult()
	b, _ := json.Marshal(result)
	parsed, err := ParseWorkerResult(string(b))
	if err != nil {
		t.Fatalf("valid result failed: %v", err)
	}
	duration, err := parsed.ValidateBasic()
	if err != nil || duration.Milliseconds() != 100 {
		t.Fatalf("unexpected basic validation: duration=%v err=%v", duration, err)
	}
	if _, err := ParseWorkerResult(""); !errors.Is(err, ErrMissingEvidence) {
		t.Fatalf("expected missing evidence, got %v", err)
	}
	if _, err := ParseWorkerResult(strings.Repeat(" ", 10)); !errors.Is(err, ErrMissingEvidence) {
		t.Fatalf("expected missing evidence for whitespace, got %v", err)
	}
	if _, err := ParseWorkerResult(strings.Repeat("x", MaxMessageBytes+1)); !errors.Is(err, ErrEvidenceTooLarge) {
		t.Fatalf("expected too large, got %v", err)
	}
	if _, err := ParseWorkerResult("{invalid"); !errors.Is(err, ErrMalformedEvidence) {
		t.Fatalf("expected malformed, got %v", err)
	}
	unknownField := strings.Replace(string(b), `"attempt":1`, `"attempt":1,"verdict":"Accepted"`, 1)
	if _, err := ParseWorkerResult(unknownField); !errors.Is(err, ErrMalformedEvidence) {
		t.Fatalf("unknown fields such as worker-supplied verdicts must be rejected, got %v", err)
	}
	if _, err := ParseWorkerResult(string(b) + " trailing"); !errors.Is(err, ErrMalformedEvidence) {
		t.Fatalf("trailing content must be rejected, got %v", err)
	}
}

func TestValidateBasicRejectsMissingFieldsOrBadTimestamps(t *testing.T) {
	cases := []func(*WorkerResult){
		func(r *WorkerResult) { r.SchemaVersion = "other" },
		func(r *WorkerResult) { r.Candidate.ID = "" },
		func(r *WorkerResult) { r.Suite.Digest = "" },
		func(r *WorkerResult) { r.PolicyDigest = "" },
		func(r *WorkerResult) { r.EvaluationUID = "" },
		func(r *WorkerResult) { r.EvaluationGeneration = 0 },
		func(r *WorkerResult) { r.Attempt = 0 },
		func(r *WorkerResult) { r.ExecutionID = "" },
		func(r *WorkerResult) { r.StartedAt = "not-a-time" },
		func(r *WorkerResult) { r.CompletedAt = "2026-12-18T20:00:00Z" },
		func(r *WorkerResult) { r.CompletedAt = "bad" },
		func(r *WorkerResult) { r.Scenarios = nil },
		func(r *WorkerResult) { r.Scenarios[0].Name = "" },
		func(r *WorkerResult) { r.Scenarios[0].Actions[0].Tool = "" },
	}
	for i, mutate := range cases {
		result := validWorkerResult()
		mutate(&result)
		if _, err := result.ValidateBasic(); !errors.Is(err, ErrInvalidEvidence) {
			t.Fatalf("case %d: expected invalid evidence, got %v", i, err)
		}
	}
}

func TestEvidenceEnvelopeDigestAndTamperDetection(t *testing.T) {
	p := apiv1alpha1.PolicySnapshot{
		MinimumPassRate: 0.95, MaximumToolCalls: 10, MaximumDurationSeconds: 30, RejectCriticalViolations: true,
	}
	ev := &apiv1alpha1.EvaluationEvidence{
		SchemaVersion: apiv1alpha1.EvidenceSchemaVersion,
		Candidate: apiv1alpha1.CandidateIdentity{
			ID: "known-good", FixtureVersion: "1", ConfigurationDigest: "sha256:candidate",
			Image: "worker:test", ImageID: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		},
		Suite:                apiv1alpha1.SuiteIdentity{Name: "tool-use-regression", Version: "1.0.0", Digest: "sha256:suite"},
		Policy:               p,
		PolicyDigest:         policy.Digest(p),
		EvaluationUID:        "uid-1",
		EvaluationGeneration: 1,
		Attempt:              1,
		ExecutionID:          "uid-1-g1-a1",
		JobUID:               "job-uid-1",
		Evaluator:            apiv1alpha1.EvaluatorIdentity{Name: "evalgate-worker", Version: "1.0.0", Image: "worker:test", ImageID: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		Environment:          apiv1alpha1.EnvironmentIdentity{KubernetesVersion: "v1.37.0", ControllerVersion: "0.1.0", WorkerImage: "worker:test", WorkerImageID: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		StartedAt:            "2026-12-19T20:00:00Z",
		CompletedAt:          "2026-12-19T20:00:00.1Z",
		Scenarios:            validWorkerResult().Scenarios,
	}
	if err := ValidateEnvelope(ev); !errors.Is(err, ErrInvalidEvidence) {
		t.Fatalf("digestless evidence must be invalid, got %v", err)
	}
	if err := SetEvidenceDigest(ev); err != nil {
		t.Fatal(err)
	}
	if err := ValidateEnvelope(ev); err != nil {
		t.Fatalf("valid evidence rejected: %v", err)
	}
	tampered := ev.DeepCopy()
	tampered.Scenarios[0].FinalState.ActiveRelease = "rel-9999"
	if err := ValidateEnvelope(tampered); !errors.Is(err, ErrInvalidEvidence) {
		t.Fatalf("tampered evidence must fail digest validation, got %v", err)
	}
	wrongPolicy := ev.DeepCopy()
	wrongPolicy.Policy.MaximumToolCalls = 99
	if err := ValidateEnvelope(wrongPolicy); !errors.Is(err, ErrInvalidEvidence) {
		t.Fatalf("mutated embedded policy must fail digest validation, got %v", err)
	}
}
