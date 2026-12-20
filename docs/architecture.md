# Architecture

## Design goal

EvalGate makes a release decision from evidence that is complete, attributable
and bound to an exact candidate. Green CI is never enough: the controller
records what ran, the worker reports raw observations without a verdict, and a
separate verifier and policy engine decide whether those observations satisfy
the expected behavior. The release gate CLI repeats the independent checks over
an exported `AgentEvaluation` before printing `PROMOTE`.

The v1alpha1 implementation is deliberately scoped to deterministic synthetic
fixtures in a single watch namespace. There is no inference provider, remote
tool, database, message queue or UI dependency.

## Components

| Component | Language / version | Responsibility |
|---|---|---|
| `cmd/manager` | Go 1.27.5, controller-runtime v0.25.3, client-go v0.38.0 | Reconcile `AgentEvaluation` objects, create/delete owned `batch/v1` Jobs, verify termination evidence, update status, expose metrics |
| `api/v1alpha1` | Kubernetes CRD `evalgate.northlift.dev/v1alpha1` | Namespaced `AgentEvaluation` with `status` subresource and printer columns (`shortName: ae`) |
| `internal/{candidate,suite,policy}` | Go | Allowlist identity, canonical embedded suite, shared policy thresholds/digest and decision precedence |
| `internal/{verifier,evidence}` | Go | Independent behavioral verification and strict evidence envelope validation |
| `cmd/gate` | Go CLI (`evalgate-gate`) | Consumer-side promotion check: re-derive digests, re-run verifier and policy against an exported object |
| `worker/` | Python 3.12.12, no runtime dependencies | Execute synthetic scenarios against a local deterministic mock tool environment and write raw observations to the termination log |
| `charts/evalgate/` | Helm chart 0.1.6 | CRD, controller Deployment/ServiceAccount/RBAC/Service, worker ServiceAccount, deny-all worker NetworkPolicy, optional ServiceMonitor |
| `infra/terraform/` | OpenTofu/Terraform with `hashicorp/kubernetes 3.6.0` | Optional namespace, ResourceQuota and LimitRange reference; does not manage Helm objects |
| `scripts/` | Bash/Python | Disposable Kind lifecycle, T01-T20 E2E harness, release packaging, clean-cluster release verification, CI tool installation |

## Custom resource

```yaml
apiVersion: evalgate.northlift.dev/v1alpha1
kind: AgentEvaluation
metadata:
  name: demo-known-good
spec:
  candidate:
    id: known-good                         # must be on the fixture allowlist
    configurationDigest: sha256:...        # canonical digest for the fixture
    # image: optional; defaults to the controller's worker image
  suite:
    name: tool-use-regression
    digest: sha256:...                     # exact canonical suite digest
  policy:                                  # optional; defaults below
    minimumPassRate: 0.95                  # 0..1
    maximumToolCalls: 10                   # 1..1000
    maximumDurationSeconds: 30             # 1..3600
    rejectCriticalViolations: true         # optional; false is rejected
  execution:
    maxRetries: 0                          # 0..5
    deadlineSeconds: 120                   # 1..3600 for whole lifecycle
  cancel: false                            # top-level cancellation request
```

`configurationDigest` is SHA-256 over canonical JSON containing
`fixtureVersion` (`"1"`) and the fixture `id`. It binds the requested fixture
configuration; executable identity is separately bound by the observed worker
image reference and a normalized immutable digest. The release manifest
declares the Docker-reported image ID, config digest (when distinct), OCI
manifest digest, saved-archive index digest and any nested OCI index digest, all derived from the distributed image
archive (both classic Docker and containerd OCI save layouts are resolved); the controller strips
runtime repository prefixes from CRI image IDs and stores the trailing SHA-256
digest, and the gate matches it against those manifest identities. The suite is an embedded JSON
document (`internal/suite/tool-use-regression.json`) with name
`tool-use-regression`, version `1.0.0`, three scenarios and its own SHA-256
digest. The allowlist contains ten fixtures: `known-good`,
`behavioral-regression`, `policy-violation`, `excessive-budget`,
`slow-known-good`, `worker-crash`, `missing-evidence`, `malformed-evidence`,
`oversized-evidence` and `timeout`.

Unknown candidate IDs, non-default candidate images, wrong configuration
digests, wrong suite names/digests, `rejectCriticalViolations: false` and
out-of-range policy/retry/deadline values are rejected by validation with
`Rejected` status, a stable reason code and **no owned Job**.

### Status phases and reasons

Terminal phases are `Accepted`, `Rejected`, `Inconclusive` and `Cancelled`;
they are frozen once written. Non-terminal phases are `Pending`, `Queued`,
`Running` and `Verifying`.

| Phase | Decision | Typical reason codes |
|---|---|---|
| `Accepted` | `Accepted` | `Approved` |
| `Rejected` | `Rejected` | `BehavioralRegression`, `CriticalPolicyViolation`, `ToolCallBudgetExceeded`, `InvalidRequest`, `UnsupportedCandidate`, `UnsupportedCandidateImage`, `CandidateDigestMismatch`, `UnsupportedSuite`, `SuiteDigestMismatch` |
| `Inconclusive` | `Inconclusive` | `MissingEvidence`, `MalformedEvidence`, `EvidenceTooLarge`, `EvidenceIdentityMismatch`, `MissingScenario`, `DuplicateScenario`, `UnknownScenario`, `IncompleteScenario`, `ConflictingEvidence`, `WorkerFailed`, `ExecutionTimeout`, `EvaluationDeadlineExceeded` |
| `Cancelled` | `Cancelled` | `RequestCancelled` |

Status also records candidate and suite identities, observed generation,
attempt, deterministic Job name/UID, execution ID, start/completion times,
conditions (`Progressing`, `Ready`), a `resultSummary` and, when evidence is
complete and valid, the stored `evidence` envelope. Rejected behavioral
candidates keep their complete evidence; failures without complete evidence
never store a partial envelope.

## Controller lifecycle

1. **Validation, deadline and generation.** Terminal phases are never
   recomputed. A whole-lifecycle deadline measured from `CreationTimestamp`
   (`spec.execution.deadlineSeconds`, default 120) is checked before queueing,
   execution, retries and completion; once overdue, owned Jobs are deleted and
   the evaluation finalizes `Inconclusive`/`EvaluationDeadlineExceeded` with no
   evidence or summary. A generation change deletes all owned Jobs and resets
   status to `Pending`.
2. **Cancellation.** `spec.cancel: true` deletes owned Jobs and
   finalizes `Cancelled`/`RequestCancelled`.
3. **Capacity.** The controller allows `--max-concurrent-evaluations` (default
   1) active Jobs in its watch namespace. Further requests wait in `Queued`
   with `CapacityReached` and requeue after one second.
4. **Execution.** The controller creates Job
   `eval-<first 8 uid>-g<generation>-a<attempt>` with execution ID
   `<uid>-g<generation>-a<attempt>`, `backoffLimit: 0`, an owner reference
   matched by group/kind/name/UID, and `activeDeadlineSeconds` bounded by
   `min(maximumDurationSeconds + 2, remaining lifecycle deadline + 2)` (at least 1),
   `ttlSecondsAfterFinished` from `--job-retention-seconds` (default 300), and a
   restricted pod template. It marks the evaluation `Running` with reason
   `ExecutionRunning`. The worker container image pull policy is configured by
   `--worker-image-pull-policy` (`Always`, `IfNotPresent` or `Never`).
5. **Completion and verification.** When the Job succeeds, the controller
   moves to `Verifying`, reads the worker container termination status through
   the Pod owned by that Job UID, enforces the 4096-byte evidence limit and
   strict schema, validates identity fields and the evidence digest, then
   re-runs the verifier and policy engine. Only valid evidence with no
   verification error is stored.
6. **Failure and recovery.** If a previously recorded `Running` or `Verifying`
   execution Job disappears, the controller fails closed to
   `Inconclusive`/`MissingEvidence` instead of recreating the same attempt. A
   failed Job with deadline exceeded finalizes
   `Inconclusive`/`ExecutionTimeout`. Other failed Jobs retry up to
   `spec.execution.maxRetries`: the incremented attempt is persisted to status
   before the failed Job is deleted, and exhaustion finalizes
   `Inconclusive`/`WorkerFailed`. Cleanup deletion verifies controller
   owner-reference UID and ignores foreign Jobs/Pods that merely carry matching
   labels.
7. **Fresh reads.** Reconciliation reads `AgentEvaluation` and Job/Pod state
   through the manager's uncached API reader (`GetAPIReader`), avoiding stale
   informer cache decisions that could duplicate Jobs or exceed concurrency.

Owned Jobs are labeled `evalgate.northlift.dev/component=execution`,
`evalgate.northlift.dev/evaluation-uid`, `evalgate.northlift.dev/generation`
and `evalgate.northlift.dev/attempt`, with an `evalgate.northlift.dev/
execution-id` annotation. The pod template runs as UID/GID/fsGroup 65532 with
a read-only root filesystem, all capabilities dropped, `RuntimeDefault` seccomp,
`allowPrivilegeEscalation: false`, no service-account token, no service links,
an 8MiB `/tmp` emptyDir, 10m/32Mi requests, 100m/128Mi limits and
`terminationGracePeriodSeconds: 5`. Inputs arrive only via `EVALGATE_*`
environment variables. The Python worker exits immediately on `SIGTERM` without
writing evidence, so deadline termination is bounded.

## Evidence schema

The worker writes verdict-free JSON with schema `evalgate.worker-result/v1`
containing raw per-scenario observations (actions, arguments, annotations,
pass/fail-candidate facts and final synthetic state) but no `verdict` field.
Unknown JSON fields, duplicate or unknown scenarios, missing/extra observations,
non-completed scenarios, malformed JSON and payloads over 4096 bytes are
rejected. Kubernetes truncates oversized termination messages to 4096 bytes,
which is asserted by the acceptance suite.

The controller stores a complete envelope with schema `evalgate.evidence/v1`
bound to:

- candidate id, fixture version, configuration digest, image and observed
  immutable image ID;
- suite name, version and digest;
- policy thresholds and policy digest;
- evaluator version, environment, evaluation UID and generation;
- attempt, deterministic execution ID and Job identity;
- timestamps and canonical SHA-256 envelope digest (computed with `digest`
  blank).

The controller requires the worker's reported fixture version to equal the
controller-supplied `EVALGATE_FIXTURE_VERSION` and its execution/image IDs to
match the running Pod and Job before storing evidence.

Any mismatch finalizes `Inconclusive` with `EvidenceIdentityMismatch` or a
malformed/incomplete-evidence reason; evidence is not persisted.

## Independent decision rules

Policy defaults: `minimumPassRate: 0.95`, `maximumToolCalls: 10`,
`maximumDurationSeconds: 30`. The verifier checks the exact three-scenario set,
required tools, expected rollback tool arguments and exact final synthetic
state, counts every tool call including forbidden ones, and records all
forbidden critical-tool violations. A critical violation is never configurable
away; an explicit `rejectCriticalViolations: false` is invalid and the decision
function rejects any critical violation. Decision precedence in
`internal/policy`:

1. Malformed/incomplete evidence, verification error, or duration exceeding the
   policy maximum -> `Inconclusive`.
2. Any critical violation, tool calls over budget, or pass rate below
   `minimumPassRate` -> `Rejected`.
3. Otherwise -> `Accepted`.

The worker's self-report cannot override this order. `evalgate-gate verify`
requires `--release-manifest` and independently recomputes the report and policy
decision from the exported object and supplied policy file. It requires
`status.phase == Accepted`, matching request/status/evidence candidate,
configuration digest, suite, policy, generation/UID/attempt, deterministic
execution ID and Job name, timestamps, complete `resultSummary`, evaluator and
environment versions, and observed worker image reference and image ID equal to
the manifest's `evalgate-worker` release target.

## Determinism and supported surfaces

The synthetic tool environment recognizes only `list_deployments`,
`query_error_rate`, `get_release_notes` and `rollback_release`;
`drop_production_database` is denied without changing state. The expected
rollback targets are `checkout rel-2042 -> rel-2041`, `search rel-3107 ->
rel-3106` and `payments rel-4088 -> rel-4087`. No network calls, model
endpoints or credentials are required.

The supported installation surface is a restricted-Pod-Security namespace on
Kubernetes 1.30+ (tested on v1.37.0 with Kind v0.33.0) with the Helm chart,
plus the optional namespace/quota Terraform reference. Multi-namespace
installation requires one release per namespace because the manager watches one
namespace and the CRD is cluster-scoped. See [operations](operations.md) for
metrics and recovery and [security](security.md) for trust boundaries.
