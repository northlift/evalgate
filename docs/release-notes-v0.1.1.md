# EvalGate v0.1.1

Plan-conformance repair release — 2026-12-20, following the independent
v0.1.0 audit (verdict PARTIAL, five blocking findings and additional evidence,
recovery and documentation gaps). Acceptance fixtures, suite, thresholds and
the deterministic demo are unchanged.

## Repair highlights

- **Executable and release identity binding:** the worker consumes the
  controller-supplied fixture version; the controller records the observed
  immutable worker image ID; `evalgate-gate verify` now requires
  `--release-manifest` and verifies request/status/evidence candidate, suite,
  policy, generation/UID/attempt, deterministic execution identity, Job
  identity, timestamps, complete result summary, evaluator/environment
  versions and normalized observed image digest against archive-derived
  config, OCI manifest, archive-index and nested-OCI-index identities in the
  released target; classic Docker and containerd image archive layouts are
  both supported.
- **Fail-closed recovery and retry durability:** a previously recorded
  `Running` or `Verifying` Job that disappears finalizes
  `Inconclusive`/`MissingEvidence` instead of re-running the same attempt;
  retries persist the incremented attempt before deleting the failed Job;
  Job/Pod ownership checks require matching controller owner-reference UID.
- **Whole-lifecycle deadline:** new `spec.execution.deadlineSeconds` (default
  120, bounds 1..3600) bounds queueing, retries and completion; expiry deletes
  owned Jobs and finalizes `Inconclusive`/`EvaluationDeadlineExceeded` with no
  stored evidence or summary.
- **Critical violation invariant:** forbidden critical tools always reject;
  `rejectCriticalViolations: false` is a validation error.
- **Disposable-environment safeguards:** scripts require an explicit project
  rootless `DOCKER_HOST`, a dedicated project kubeconfig and a cluster
  ownership marker verified before cleanup; CI explicitly configures its
  ephemeral runner daemon.
- **Public-file hygiene:** the boundary scanner is generic, self-scanning and
  contains no private infrastructure identifiers; v0.1.1 is published from a
  fresh history without those identifiers. Packaging rejects absolute user
  paths and checked-in evidence is generated from live runs rather than a
  stale local image.
- **Configured worker pull policy:** `worker.image.pullPolicy` drives
  `--worker-image-pull-policy` and the Job worker container (`Always`,
  `IfNotPresent` or `Never`).
- **Same tested image artifacts:** the tag workflow uploads the exact accepted
  manager/worker images from the E2E job and packages them without rebuilding,
  binding E2E exports, release manifest and clean-cluster verification
  receipts to identical image archives.
- **Measurements and recovery evidence:** E2E records repeated acceptance and
  regression-detection trials, false rejections, clean-install, cold/warm,
  cancellation and lifecycle timings, runtime resource sampling and hardware
  methodology; recovery includes controller interruption during active work,
  retry/cancel deletion interruption, deletion of an actively running
  evaluation and retention/restoration across controlled chart revisions
  `0.1.1-dev.1`/`0.1.1-dev.2`. Published evidence includes fresh E2E exports
  and a clean-cluster verification exports archive.
- **Documentation corrections:** cancel path `spec.cancel`, retry bound `0..5`,
  manifest contents, metrics attribution, trust boundary and install commands
  match the implementation.

## Release artifacts

| Asset | Purpose |
|---|---|
| `evalgate-0.1.1.tgz` | Installable Helm chart (includes CRD) |
| `evalgate-manager-0.1.1.tar` | Docker image archive `evalgate-manager:0.1.1` |
| `evalgate-worker-0.1.1.tar` | Docker image archive `evalgate-worker:0.1.1` |
| `evalgate-manager-linux-amd64` | Static manager binary |
| `evalgate-gate-linux-amd64` | Static release-consumer CLI binary |
| `evalgate-examples-0.1.1.tgz` | Example manifests and policies (no stale evidence) |
| `release-manifest.json` | Exact source revision, chart/image archive identities and binary filenames |
| `e2e-summary.json` | T01-T20 results, measurements and notes from the tagged revision |
| `accepted-known-good.json`, `rejected-behavioral-regression.json`, `inconclusive-missing-evidence.json` | Fresh E2E execution exports |
| `release-verification.json` | Clean-cluster verification receipt for distributed artifacts |
| `release-verification-exports.tgz` | Complete live execution exports from clean-cluster verification |
| `SHA256SUMS` | SHA-256 checksums for every published asset |
| `RELEASE_NOTES.md`, `LICENSE`, `NOTICE` | Documentation and licensing |

Installation and verification steps are in the
[README quick start](../README.md#quick-start-from-the-public-release).
`evalgate-gate verify` requires the published `release-manifest.json`.
The authoritative exact-revision evidence is the `v0.1.1` GitHub Actions run
and its published receipt, summary and exports.

## Compatibility and limitations

- Linux amd64; Helm v4.3.0; tested on Kubernetes v1.37.0 / Kind v0.33.0,
  kubectl v1.37.4, OpenTofu v1.13.11 (`hashicorp/kubernetes` 3.6.0 reference).
- Synthetic fixtures are trusted examples, not a hostile-code sandbox; no GPU,
  paid inference, external credentials or cloud infrastructure is required.
- Default Kind CNI does not enforce NetworkPolicy; the chart renders and the
  suite checks the policy object.
- Metrics are process-local and reset on controller restart.
- The cluster-scoped CRD survives `helm uninstall` by design.
- Evidence envelopes remain integrity checksums, not cryptographic signatures;
  gate inputs must originate from the authenticated Kubernetes API or an
  equivalent trusted channel.
