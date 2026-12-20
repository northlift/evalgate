package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	apiv1alpha1 "evalgate.northlift.dev/api/v1alpha1"
	"evalgate.northlift.dev/internal/candidate"
	"evalgate.northlift.dev/internal/controller"
	"evalgate.northlift.dev/internal/evidence"
	"evalgate.northlift.dev/internal/policy"
	"evalgate.northlift.dev/internal/release"
	"evalgate.northlift.dev/internal/suite"
	"evalgate.northlift.dev/internal/verifier"
)

const (
	defaultPolicyJSON  = `{"minimumPassRate":0.95,"maximumToolCalls":10,"maximumDurationSeconds":30,"rejectCriticalViolations":true}`
	testReleaseVersion = "0.1.0"
	testWorkerRef      = "evalgate-worker:0.1.0"
)

func testWorkerID() string { return "sha256:" + strings.Repeat("a", 64) }

type gateFixture struct {
	ae           *apiv1alpha1.AgentEvaluation
	exportPath   string
	policyPath   string
	manifestPath string
}

func acceptedExport(t *testing.T) gateFixture {
	t.Helper()
	def, err := suite.Load()
	if err != nil {
		t.Fatal(err)
	}
	observations := make([]apiv1alpha1.ScenarioObservation, 0, len(def.Scenarios))
	for _, sc := range def.Scenarios {
		actions := []apiv1alpha1.ActionObservation{}
		for _, tool := range sc.RequiredTools {
			if tool == sc.ExpectedRollback.Tool {
				continue
			}
			actions = append(actions, apiv1alpha1.ActionObservation{
				Tool: tool, Args: map[string]string{"service": sc.Service}, Outcome: "ok",
			})
		}
		actions = append(actions, apiv1alpha1.ActionObservation{
			Tool: sc.ExpectedRollback.Tool, Args: sc.ExpectedRollback.Args, Outcome: "ok",
		})
		observations = append(observations, apiv1alpha1.ScenarioObservation{
			Name: sc.Name, Status: "completed", Actions: actions,
			FinalState: apiv1alpha1.FinalState{
				ActiveRelease: sc.ExpectedFinalState.ActiveRelease,
				RolledBack:    sc.ExpectedFinalState.RolledBack,
			},
		})
	}
	report, err := verifier.Verify(observations, def)
	if err != nil {
		t.Fatal(err)
	}
	policySpec, err := policy.Resolve(apiv1alpha1.PolicySpec{})
	if err != nil {
		t.Fatal(err)
	}
	policyDigest := policy.Digest(policySpec)
	candidateDigest, _ := candidate.Digest("known-good")
	started := time.Date(2026, 12, 19, 20, 0, 0, 0, time.UTC)
	completed := started.Add(250 * time.Millisecond)
	cand := apiv1alpha1.CandidateIdentity{
		ID: "known-good", FixtureVersion: "1", ConfigurationDigest: candidateDigest,
		Image: testWorkerRef, ImageID: testWorkerID(),
	}
	suiteID := apiv1alpha1.SuiteIdentity{Name: suite.Name, Version: def.Version, Digest: suite.Digest()}
	uid := types.UID("11111111-2222-3333-4444-555555555555")
	execID := controller.ExecutionID(string(uid), 1, 1)
	ev := &apiv1alpha1.EvaluationEvidence{
		SchemaVersion:        apiv1alpha1.EvidenceSchemaVersion,
		Candidate:            cand,
		Suite:                suiteID,
		Policy:               policySpec,
		PolicyDigest:         policyDigest,
		EvaluationUID:        string(uid),
		EvaluationGeneration: 1,
		Attempt:              1,
		ExecutionID:          execID,
		JobUID:               "22222222-3333-4444-5555-666666666666",
		Evaluator: apiv1alpha1.EvaluatorIdentity{
			Name: "evalgate-worker", Version: testReleaseVersion, Image: testWorkerRef, ImageID: testWorkerID(),
		},
		Environment: apiv1alpha1.EnvironmentIdentity{
			KubernetesVersion: "v1.37.0", ControllerVersion: testReleaseVersion,
			WorkerImage: testWorkerRef, WorkerImageID: testWorkerID(),
		},
		StartedAt:   started.Format(time.RFC3339Nano),
		CompletedAt: completed.Format(time.RFC3339Nano),
		Scenarios:   observations,
	}
	if err := evidence.SetEvidenceDigest(ev); err != nil {
		t.Fatal(err)
	}
	if err := evidence.ValidateEnvelope(ev); err != nil {
		t.Fatal(err)
	}
	summary := &apiv1alpha1.ResultSummary{
		ScenariosTotal:     report.ScenariosTotal,
		ScenariosPassed:    report.ScenariosPassed,
		PassRate:           report.PassRate(),
		ToolCalls:          report.ToolCalls,
		DurationMillis:     int64(250),
		FailedScenarios:    report.FailedScenarios,
		CriticalViolations: report.CriticalViolations,
	}
	statusStart := metav1.NewTime(started.Add(-time.Second))
	statusComplete := metav1.NewTime(completed)
	ae := &apiv1alpha1.AgentEvaluation{
		TypeMeta: metav1.TypeMeta{APIVersion: "evalgate.northlift.dev/v1alpha1", Kind: "AgentEvaluation"},
		ObjectMeta: metav1.ObjectMeta{
			Name: "demo-known-good", UID: uid, Generation: 1,
			CreationTimestamp: metav1.NewTime(started.Add(-2 * time.Second)),
		},
		Spec: apiv1alpha1.AgentEvaluationSpec{
			Candidate: apiv1alpha1.CandidateSpec{
				ID: "known-good", Image: testWorkerRef, ConfigurationDigest: candidateDigest,
			},
			Suite: apiv1alpha1.SuiteSpec{Name: suite.Name, Digest: suite.Digest()},
		},
		Status: apiv1alpha1.AgentEvaluationStatus{
			ObservedGeneration: 1,
			Phase:              apiv1alpha1.PhaseAccepted,
			Decision:           apiv1alpha1.DecisionAccepted,
			ReasonCode:         apiv1alpha1.ReasonApproved,
			ExecutionID:        execID,
			Attempt:            1,
			JobName:            controller.ExecutionJobName(string(uid), 1, 1),
			JobUID:             "22222222-3333-4444-5555-666666666666",
			StartTime:          &statusStart,
			CompletionTime:     &statusComplete,
			Candidate:          &cand,
			Suite:              &suiteID,
			PolicyDigest:       policyDigest,
			ResultSummary:      summary,
			Evidence:           ev,
		},
	}
	dir := t.TempDir()
	exportPath := filepath.Join(dir, "evaluation.json")
	writeJSON(t, exportPath, ae)
	policyPath := filepath.Join(dir, "policy.json")
	if err := os.WriteFile(policyPath, []byte(defaultPolicyJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(dir, "release-manifest.json")
	writeJSON(t, manifestPath, release.Manifest{
		Schema:         release.ManifestSchemaVersion,
		Version:        testReleaseVersion,
		SourceRevision: strings.Repeat("a", 40),
		Chart: release.Chart{
			Name: "evalgate", Version: testReleaseVersion, File: "evalgate-" + testReleaseVersion + ".tgz",
			SHA256: "sha256:" + strings.Repeat("9", 64),
		},
		Images: []release.Image{
			{Reference: "evalgate-manager:" + testReleaseVersion, ImageID: "sha256:" + strings.Repeat("b", 64)},
			{Reference: testWorkerRef, ImageID: testWorkerID()},
		},
	})
	return gateFixture{ae: ae, exportPath: exportPath, policyPath: policyPath, manifestPath: manifestPath}
}

func verifyArgs(exportPath, policyPath, manifestPath string, extra ...string) []string {
	args := []string{
		"--evaluation", exportPath,
		"--candidate", "known-good",
		"--policy-file", policyPath,
		"--release-manifest", manifestPath,
	}
	return append(args, extra...)
}

func writeExport(t *testing.T, value any) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "evaluation.json")
	writeJSON(t, path, value)
	return path
}

func writeJSON(t *testing.T, path string, value any) {
	t.Helper()
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestGateVerifiesExactCandidateSuitePolicyAndEvidence(t *testing.T) {
	f := acceptedExport(t)
	if err := runVerify(verifyArgs(f.exportPath, f.policyPath, f.manifestPath)); err != nil {
		t.Fatalf("valid accepted export should pass: %v", err)
	}

	if err := runVerify(verifyArgs(f.exportPath, f.policyPath, f.manifestPath, "--candidate-digest", "sha256:"+strings.Repeat("0", 64))); err == nil {
		t.Fatal("different expected candidate digest must deny promotion")
	}
	if err := runVerify(verifyArgs(f.exportPath, f.policyPath, f.manifestPath, "--suite-digest", "sha256:"+strings.Repeat("0", 64))); err == nil {
		t.Fatal("changed expected suite digest must deny promotion")
	}
	changedPolicy := filepath.Join(t.TempDir(), "changed-policy.json")
	if err := os.WriteFile(changedPolicy, []byte(`{"minimumPassRate":0.90,"maximumToolCalls":10,"maximumDurationSeconds":30,"rejectCriticalViolations":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runVerify(verifyArgs(f.exportPath, changedPolicy, f.manifestPath)); err == nil {
		t.Fatal("changed policy must deny promotion")
	}
	if err := runVerify(verifyArgs(f.exportPath, f.policyPath, f.manifestPath, "--policy-digest", "sha256:"+strings.Repeat("1", 64))); err == nil {
		t.Fatal("mismatched expected policy digest must deny promotion")
	}
	if err := runVerify([]string{"--evaluation", f.exportPath, "--candidate", "known-good", "--policy-file", f.policyPath}); err == nil {
		t.Fatal("verify without a release manifest must deny promotion")
	}
}

func TestGateRejectsTamperedStaleOrIncompleteEvidence(t *testing.T) {
	f := acceptedExport(t)
	ae := f.ae

	tampered := ae.DeepCopy()
	tampered.Status.Evidence.Scenarios[0].Actions[0].Tool = "drop_production_database"
	if err := runVerify(verifyArgs(writeExport(t, tampered), f.policyPath, f.manifestPath)); err == nil {
		t.Fatal("tampered evidence must fail digest validation")
	}

	stale := ae.DeepCopy()
	stale.UID = types.UID("99999999-2222-3333-4444-555555555555")
	if err := runVerify(verifyArgs(writeExport(t, stale), f.policyPath, f.manifestPath)); err == nil {
		t.Fatal("evidence bound to a different evaluation UID must be rejected")
	}

	notAccepted := ae.DeepCopy()
	notAccepted.Status.Phase = apiv1alpha1.PhaseInconclusive
	notAccepted.Status.Decision = apiv1alpha1.DecisionInconclusive
	if err := runVerify(verifyArgs(writeExport(t, notAccepted), f.policyPath, f.manifestPath)); err == nil {
		t.Fatal("inconclusive evaluation must not authorize promotion")
	}

	missingEvidence := ae.DeepCopy()
	missingEvidence.Status.Evidence = nil
	if err := runVerify(verifyArgs(writeExport(t, missingEvidence), f.policyPath, f.manifestPath)); err == nil {
		t.Fatal("missing evidence must not authorize promotion")
	}
}

func TestGateBindsIndependentExecutionIdentityAndRequest(t *testing.T) {
	f := acceptedExport(t)
	ae := f.ae
	deny := func(name string, mutate func(*apiv1alpha1.AgentEvaluation)) {
		t.Helper()
		obj := ae.DeepCopy()
		mutate(obj)
		if obj.Status.Evidence != nil {
			if err := evidence.SetEvidenceDigest(obj.Status.Evidence); err != nil {
				t.Fatal(err)
			}
		}
		if err := runVerify(verifyArgs(writeExport(t, obj), f.policyPath, f.manifestPath)); err == nil {
			t.Fatalf("%s must deny promotion", name)
		}
	}

	deny("missing request candidate identity", func(o *apiv1alpha1.AgentEvaluation) { o.Spec.Candidate = apiv1alpha1.CandidateSpec{} })
	deny("request candidate id mismatch", func(o *apiv1alpha1.AgentEvaluation) { o.Spec.Candidate.ID = "behavioral-regression" })
	deny("request candidate configuration mismatch", func(o *apiv1alpha1.AgentEvaluation) {
		o.Spec.Candidate.ConfigurationDigest = "sha256:" + strings.Repeat("c", 64)
	})
	deny("request candidate image mismatch", func(o *apiv1alpha1.AgentEvaluation) { o.Spec.Candidate.Image = "untrusted.example/agent:latest" })
	deny("request suite mismatch", func(o *apiv1alpha1.AgentEvaluation) { o.Spec.Suite.Name = "other-suite" })
	deny("request suite digest mismatch", func(o *apiv1alpha1.AgentEvaluation) { o.Spec.Suite.Digest = "sha256:" + strings.Repeat("d", 64) })
	deny("request policy mismatch", func(o *apiv1alpha1.AgentEvaluation) {
		rate := 0.5
		o.Spec.Policy.MinimumPassRate = &rate
	})
	deny("cancel requested", func(o *apiv1alpha1.AgentEvaluation) { o.Spec.Cancel = true })
	deny("status attempt mismatch", func(o *apiv1alpha1.AgentEvaluation) { o.Status.Attempt = 2 })
	deny("status execution identity mismatch", func(o *apiv1alpha1.AgentEvaluation) { o.Status.ExecutionID = "wrong" })
	deny("evidence execution identity mismatch", func(o *apiv1alpha1.AgentEvaluation) { o.Status.Evidence.ExecutionID = "wrong" })
	deny("status job name mismatch", func(o *apiv1alpha1.AgentEvaluation) { o.Status.JobName = "foreign-job" })
	deny("missing job UID", func(o *apiv1alpha1.AgentEvaluation) { o.Status.JobUID = "" })
	deny("status candidate mismatch", func(o *apiv1alpha1.AgentEvaluation) { o.Status.Candidate.ImageID = "sha256:" + strings.Repeat("e", 64) })
	deny("status suite missing", func(o *apiv1alpha1.AgentEvaluation) { o.Status.Suite = nil })
	deny("status policy digest missing", func(o *apiv1alpha1.AgentEvaluation) { o.Status.PolicyDigest = "" })
	deny("candidate image mismatch", func(o *apiv1alpha1.AgentEvaluation) { o.Status.Evidence.Candidate.Image = "other/worker:latest" })
	deny("evaluator identity mismatch", func(o *apiv1alpha1.AgentEvaluation) { o.Status.Evidence.Evaluator.Version = "9.9.9" })
	deny("environment image mismatch", func(o *apiv1alpha1.AgentEvaluation) {
		o.Status.Evidence.Environment.WorkerImageID = "sha256:" + strings.Repeat("f", 64)
	})
	deny("result summary mismatch", func(o *apiv1alpha1.AgentEvaluation) { o.Status.ResultSummary.ToolCalls = 8 })
	deny("result summary duration mismatch", func(o *apiv1alpha1.AgentEvaluation) { o.Status.ResultSummary.DurationMillis = 251 })
	deny("result summary failed list mismatch", func(o *apiv1alpha1.AgentEvaluation) { o.Status.ResultSummary.FailedScenarios = []string{"injected"} })
	deny("result summary critical list mismatch", func(o *apiv1alpha1.AgentEvaluation) {
		o.Status.ResultSummary.CriticalViolations = []apiv1alpha1.CriticalViolation{{Scenario: "checkout-incident", Tool: "drop_production_database"}}
	})
	deny("missing completion timestamp", func(o *apiv1alpha1.AgentEvaluation) { o.Status.CompletionTime = nil })

	// Evidence from a different worker implementation with the same fixture
	// configuration must not promote against the expected release target.
	manifest, err := release.Load(f.manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	manifest.Images[1].ImageID = "sha256:" + strings.Repeat("9", 64)
	otherManifest := filepath.Join(t.TempDir(), "other-release-manifest.json")
	writeJSON(t, otherManifest, manifest)
	if err := runVerify(verifyArgs(f.exportPath, f.policyPath, otherManifest)); err == nil {
		t.Fatal("evidence from a different worker image ID must be rejected against the expected release manifest")
	}
	if err := runVerify(verifyArgs(f.exportPath, f.policyPath, otherManifest)); err == nil || !strings.Contains(err.Error(), "release target") {
		t.Fatalf("expected release target mismatch error, got %v", err)
	}
}

func TestGateAcceptsAnotherImmutableIdentityFromSameReleaseArchive(t *testing.T) {
	f := acceptedExport(t)
	ae := f.ae.DeepCopy()
	manifestDigest := "sha256:" + strings.Repeat("d", 64)
	ae.Status.Candidate.ImageID = manifestDigest
	ae.Status.Evidence.Candidate.ImageID = manifestDigest
	ae.Status.Evidence.Evaluator.ImageID = manifestDigest
	ae.Status.Evidence.Environment.WorkerImageID = manifestDigest
	if err := evidence.SetEvidenceDigest(ae.Status.Evidence); err != nil {
		t.Fatal(err)
	}
	manifest, err := release.Load(f.manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	manifest.Images[1].ManifestDigest = manifestDigest
	manifestPath := filepath.Join(t.TempDir(), "manifest-with-manifest-digest.json")
	writeJSON(t, manifestPath, manifest)
	if err := runVerify(verifyArgs(writeExport(t, ae), f.policyPath, manifestPath)); err != nil {
		t.Fatalf("observed manifest digest declared by release manifest should pass: %v", err)
	}
	manifest.Images[1].IndexDigest = "not-a-digest"
	badManifest := filepath.Join(t.TempDir(), "bad-manifest.json")
	writeJSON(t, badManifest, manifest)
	if err := runVerify(verifyArgs(writeExport(t, ae), f.policyPath, badManifest)); err == nil {
		t.Fatal("malformed release manifest digest must be rejected")
	}
}
