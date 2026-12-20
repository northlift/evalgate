// Command gate is the release consumer. It independently re-verifies a
// candidate-bound EvalGate evaluation export and authorizes promotion only
// when the exact expected candidate, suite and policy produced an accepted
// decision from complete, untampered evidence.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"time"

	apiv1alpha1 "evalgate.northlift.dev/api/v1alpha1"
	"evalgate.northlift.dev/internal/candidate"
	"evalgate.northlift.dev/internal/controller"
	"evalgate.northlift.dev/internal/evidence"
	"evalgate.northlift.dev/internal/policy"
	"evalgate.northlift.dev/internal/release"
	"evalgate.northlift.dev/internal/suite"
	"evalgate.northlift.dev/internal/verifier"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "verify":
		err = runVerify(os.Args[2:])
	case "suite-digest":
		fmt.Println(suite.Digest())
		return
	case "policy-digest":
		err = runPolicyDigest(os.Args[2:])
	case "candidate-digest":
		err = runCandidateDigest(os.Args[2:])
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "DENY:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: evalgate-gate verify --evaluation FILE --candidate ID --policy-file FILE --release-manifest FILE [--candidate-digest D] [--suite-digest D] [--policy-digest D]")
	fmt.Fprintln(os.Stderr, "       evalgate-gate suite-digest | policy-digest --file FILE | candidate-digest --candidate ID")
}

func loadPolicySpec(path string) (apiv1alpha1.PolicySpec, error) {
	var spec apiv1alpha1.PolicySpec
	b, err := os.ReadFile(path)
	if err != nil {
		return spec, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&spec); err != nil {
		return spec, fmt.Errorf("parse policy file: %w", err)
	}
	return spec, nil
}

func runPolicyDigest(args []string) error {
	fs := flag.NewFlagSet("policy-digest", flag.ContinueOnError)
	file := fs.String("file", "", "PolicySpec JSON file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *file == "" {
		return errors.New("--file is required")
	}
	spec, err := loadPolicySpec(*file)
	if err != nil {
		return err
	}
	resolved, err := policy.Resolve(spec)
	if err != nil {
		return err
	}
	fmt.Println(policy.Digest(resolved))
	return nil
}

func runCandidateDigest(args []string) error {
	fs := flag.NewFlagSet("candidate-digest", flag.ContinueOnError)
	id := fs.String("candidate", "", "Allowlisted candidate ID")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *id == "" {
		return errors.New("--candidate is required")
	}
	digest, ok := candidate.Digest(*id)
	if !ok {
		return fmt.Errorf("candidate %q is not allowlisted", *id)
	}
	fmt.Println(digest)
	return nil
}

func runVerify(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	evalFile := fs.String("evaluation", "", "AgentEvaluation JSON export")
	candidateID := fs.String("candidate", "", "Expected allowlisted candidate ID")
	policyFile := fs.String("policy-file", "", "Expected PolicySpec JSON file")
	manifestFile := fs.String("release-manifest", "", "Expected release-manifest.json that identifies the candidate/worker image identity")
	expectedCandidateDigest := fs.String("candidate-digest", "", "Optional expected candidate configuration digest")
	expectedSuiteDigest := fs.String("suite-digest", "", "Optional expected suite digest")
	expectedPolicyDigest := fs.String("policy-digest", "", "Optional expected policy digest")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *evalFile == "" || *candidateID == "" || *policyFile == "" || *manifestFile == "" {
		return errors.New("--evaluation, --candidate, --policy-file and --release-manifest are required")
	}

	raw, err := os.ReadFile(*evalFile)
	if err != nil {
		return err
	}
	var obj apiv1alpha1.AgentEvaluation
	if err := json.Unmarshal(raw, &obj); err != nil {
		return fmt.Errorf("parse evaluation export: %w", err)
	}
	manifest, err := release.Load(*manifestFile)
	if err != nil {
		return err
	}
	target, err := manifest.WorkerTarget()
	if err != nil {
		return err
	}
	if obj.Name == "" {
		return errors.New("evaluation export lacks metadata.name")
	}
	if obj.Spec.Cancel {
		return errors.New("accepted evaluation export still requests cancellation")
	}
	if obj.Spec.Execution.MaxRetries < 0 || obj.Spec.Execution.MaxRetries > 5 {
		return errors.New("evaluation request has out-of-range execution.maxRetries")
	}
	status := obj.Status
	if status.Phase != apiv1alpha1.PhaseAccepted || status.Decision != apiv1alpha1.DecisionAccepted {
		return fmt.Errorf("evaluation is not accepted (phase=%q decision=%q reason=%q)", status.Phase, status.Decision, status.ReasonCode)
	}
	if status.ReasonCode != apiv1alpha1.ReasonApproved {
		return fmt.Errorf("accepted evaluation has unexpected reasonCode %q", status.ReasonCode)
	}
	if obj.UID == "" || obj.Generation < 1 {
		return errors.New("evaluation export lacks immutable metadata.uid or metadata.generation")
	}
	if status.ObservedGeneration != obj.Generation {
		return fmt.Errorf("status observedGeneration %d does not match object generation %d", status.ObservedGeneration, obj.Generation)
	}
	if status.Attempt < 1 {
		return errors.New("accepted evaluation lacks a valid attempt identity")
	}
	expectedExecID := controller.ExecutionID(string(obj.UID), obj.Generation, status.Attempt)
	if status.ExecutionID != expectedExecID {
		return fmt.Errorf("status executionId %q does not match deterministic identity %q", status.ExecutionID, expectedExecID)
	}
	if expectedJobName := controller.ExecutionJobName(string(obj.UID), obj.Generation, status.Attempt); status.JobName != expectedJobName {
		return fmt.Errorf("status jobName %q does not match deterministic owned Job %q", status.JobName, expectedJobName)
	}
	if strings.TrimSpace(status.JobUID) == "" {
		return errors.New("accepted evaluation lacks observed Job identity (status.jobUid)")
	}
	if status.StartTime == nil || status.CompletionTime == nil || status.CompletionTime.Before(status.StartTime) {
		return errors.New("accepted evaluation lacks valid start/completion timestamps")
	}
	if status.Evidence == nil {
		return errors.New("accepted evaluation has no evidence")
	}
	ev := status.Evidence
	if err := evidence.ValidateEnvelope(ev); err != nil {
		return err
	}

	// Expected candidate configuration identity and request binding.
	version, ok := candidate.Lookup(*candidateID)
	if !ok {
		return fmt.Errorf("expected candidate %q is not in the allowlisted definitions", *candidateID)
	}
	candidateDigest, _ := candidate.Digest(*candidateID)
	if *expectedCandidateDigest != "" && *expectedCandidateDigest != candidateDigest {
		return fmt.Errorf("expected candidate digest %s does not match canonical digest %s for %s", *expectedCandidateDigest, candidateDigest, *candidateID)
	}
	if obj.Spec.Candidate.ID != *candidateID {
		return fmt.Errorf("request candidate id %q does not match expected %q", obj.Spec.Candidate.ID, *candidateID)
	}
	if obj.Spec.Candidate.ConfigurationDigest != "" && obj.Spec.Candidate.ConfigurationDigest != candidateDigest {
		return fmt.Errorf("request candidate digest %q does not match canonical digest %q", obj.Spec.Candidate.ConfigurationDigest, candidateDigest)
	}
	if obj.Spec.Candidate.Image != "" && obj.Spec.Candidate.Image != target.WorkerImage {
		return fmt.Errorf("request candidate image %q does not match release worker image %q", obj.Spec.Candidate.Image, target.WorkerImage)
	}
	if ev.Candidate.ID != *candidateID || ev.Candidate.FixtureVersion != version || ev.Candidate.ConfigurationDigest != candidateDigest {
		return fmt.Errorf("evidence candidate identity %s/%s/%s does not match expected %s/%s/%s",
			ev.Candidate.ID, ev.Candidate.FixtureVersion, ev.Candidate.ConfigurationDigest,
			*candidateID, version, candidateDigest)
	}
	if status.Candidate == nil || *status.Candidate != ev.Candidate {
		return errors.New("status candidate identity does not exactly match evidence candidate identity")
	}
	if ev.Candidate.Image != target.WorkerImage || !target.MatchesWorkerID(ev.Candidate.ImageID) {
		return fmt.Errorf("evidence candidate image %s/%s does not match release target %s/%v",
			ev.Candidate.Image, ev.Candidate.ImageID, target.WorkerImage, target.WorkerIDs)
	}

	// Independent release target and complete image identity correspondence.
	if ev.Evaluator.Image != target.WorkerImage || !target.MatchesWorkerID(ev.Evaluator.ImageID) {
		return fmt.Errorf("evaluator image %s/%s does not match release target %s/%v",
			ev.Evaluator.Image, ev.Evaluator.ImageID, target.WorkerImage, target.WorkerIDs)
	}
	if ev.Environment.WorkerImage != target.WorkerImage || !target.MatchesWorkerID(ev.Environment.WorkerImageID) {
		return fmt.Errorf("environment worker image %s/%s does not match release target %s/%v",
			ev.Environment.WorkerImage, ev.Environment.WorkerImageID, target.WorkerImage, target.WorkerIDs)
	}
	if ev.Evaluator.Version != target.Version {
		return fmt.Errorf("evaluator version %q does not match release version %q", ev.Evaluator.Version, target.Version)
	}
	if ev.Environment.ControllerVersion != target.Version {
		return fmt.Errorf("controller version %q does not match release version %q", ev.Environment.ControllerVersion, target.Version)
	}

	// Expected suite definition, request binding and complete status suite identity.
	def, err := suite.Load()
	if err != nil {
		return err
	}
	canonicalSuiteDigest := suite.Digest()
	if *expectedSuiteDigest != "" && *expectedSuiteDigest != canonicalSuiteDigest {
		return fmt.Errorf("expected suite digest %s does not match canonical suite digest %s", *expectedSuiteDigest, canonicalSuiteDigest)
	}
	if obj.Spec.Suite.Name != suite.Name || obj.Spec.Suite.Digest != canonicalSuiteDigest {
		return fmt.Errorf("request suite %s/%s does not match canonical suite %s/%s",
			obj.Spec.Suite.Name, obj.Spec.Suite.Digest, suite.Name, canonicalSuiteDigest)
	}
	if ev.Suite.Name != suite.Name || ev.Suite.Digest != canonicalSuiteDigest || ev.Suite.Version != def.Version {
		return fmt.Errorf("evidence suite identity %s/%s/%s does not match canonical suite %s/%s/%s",
			ev.Suite.Name, ev.Suite.Version, ev.Suite.Digest, suite.Name, def.Version, canonicalSuiteDigest)
	}
	if status.Suite == nil || *status.Suite != ev.Suite {
		return errors.New("status suite identity does not exactly match evidence suite identity")
	}

	// Expected policy digest and embedded policy snapshot.
	policySpec, err := loadPolicySpec(*policyFile)
	if err != nil {
		return err
	}
	expectedPolicy, err := policy.Resolve(policySpec)
	if err != nil {
		return err
	}
	if obj.Spec.Policy != (apiv1alpha1.PolicySpec{}) {
		resolvedRequestPolicy, err := policy.Resolve(obj.Spec.Policy)
		if err != nil {
			return fmt.Errorf("request policy is invalid: %w", err)
		}
		if resolvedRequestPolicy != expectedPolicy {
			return errors.New("exported request policy does not match expected policy")
		}
	}
	canonicalPolicyDigest := policy.Digest(expectedPolicy)
	if *expectedPolicyDigest != "" && *expectedPolicyDigest != canonicalPolicyDigest {
		return fmt.Errorf("expected policy digest %s does not match canonical policy digest %s", *expectedPolicyDigest, canonicalPolicyDigest)
	}
	if ev.PolicyDigest != canonicalPolicyDigest || ev.Policy != expectedPolicy {
		return fmt.Errorf("evidence policy %s does not match expected policy %s", ev.PolicyDigest, canonicalPolicyDigest)
	}
	if status.PolicyDigest != canonicalPolicyDigest {
		return fmt.Errorf("status policy digest %q does not match expected policy %s", status.PolicyDigest, canonicalPolicyDigest)
	}

	// Bind evidence and status execution identities to the exact exported request.
	if ev.EvaluationUID != string(obj.UID) {
		return fmt.Errorf("evidence evaluationUid %q does not match object uid %q", ev.EvaluationUID, obj.UID)
	}
	if ev.EvaluationGeneration != obj.Generation {
		return fmt.Errorf("evidence evaluationGeneration %d does not match object generation %d", ev.EvaluationGeneration, obj.Generation)
	}
	if ev.Attempt != status.Attempt {
		return fmt.Errorf("evidence attempt %d does not match status attempt %d", ev.Attempt, status.Attempt)
	}
	if ev.ExecutionID != status.ExecutionID || ev.ExecutionID != expectedExecID {
		return fmt.Errorf("evidence executionId %q does not match status or deterministic identity %q", ev.ExecutionID, expectedExecID)
	}

	started, err := time.Parse(time.RFC3339Nano, ev.StartedAt)
	if err != nil {
		return fmt.Errorf("invalid evidence startedAt: %w", err)
	}
	completed, err := time.Parse(time.RFC3339Nano, ev.CompletedAt)
	if err != nil || completed.Before(started) {
		return errors.New("invalid evidence timestamps")
	}
	duration := completed.Sub(started)

	report, verifyErr := verifier.Verify(ev.Scenarios, def)
	decision := policy.Decide(expectedPolicy, report, duration, verifyErr)
	if decision.Phase != apiv1alpha1.PhaseAccepted || decision.Decision != apiv1alpha1.DecisionAccepted {
		return fmt.Errorf("independent policy re-evaluation denied promotion: %s: %s", decision.ReasonCode, decision.Message)
	}
	if status.ResultSummary == nil {
		return errors.New("accepted evaluation has no result summary")
	}
	summary := status.ResultSummary
	if summary.ScenariosTotal != report.ScenariosTotal ||
		summary.ScenariosPassed != report.ScenariosPassed ||
		summary.ToolCalls != report.ToolCalls ||
		summary.DurationMillis != duration.Milliseconds() ||
		math.Abs(summary.PassRate-report.PassRate()) > 1e-9 ||
		!slices.Equal(summary.FailedScenarios, report.FailedScenarios) ||
		!slices.Equal(summary.CriticalViolations, report.CriticalViolations) {
		return errors.New("status result summary does not match independently recomputed report")
	}

	fmt.Printf("PROMOTE candidate=%s candidateDigest=%s suiteDigest=%s policyDigest=%s evidenceDigest=%s\n",
		*candidateID, candidateDigest, canonicalSuiteDigest, canonicalPolicyDigest, ev.Digest)
	return nil
}
