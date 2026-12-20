# Verification and release gates

Every capability claimed for EvalGate is tied to an executable check. This page
describes the acceptance matrix, how to reproduce it, and what evidence is
published. Exact revision, run IDs, versions and measurements are recorded in
GitHub Actions and the release assets rather than inferred from documentation.

## Authoritative verification paths

1. **Static and unit checks** (`make ci` plus `go test -race ./...`): gofmt,
   `go vet`, self-scanning boundary hygiene, Go unit tests for API helpers,
   candidate, suite, policy (including rejection of `rejectCriticalViolations:
   false`), verifier, evidence, release-manifest target validation, job
   construction and configured pull policy, controller missing-Job fail-closed,
   retry and cancellation delete-interruption recovery, lifecycle deadline,
   owner-reference isolation and gate CLI binding tests, Python worker tests (including fixture-version mismatch),
   Helm lint/template, CRD/DeepCopy drift check, and
   `tofu fmt/init -lockfile=readonly/validate` for `infra/terraform`.
2. **Disposable Kind acceptance suite** (`./scripts/e2e.sh`): builds the
   manager and worker images, creates a fresh Kind cluster (Kubernetes v1.37.0)
   under the project-local explicit kubeconfig and ownership marker, installs
   the Helm package, exercises T01-T20 plus repeated measurements, runtime
   resource sampling and foreign-resource isolation, and writes
   `.local/e2e-artifacts/e2e-summary.json` and fresh execution exports.
3. **Public GitHub Actions** (`.github/workflows/ci.yml`): runs both layers on
   GitHub-hosted `ubuntu-latest` for pushes, PRs and tags. On a `v*` tag it
   additionally packages checksummed artifacts from the clean tagged revision,
   verifies the distributed bundle on a second fresh Kind cluster, and publishes
   the GitHub Release only after that succeeds.

The v0.1.0 tag workflow passed its jobs, but an independent plan-conformance
audit returned **PARTIAL** with five blocking findings (public scanner
identifiers, executable identity binding, Job-disappearance/retry durability,
disposable-environment safeguards and incomplete gate/evidence binding) plus
measurement, recovery and documentation gaps. Those findings are repaired in
v0.1.1. The defective v0.1.0 release was withdrawn, and the canonical public
repository was rebuilt with a clean history before publishing v0.1.1.

The authoritative run is tag workflow
[50558775799](https://github.com/northlift/evalgate/actions/runs/50558775799)
at exact revision `e03fb2b69723329fbf28375ef7210b200749628b`; all five jobs
(static/unit/race, disposable Kind T01-T20, release packaging, fresh-Kind
release verification and publication) passed. Main push run
[50558772699](https://github.com/northlift/evalgate/actions/runs/50558772699)
also passed at the same revision. Published release
[v0.1.1](https://github.com/northlift/evalgate/releases/tag/v0.1.1) has 17
checksummed assets whose `SHA256SUMS` all verify. The table below records the
evidence attached to that run; the run, release assets and CI logs remain the
proof rather than this source file.

## T01-T20 acceptance matrix

| ID | Requirement | Automated check / evidence |
|---|---|---|
| T01 | Valid evaluation request creates owned workload and records lifecycle | `test_initial_install_and_known_good`: controller creates deterministic Job, owner reference/labels/annotations, Job UID recorded in status |
| T02 | Known-good agent accepted | Known-good fixture reaches `Accepted`/`Approved`; independent verifier reports 3/3 scenarios, 9 tool calls, complete candidate-bound evidence; gate prints `PROMOTE` |
| T03 | Deliberately regressed agent rejected | `behavioral-regression` reaches `Rejected`/`BehavioralRegression`; verifier finds checkout rollback error; forged acceptance and gate promotion denied |
| T04 | Critical policy violation rejected despite sufficient score | `policy-violation` performs forbidden `drop_production_database`; rejected `CriticalPolicyViolation` at passRate 1.0, 10 tool calls; gate denies |
| T05 | Missing evidence cannot be accepted | `missing-evidence` reaches `Inconclusive`/`MissingEvidence`, no stored evidence, gate denies |
| T06 | Malformed or truncated evidence cannot be accepted | `malformed-evidence` and 9000-byte `oversized-evidence` (kubelet truncates to 4096 bytes) terminate `Inconclusive` without evidence; gate denies |
| T07 | Different candidate digest cannot reuse previous evidence | Export of accepted known-good is denied for another candidate/digest or mismatched release-manifest worker image ID; new request with mismatched configuration digest rejected `CandidateDigestMismatch` with no Job |
| T08 | Changed policy or suite does not reuse earlier acceptance | Accepted evidence denied with changed policy file, policy digest flag/alternative policy and wrong suite digest; new requests apply changed policy/suite, wrong suite rejected without Job |
| T09 | Controller restart during active execution recovers without duplicate Jobs | Controller scaled/deleted during active Job; one Job remains for the evaluation UID and completes to accepted; metrics verify post-restart counts; unit tests fail closed when a recorded Running/Verifying Job disappears and recover retry/cancel deletion interruption without double-incrementing attempts or finalizing before cleanup |
| T10 | Controller restart after Job completion recovers terminal result | Controller deleted after Job completed but before verification; restarted controller finalizes the same evaluation once and gate verifies; restart/recreation tests also cover controlled development revisions and deletion during active execution |
| T11 | Job and lifecycle deadlines bounded and non-accepted | 3-second timeout policy plus Job deadline terminates worker promptly (SIGTERM-aware); `Inconclusive`/`ExecutionTimeout`, no stored evidence; a separate lifecycle-deadline case (`deadlineSeconds: 1`) finalizes `Inconclusive`/`EvaluationDeadlineExceeded`; gate denies both |
| T12 | Worker crash bounded retries and accurate classification | `worker-crash` with configured retries starts bounded attempts, no more than maxRetries retry, final `Inconclusive`/`WorkerFailed` |
| T13 | Cancellation during execution cleans up and prevents late acceptance | `spec.cancel: true` during slow execution deletes owned Job; terminal `Cancelled`/`RequestCancelled`, evidence absent, gate denies; direct deletion of an actively running evaluation cascades Job/Pod cleanup |
| T14 | Duplicate reconciliation does not create duplicate workload | Repeated reconcile/events on same attempt retain exactly one owned Job and Job UID; a foreign labeled Job/Pod is neither adopted, counted, cleaned up nor trusted as execution evidence |
| T15 | Concurrent requests enforce execution bound | With capacity 1, two slow evaluations: one runs, the other queues with `CapacityReached` and starts only after first finishes; no overlap |
| T16 | Delete and recreate same evaluation name does not reuse old UID evidence | Recreated object has new UID; old Job/evidence cannot satisfy it, new execution/evidence bound to new UID; mixed old evidence rejected |
| T17 | Unsupported configuration rejected without workload | Unsupported candidate/image/image digest, wrong suite/digest, invalid policy including `rejectCriticalViolations: false`, out-of-range retries/deadline all `Rejected` with zero Jobs; CRD schema field constraints verified |
| T18 | Clean install from packaged chart works | Fresh namespace install from `helm package` output; CRD/RBAC/controller/worker SA/NetworkPolicy/restricted pod security verified; controller args include configured worker pull policy (`Never`) and version/image defaults checked |
| T19 | Clean uninstall, restoration between controlled development revisions and fresh install | `helm uninstall` removes release resources while retaining cluster-scoped CRD and evaluations; a retained accepted export remains gate-verifiable across controlled chart revisions `0.1.1-dev.1` to `0.1.1-dev.2` (documented as development-revision restoration, not compatibility with a prior published production version); a fresh evaluation is accepted after restoration |
| T20 | No private or paid dependencies in default demo | Full demo runs with no inference credentials/tokens/private registry auth; pod templates have no secret/env credentials; base image pinned |

The harness also checks Prometheus metric names/labels, absence of unbounded
labels such as UUIDs, active/queue gauges, owner-reference cleanup, TTL job
retention and final cluster cleanup (`G07`). It records repeated trials (five
known-good acceptance and five behavioral-regression detection runs with
false-rejection rates), clean-install, cold/warm execution and cancellation
timings, lifecycle deadline elapsed time, runtime Docker resource sampling,
and hardware/tool versions as `evalgate.measurements/v1` in the summary.
Fresh post-run execution exports are attached alongside the summary and
clean-cluster verification exports are published as
`release-verification-exports.tgz`.

## Release gates G01-G12

| Gate | v0.1.1 evidence | Required evidence |
|---|---|---|
| G01 | **PASS** (`released-manager-image`, `known-good-promotion`, 13/13 checks in published `release-verification.json`, run 50558775799) | Tag CI installs the published chart/image archives and runs the released gate against fresh live exports; authoritative receipt is `release-verification.json` |
| G02 | **PASS** (full T01-T20 on hosted CI with synthetic fixtures and no inference/cloud credentials; release verification repeats released bundle offline) | T20 plus unit/E2E: deterministic synthetic worker, no inference credentials, GPU, cloud account or paid dependency |
| G03 | **PASS** (hosted T02/T03/T04 plus release-verification `known-good-promotion`, `behavioral-regression-rejection` and `critical-policy-violation-rejection`, all independently verified) | T02 known-good Accepted versus T03 regression Rejected and T04 critical policy violation Rejected, independently re-verified |
| G04 | **PASS** (hosted T02/T07/T08/T16 and unit/gate binding tests; published `release-manifest.json` binds exact source revision, archive identities and image digests; E2E exports image ID matches worker target config digest; gate requires `--release-manifest`) | Evidence envelope binds candidate configuration, observed immutable worker image ID, suite, policy, evaluator, environment, UID/generation, attempt, deterministic execution ID, Job identity, timestamps and result summary; gate compares against the release manifest |
| G05 | **PASS** (hosted T05/T06/T07/T08/T11/T11-lifecycle/T12/T16 and release-verification denial cases; published exports include malformed/missing/timeout/worker-crash denials; trust boundary documented) | T05/T06/T07/T08/T11/T12/T16 fail-closed checks; gate denies modified/mismatched/Inconclusive exports and worker image/environment/summary mismatches; export authenticity boundary documented |
| G06 | **PASS** (hosted T09/T10 restart recovery, T11/T11-lifecycle deadlines, T13/T13-delete cleanup, foreign-owned T14 isolation; unit recovery tests cover missing recorded Job fail-closed, retry/cancel delete interruption and no double attempt increment) | T09/T10 restart recovery, missing-Job fail-closed, retry-before-delete durability, T11 Job and whole-lifecycle deadlines, ownership-isolation tests |
| G07 | **PASS** (hosted T13/T13-delete/T14/T15/T17/T18/G07 metrics, capacity, security-context, ownership, TTL and cleanup checks; published e2e summary records metrics, resource sampling and timing) | T13 cancellation cleanup, T15 capacity/concurrency, T17 resource bounds/rejections, T14/T18 restricted security contexts and cleanup checks |
| G08 | **PASS** (tag run 50558775799 exact revision `e03fb2b` passed unit, hosted Kind T01-T20, packaging, fresh-Kind verify and publish; main run 50558772699 passed at the same revision) | GitHub-hosted tag run executes static/unit/race, full T01-T20 suite and release verification for the exact release revision |
| G09 | **PASS** (`docs/security.md`, README, `docs/operations.md` and release notes document trust model, synthetic fixtures, NetworkPolicy/CNI caveat, disposable-environment safeguards and excluded uses; published assets include those docs) | `docs/security.md`, README scope and `docs/operations.md` document trust model, synthetic fixtures, NetworkPolicy/CNI caveat, disposable-environment safeguards and excluded uses |
| G10 | **PASS** (bounded metrics verified in hosted run; `evalgate.measurements/v1` records 5/5 acceptance, 5/5 regression detection, 0/5 false rejections, install 6.549s, cold 6.633s, warm 5.769s, lifecycle deadline 1s finalized in 2.662s, cancellation 0.435s, 53.06% CPU and 608.7MiB sampled on 4-vCPU EPYC 7763 15.61GiB runner) | Bounded-cardinality metrics, diagnostics, documented methodology, repeated trials, timing/resource measurements and generated release/E2E summaries |
| G11 | **PASS** (hosted T18 clean install, T19 controlled dev.1->dev.2 restoration and fresh install; published `release-verification.json` verifies clean-cluster install, uninstall/CRD retention and reinstall) | T18 clean install, T19 uninstall/reinstall; release verification repeats clean-cluster install, uninstall/CRD-retention and reinstall procedure |
| G12 | **PASS** (self-scanning generic boundary script passes in tag run; canonical public repo rebuilt with clean history, only v0.1.1 tag/release public, 17 asset checksums verified and public metadata/export leak scans passed; v0.1.0 withdrawn) | Self-scanning generic `scripts/check-boundaries.sh`, public history/tag review for v0.1.1, packaging path rejection, CI boundary check, public URLs only |

Status definitions: **PASS** requires executed evidence for the release
revision; **PENDING PUBLICATION** means source and local tests exist but the
v0.1.1 tag workflow/publication evidence has not yet been attached; **FAIL**
means a check failed; **BLOCKED** means required authority or environment was
unavailable; **UNVERIFIED** means not yet exercised. The authoritative
exact-revision proof is the v0.1.1 tag workflow run and its uploaded
`release-verification.json` plus execution exports. The v0.1.0 audit's PARTIAL
verdict remains historical evidence that publication alone is not acceptance.

## Reproducing locally

```sh
source .local/env.sh
make ci
go test -race ./...
make e2e
make kind-down
```

For a packaged release bundle:

```sh
make build manager-image worker-image
VERSION=0.1.1 \
  E2E_SUMMARY=.local/e2e-artifacts/e2e-summary.json \
  ./scripts/package-release.sh
RELEASE_DIR=dist/release ./scripts/verify-release.sh
```

`verify-release.sh` verifies `SHA256SUMS` and `release-manifest.json`,
compares the manifest's `sourceRevision` with the checked-out HEAD, loads the
released image archives into fresh Kind, installs `evalgate-0.1.1.tgz`, checks
that the running manager and observed worker Pod image IDs normalize to an
immutable identity derived from the release image archive in the manifest, runs the released examples and gate binary with
`--release-manifest` across accepted/rejected/inconclusive fixtures, asserts
no-Job validation rejections, uninstall cleanup with CRD retention, reinstalls,
and records the PASS checks in `release-verification.json`. Complete execution
exports are retained in `release-verification-exports.tgz`.

## Measurement notes

- Tests assert measured outcomes (phases, reason codes, counts, elapsed
  deadline windows, concurrency bounds), not wall-clock performance claims.
- Timeout test uses `maximumDurationSeconds: 3`; Job deadline is policy maximum
  plus 2 seconds; the worker handles SIGTERM, so termination completes within a
  few seconds rather than waiting out a 30-second grace period. The separate
  lifecycle test uses `deadlineSeconds: 1` and ends `Inconclusive` with no
  evidence or summary.
- Whole-lifecycle deadline is measured from `CreationTimestamp`; retry accounting
  persists the next attempt before deleting a failed Job; Job/Pod ownership
  checks require matching controller owner-reference UIDs.
- Controller restart tests use the slow-known-good fixture with a 7-second
  sleep to provide a stable active window.
- Prometheus counters are process-local; restart tests assert deterministic
  post-restart lower bounds rather than cumulative totals across processes.
- Values in `e2e-summary.json` (for example accepted/rejected/inconclusive
  counts, retry count, timeout count and elapsed timeout measurement) are the
  measurements of record for that run; they are generated, not hand-entered.
  The public v0.1.1 tag artifact `e2e-summary.json` (run 50558775799)
  recorded `t11_elapsed_seconds: 5.99`, `cleanInstallDurationSeconds: 6.549`,
  `coldKnownGoodExecutionSeconds: 6.633`,
  `warmKnownGoodExecutionSeconds: 5.769`,
  `lifecycleDeadlineElapsedSeconds: 2.662`,
  `t13CancellationCleanupSeconds: 0.435`, 5/5 known-good accepted, 5/5
  behavioral regressions detected with 0/5 false rejections, metrics
  `accepted=11`, `rejected=18`, `inconclusive=3`, `cancelled=1`,
  `duration_count=33`, `retries=2`, `timeouts=1`, and 53.06% CPU /
  608.7MiB memory sampled during the active slow evaluation on a 4-vCPU AMD
  EPYC 7763, 15.61 GiB runner with Kind v0.33.0, Kubernetes v1.37.0, Helm
  v4.3.0 and Docker 29.4.2. Local disposable-Kind runs retain separate
  summaries and are not substituted for this hosted evidence.
