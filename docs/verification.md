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
v0.1.1; the old all-PASS table was withdrawn rather than relied upon. The
v0.1.1 tag workflow and its published assets are the authoritative evidence for
the new release revision. Do not claim v0.1.1 PASS from this source file alone.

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
| T13 | Cancellation during execution cleans up and prevents late acceptance | `spec.execution.cancel` during slow execution deletes owned Job; terminal `Cancelled`/`RequestCancelled`, evidence absent, gate denies |
| T14 | Duplicate reconciliation does not create duplicate workload | Repeated reconcile/events on same attempt retain exactly one owned Job and Job UID; a foreign labeled Job/Pod is neither adopted, counted, cleaned up nor trusted as execution evidence |
| T15 | Concurrent requests enforce execution bound | With capacity 1, two slow evaluations: one runs, the other queues with `CapacityReached` and starts only after first finishes; no overlap |
| T16 | Delete and recreate same evaluation name does not reuse old UID evidence | Recreated object has new UID; old Job/evidence cannot satisfy it, new execution/evidence bound to new UID; mixed old evidence rejected |
| T17 | Unsupported configuration rejected without workload | Unsupported candidate/image/image digest, wrong suite/digest, invalid policy including `rejectCriticalViolations: false`, out-of-range retries/deadline all `Rejected` with zero Jobs; CRD schema field constraints verified |
| T18 | Clean install from packaged chart works | Fresh namespace install from `helm package` output; CRD/RBAC/controller/worker SA/NetworkPolicy/restricted pod security verified; controller args include configured worker pull policy (`Never`) and version/image defaults checked |
| T19 | Uninstall and reinstall cleanup and fresh install | `helm uninstall` removes release resources while retaining cluster-scoped CRD; fresh reinstall installs cleanly and evaluates accepted |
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
| G01 | PENDING PUBLICATION | Tag CI installs the published chart/image archives and runs the released gate against fresh live exports; authoritative receipt is `release-verification.json` |
| G02 | PENDING PUBLICATION | T20 plus unit/E2E: deterministic synthetic worker, no inference credentials, GPU, cloud account or paid dependency |
| G03 | PENDING PUBLICATION | T02 known-good Accepted versus T03 regression Rejected and T04 critical policy violation Rejected, independently re-verified |
| G04 | PENDING PUBLICATION | Evidence envelope binds candidate configuration, observed immutable worker image ID, suite, policy, evaluator, environment, UID/generation, attempt, deterministic execution ID, Job identity, timestamps and result summary; gate compares against the release manifest |
| G05 | PENDING PUBLICATION | T05/T06/T07/T08/T11/T12/T16 fail-closed checks; gate denies modified/mismatched/Inconclusive exports and worker image/environment/summary mismatches; export authenticity boundary documented |
| G06 | PENDING PUBLICATION | T09/T10 restart recovery, missing-Job fail-closed, retry-before-delete durability, T11 Job and whole-lifecycle deadlines, ownership-isolation tests |
| G07 | PENDING PUBLICATION | T13 cancellation cleanup, T15 capacity/concurrency, T17 resource bounds/rejections, T14/T18 restricted security contexts and cleanup checks |
| G08 | PENDING PUBLICATION | GitHub-hosted tag run executes static/unit/race, full T01-T20 suite and release verification for the exact release revision |
| G09 | PENDING PUBLICATION | `docs/security.md`, README scope and `docs/operations.md` document trust model, synthetic fixtures, NetworkPolicy/CNI caveat, disposable-environment safeguards and excluded uses |
| G10 | PENDING PUBLICATION | Bounded-cardinality metrics, diagnostics, documented methodology, repeated trials, timing/resource measurements and generated release/E2E summaries |
| G11 | PENDING PUBLICATION | T18 clean install, T19 uninstall/reinstall; release verification repeats clean-cluster install, uninstall/CRD-retention and reinstall procedure |
| G12 | PENDING PUBLICATION | Self-scanning generic `scripts/check-boundaries.sh`, public history/tag review for v0.1.1, packaging path rejection, CI boundary check, public URLs only |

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
  The public `main` run 50538751455 artifact recorded `t11_elapsed_seconds:
  5.22` and metrics `accepted=6`, `rejected=11`, `inconclusive=2`,
  `cancelled=1`, `duration_count=20`, `retries=2`, `timeouts=1` for that run.
  Local disposable-Kind pre-release runs and the tag CI run include their own
  generated summary rather than reusing these numbers.
