# Verification and release gates (v0.1.8)

Every capability claimed for EvalGate is tied to an executable check. Exact
revision, run IDs and measurements live in GitHub Actions and release assets;
this page describes the reproducible checks rather than substituting prose for
proof.

## Verification layers

1. **Static/unit checks:** `make ci`, `go test -race ./...`, worker pytest and
   image-archive tests. Coverage includes strict JSON duplicate/unknown/omitted
   field rejection, verifier malformed-observation fail-closed checks, policy
   critical-violation rejection and threshold messages, release-manifest
   revision/chart/manager/worker validation, archive identity matching (no
   fallback), controller execution intent, Job replacement/missing-Job
   fail-closed, retry/cancel delete interruption, UID preconditions, remaining
   lifecycle deadline, Job construction/security context/resource bounds and
   gate identity/timestamp/budget/equality tests.
2. **Disposable Kind acceptance (`./scripts/e2e.sh`):** builds exact images,
   saves them once and imports the exact archives with `kind load image-archive`,
   uses project-confined kubeconfig and
   ownership marker, and exercises T01-T20 plus repeated measurements, resource
   sampling, metrics, TTL/owner cleanup and foreign-resource isolation.
3. **Public GitHub Actions tag workflow:** static/unit/race, hosted Kind
   T01-T20, packaging from the clean tagged revision, fresh-Kind release
   verification, public release publication, then **post-publication
   verification** that downloads only the public release assets, scans them,
   verifies checksums and installs/verifies them on another fresh Kind cluster
   before attaching `post-publication-verification.json` and
   `post-publication-verification-exports.tgz`.

Independent audits of v0.1.0 through v0.1.7 returned PARTIAL. v0.1.4 rejected
optimized Python (`-O`/`PYTHONOPTIMIZE`) with negative tests, recorded and
rechecked disposable cluster identity before public cleanup, and removed stale
local receipts. v0.1.5 made cleanup discovery errors fail closed and the README
initial download block strict. v0.1.6 made creation/cleanup discovery errors
fail closed and anchored kubeconfig symlinks to the physical project root.
v0.1.7 required explicit `DOCKER_HOST` before the first Kind call, cleared
`DOCKER_CONTEXT`, recorded the Docker host with cluster identity and required
it in cleanup. v0.1.8 closes the remaining environment-selection findings:
shared setup and both README lifecycle blocks reject non-Docker
`KIND_EXPERIMENTAL_PROVIDER` values and explicitly select the Docker provider;
standalone cleanup repeats Helm API/credential/context/namespace override
clearing before Helm; extracted-README tests prove conflicting provider and
Helm overrides cannot reach Kind or Helm calls. Prior scanner/history/evidence/
docs/private-draft repairs remain in place. An internal read-only
conformance check of immutable v0.1.8 found no remaining release-blocking
defects. Publicly verifiable evidence is hosted tag CI run
[50622156309](https://github.com/northlift/evalgate/actions/runs/50622156309)
and the published `release-verification.json` and
`post-publication-verification.json` release assets; this is not a third-party
security certification. The tag workflow and attached receipts—not this
file—remain the authoritative evidence.

## T01-T20 matrix

| ID | Requirement | Automated check |
|---|---|---|
| T01 | Valid request creates owned workload and records lifecycle | Deterministic Job/owner labels/annotations and Job UID bound in status and evidence (`jobUid`) |
| T02 | Known-good accepted | `Accepted`/`Approved`, 3/3 scenarios, 9 calls, complete evidence, gate `PROMOTE` |
| T03 | Regressed agent rejected | `Rejected`/`BehavioralRegression`, forged acceptance and promotion denied |
| T04 | Critical violation always rejects | Forbidden tool denied/recorded, `Rejected`/`CriticalPolicyViolation`, gate denies |
| T05 | Missing evidence cannot accept | `Inconclusive`/`MissingEvidence`, no evidence, gate denies |
| T06 | Malformed/truncated evidence cannot accept | malformed and oversized 4096-byte truncation terminate `Inconclusive` without evidence; strict parser rejects duplicates/unknown/omitted fields |
| T07 | Configuration identity binding | Mismatched candidate digest/image denied; new request rejected with zero Jobs |
| T08 | Policy/suite identity binding | Changed policy file/policy digest/suite digest denied; requests enforce validation |
| T09 | Controller restart during active execution | Recovers/continues once; missing recorded intent/Job or replaced Job UID fails closed without adopting replacement |
| T10 | Restart after Job completion | Finalizes once from completed Job/evidence; gate verifies |
| T11 | Deadlines bounded | Timeout Job terminates promptly; whole-lifecycle `deadlineSeconds` from CreationTimestamp bounds queueing/retries/execution and is rechecked before verification; separate T11-lifecycle expects `EvaluationDeadlineExceeded` |
| T12 | Worker crash bounded retries | At most configured retries; `Inconclusive`/`WorkerFailed` |
| T13 | Cancellation/deletion cleanup | `spec.cancel` deletes owned Jobs before finalizing `Cancelled`; deleting a running evaluation cascades cleanup with no late acceptance; delete preconditions/UID |
| T14 | Duplicate events do not duplicate workload | One owned Job reused; foreign labeled Job/Pod never adopted/counted/deleted/trusted |
| T15 | Concurrency bound | Capacity 1 queues second request; never more than one active Job |
| T16 | Recreate name does not reuse evidence | New UID/evidence; mixed old evidence denied |
| T17 | Unsupported configurations rejected without workload | Unsupported candidate/image/digests/suite, `rejectCriticalViolations:false`, invalid retries/deadline rejected with zero Jobs; CRD schema checked |
| T18 | Clean install | Packaged chart installs restricted namespace/CRD/RBAC/NetworkPolicy/controller/worker SA; configured pull policy/version verified |
| T19 | Uninstall, controlled restoration, reinstall | Uninstall removes resources retaining CRD; materially changed dev.1 (retention 17s), defective dev.2 (replicas 0: new request stays Pending with no Job), restored dev.3 (retention 23s) recovers pending request; retained accepted records are freshly re-exported after restoration and gate-verified |
| T20 | No private/paid dependencies | Deterministic synthetic fixtures, no credentials, no GPU/cloud/paid endpoint |

G07 metrics/cleanup and G10 measurements are asserted by the suite. Measurements
are labelled with their limits: five trials per fixture, one whole-Kind-node
`docker stats` snapshot (not per-workload peak), preloaded (not cold-pull)
cold/warm timing, cancellation timing to terminal status before Job/Pod
removal, and `durationMillis` scope from Job start excluding queueing/backoff.
The timeout termination elapsed time is recorded as
`timeoutTerminationElapsedSeconds` (not a retry backoff).

## Release gates G01-G12

| Gate | Required reproducible evidence in v0.1.8 |
|---|---|
| G01 | Tag workflow builds/packages exact tested images, verifies release bundle on fresh Kind, publishes, then post-publication job downloads public assets and re-verifies them; README quick start uses `set -euo pipefail`, explicit kubeconfig, recorded cluster context/UID/node ownership before cleanup, non-inverted cluster-name precheck, bounded polling loops with terminal-failure handling; release archives are imported directly with `kind load image-archive` to preserve manifest/index identities |
| G02 | Synthetic fixtures only; no GPU, paid endpoint, credentials or cloud account; full T01-T20 |
| G03 | Independent T02/T03/T04 verification and release-verification promotion/denial checks |
| G04 | Evidence binds candidate/configuration, observed immutable worker image ID, suite, policy, evaluator, environment, UID/generation, attempt, execution ID, Job UID, timestamps and summary; gate requires full release manifest (revision/chart/manager/worker) and validates strict JSON/attempt/deadline/Job UID; manager Pod image ID checked by release verification |
| G05 | Fail-closed strict decoding and complete scenario/tool/outcome/final-state validation; malformed/incomplete evidence is invalid rather than threshold-failed; verification failure stores neither evidence nor result summary; verification harnesses reject optimized Python so assertions cannot disappear and retain negative tests; gate denies mutated/mismatched/inconclusive/config/timeout evidence. Replay of authentic old evidence for the same immutable release target is explicitly outside standalone gate authenticity: consumers must supply fresh output from the authenticated API/CI channel |
| G06 | Hosted T09/T10/T11/T13/T14 plus unit tests for missing recorded intent/Job, replaced Job UID, retry/cancel Delete interruption, UID delete preconditions, whole-lifecycle deadline recheck and remaining-budget Job deadline |
| G07 | Metrics/labels bounded, queue/active gauges, cleanup failure metrics, TTL/owner cascade, restricted security contexts and declared resources verified |
| G08 | GitHub-hosted tag workflow executes all checks for exact revision; post-publication job repeats release verification from downloaded public assets |
| G09 | README, SECURITY/security, operations, architecture and release notes document trust model, synthetic fixtures, NetworkPolicy/CNI caveat, recorded cluster-identity cleanup safeguards and limitations |
| G10 | Hosted E2E summary records five repeated trials per fixture, false rejections, install/cold/warm/deadline/cancellation/timing/resource fields and hardware/tool metadata with labels stating methodology limits |
| G11 | T18 clean install, T19 uninstall/CRD retention/materially changed dev revision defect+restoration/fresh retained re-export verification, release-verification install/uninstall/reinstall, fresh post-publication release install |
| G12 | Working-tree plus full reachable Git-blob boundary scan (local-state paths flagged, `git cat-file` failures propagated, no matched content printed), final distributed artifact scan with all six host-path/private-key/token/credential/private-IP rules over text/config files, archive metadata/members including OCI JSON config/manifest blobs and compiled binary host-path/credential patterns (opaque binary layer payloads and embedded upstream documentation IP examples are documented exclusions), canonical clean public history, checksum verification and post-publication public asset scan |

`post-publication-verification.json` attached by the tag workflow is the
authoritative receipt for installation from public assets. Local runs and
summaries remain local evidence and are not substituted for hosted CI.
