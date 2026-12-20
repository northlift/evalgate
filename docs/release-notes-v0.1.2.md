# EvalGate v0.1.2

> **Audit status:** an internal read-only conformance review of v0.1.2 returned PARTIAL with no P0/P1 functional blockers and four P2 findings (scanner coverage, verification-failure status persistence, documentation references, and private case-study boundary). v0.1.2 is superseded by v0.1.3. The existing `v0.1.2` release assets are historical and were not regenerated.

v0.1.2 is the repair release following the internal read-only conformance review
of v0.1.1, which returned **PARTIAL** and identified residual
evidence-integrity, recovery, disposable-environment, release-manifest,
hygiene, documentation and post-publication verification gaps. Acceptance
criteria, fixtures and thresholds are unchanged.

## Repair highlights

- **Strict fail-closed evidence and gate input parsing:** rejects duplicate JSON
  object keys, unknown fields, trailing data and omitted required fields
  (including zero-valued duration/rollback fields); resolves request policy
  defaults unconditionally; checks Job UID binding in evidence/status,
  attempt-versus-retry-budget, whole-lifecycle timestamp bounds and complete
  result summary. Malformed/incomplete scenarios, unknown tools, missing
  outcomes/args and non-denied critical actions are invalid evidence rather
  than threshold-adjustable failures. Policy acceptance messages describe the
  actual pass-rate threshold instead of claiming all scenarios passed.
- **Recovery durability:** persists execution intent (deterministic Job name,
  attempt and execution ID) before Job creation; fails closed if intent is
  recorded but the Job is missing; refuses to adopt a replaced Job UID or
  non-deterministic owned Job; uses UID delete preconditions; derives Job
  active deadlines from the remaining lifecycle budget and rechecks the
  lifecycle deadline before verification. Unit tests cover recorded intent,
  replacement rejection, missing-Job fail-closed, retry/cancel delete failure
  and deadline minimization.
- **Disposable-environment safeguards:** canonical kubeconfig path confinement,
  existing-cluster ownership verification without writing markers for adopted
  clusters, external Docker override restricted to hosted GitHub Actions with
  the hosted socket, ambient `DOCKER_CONTEXT`/Helm API/credential selectors
  cleared, and teardown failures propagated in E2E, release verification and
  CI. Release packaging refuses symlinked/non-`dist` destinations and requires
  all three E2E execution exports.
- **Archive-preserving Kind import:** release instructions, release
  verification and post-publication verification import the distributed image
  archives with `kind load image-archive` rather than re-saving them through
  `docker save` + `kind load docker-image`; the latter can create a
  daemon-specific wrapper index digest that does not match the immutable
  archive identities recorded in `release-manifest.json`.
- **Release identity and archival hygiene:** Docker-saved image inspection
  requires the Docker-reported identity to match a descriptor in the archive
  (no sole-manifest fallback); the gate validates source revision, chart
  identity/checksum and manager/worker image inventory; a final-artifact scanner
  inspects every distributed text/config file and archive metadata/member
  without printing matching content. Compiled ELF binaries are checked for
  host paths, keys and credential patterns while embedded upstream
  documentation IP examples are excluded; opaque compressed image layer blobs
  are recorded as an explicit text-scan boundary. The public boundary scanner
  scans the working tree and every reachable Git blob and propagates scan
  errors, reporting rule/path only.
- **Controlled restoration and post-publication verification:** T19 now uses
  materially different dev.1 (retention 17s), defective dev.2 (controller
  replicas 0), and restored dev.3 (retention 23s); a pending evaluation is
  recovered after restoration and retained accepted records are freshly
  re-exported from the API and gate-verified. The tag workflow adds a
  post-publication job that downloads public release assets, scans and installs
  them on a fresh Kind cluster, verifies checksums and live behavior, and
  uploads `post-publication-verification.json` to the release.
- **Documentation and portfolio materials:** corrected `spec.cancel` examples,
  image socket/default paths, chart version references, tested baseline,
  measurement limitations (five trials, whole-node snapshot, preloaded images,
  terminal-status timing, duration scope), gate/release trust distinctions and
  the case-study/public-narrative deliverables under `docs/`.

## Published artifacts

The release bundle contains the Helm chart, manager and worker saved image
archives, gate/manager binaries, examples archive, license/notice, release
manifest, E2E summary and fresh execution exports (`accepted-known-good.json`,
`rejected-behavioral-regression.json`,
`inconclusive-missing-evidence.json`), clean-cluster verification receipt and
its execution-export archive, plus post-publication verification generated from
the downloaded public assets. The tag workflow, `release-verification.json`,
`post-publication-verification.json` and the attached `e2e-summary.json` are
the evidence of record.

## Compatibility and limitations

Tested on Kind v0.33.0 with Kubernetes v1.37.0, Helm v4.3.0 and Linux amd64.
Fixtures are deterministic and synthetic; this is not a hostile-code sandbox,
requires no GPU, paid endpoint, credentials or cloud account, and supports no
production HA claim. NetworkPolicy enforcement depends on the CNI. Prometheus
counters are process-local. The evidence digest is an integrity checksum, not
a cryptographic signature; obtain exports from an authenticated fresh API/CI
channel. Removing the chart retains the CRD and existing records by design.
