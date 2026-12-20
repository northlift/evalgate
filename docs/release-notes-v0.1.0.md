# EvalGate v0.1.0

Initial public release — 2026-12-19.

EvalGate is a Kubernetes-native release-verification control plane for AI agent
behavioral evaluation. It binds a candidate identity to an owned execution Job,
records raw evidence from a deterministic Python worker, independently
re-verifies that evidence against an allowlisted candidate, pinned suite digest
and policy, and gates promotion with the standalone `evalgate-gate` CLI. The
default demonstration requires no GPU, external inference endpoint, paid API,
credentials or private infrastructure.

## Highlights

- `AgentEvaluation` CRD `evalgate.northlift.dev/v1alpha1` in a single watch
  namespace, with terminal phases `Accepted`, `Rejected`, `Inconclusive` and
  `Cancelled` and stable reason codes.
- Go controller (`cmd/manager`, Go 1.27.5, controller-runtime v0.25.3) with
  deterministic owned Jobs, bounded retries, deadline timeout, cancellation
  cleanup, capacity enforcement, fresh API reads and TTL Job retention.
- Python 3.12.12 worker from digest-pinned `python:3.12.12-slim`, writing
  verdict-free `evalgate.worker-result/v1` observations bounded to 4096 bytes.
- Independent verifier, canonical SHA-256 evidence envelope and fail-closed
  policy precedence (`evalgate.evidence/v1`).
- `evalgate-gate` consumer CLI: `verify`, `suite-digest`, `policy-digest` and
  `candidate-digest` subcommands; `verify` re-derives all bindings and prints
  `PROMOTE` or exits 1 with `DENY`.
- Helm chart `evalgate` 0.1.0 (Kubernetes >=1.30.0) with restricted pod
  security, least-privilege namespaced RBAC, worker ServiceAccount token
  disabled, deny-all worker NetworkPolicy and optional ServiceMonitor.
- OpenTofu/Terraform reference for namespace, `ResourceQuota` and `LimitRange`.
- Ten deterministic synthetic fixtures and example manifests/evidence for
  accepted, rejected and inconclusive outcomes.
- Public GitHub Actions CI runs static/unit/race checks, Helm/Terraform
  validation and the full T01-T20 acceptance suite on a disposable Kind cluster.

## Release artifacts

| Asset | Purpose |
|---|---|
| `evalgate-0.1.0.tgz` | Installable Helm chart (includes CRD) |
| `evalgate-manager-0.1.0.tar` | Docker image archive `evalgate-manager:0.1.0` |
| `evalgate-worker-0.1.0.tar` | Docker image archive `evalgate-worker:0.1.0` |
| `evalgate-manager-linux-amd64` | Static manager binary |
| `evalgate-gate-linux-amd64` | Static release-consumer CLI binary |
| `evalgate-examples-0.1.0.tgz` | Example manifests, policies and illustrative evidence |
| `release-manifest.json` | Exact source revision, chart/image digests, binary filenames and compatibility baseline |
| `e2e-summary.json` | T01-T20 result summary from the exact tagged revision |
| `release-verification.json` | Clean-cluster verification receipt for the distributed artifacts |
| `SHA256SUMS` | SHA-256 checksums for every published asset |
| `RELEASE_NOTES.md`, `LICENSE`, `NOTICE` | Documentation and licensing |

Verify downloads with `sha256sum -c SHA256SUMS` before installing. The release
manifest binds the artifacts to the exact tagged source revision; the workflow
publishes only after the checksummed bundle passes clean-cluster installation,
failure-classification, uninstall/CRD-retention and reinstall verification.

> **Audit status:** An independent v0.1.0 conformance audit returned PARTIAL
> and identified blocking issues in executable identity, retry/recovery,
> environment safeguards and public-file hygiene. Use v0.1.1 or later for the
> repaired behavior and evidence. This file remains the historical notes for
> the v0.1.0 tag.

## Compatibility and installation

- Linux amd64 artifacts; Helm v4.3.0 (chart uses compatible APIs); tested on
  Kubernetes v1.37.0 / Kind v0.33.0, kubectl v1.37.4.
- Install steps are in the [README quick start](../README.md#quick-start-from-the-public-release).
- Tested optional Terraform baseline: OpenTofu v1.13.11 with
  `hashicorp/kubernetes` 3.6.0 (static validation only this release; no cloud
  provider or infrastructure is provisioned).

## Verification and known limitations

- Acceptance evidence and the complete T01-T20 mapping are in
  [docs/verification.md](verification.md). The authoritative exact-revision
  results are the GitHub Actions run for tag `v0.1.0` and the published
  `e2e-summary.json` / `release-verification.json` assets.
- The default fixtures are synthetic and deterministic; EvalGate does not call
  or evaluate a real LLM, and it is not a hostile-code sandbox.
- The chart's deny-all worker NetworkPolicy is rendered and schema-checked, but
  default Kind CNI does not enforce NetworkPolicy; enforcement depends on the
  cluster CNI.
- Metrics are process-local and reset when the controller restarts.
- The CRD is cluster-scoped and intentionally survives `helm uninstall`; see
  [operations and recovery](operations.md) before uninstalling or deleting a
  cluster.
- No production deployment, cloud infrastructure, paid service or external
  inference dependency is included or implied by this release.
