# EvalGate v0.1.5

> **Audit status:** an internal read-only conformance review of v0.1.5 returned PARTIAL (T01–T20 and ten gates PASS) with remaining cluster-creation discovery, kubeconfig symlink-confinement and ledger freshness findings. v0.1.5 is superseded by v0.1.6; its published assets were not modified.

v0.1.5 is the bounded operational repair release following the internal read-only
conformance review of v0.1.4, which returned **PARTIAL** with 10 release
gates PASS and two operational safeguards PARTIAL. The review confirmed the
release functionality, frozen fixtures and thresholds, T01–T20 evidence,
strict identity verification, optimized-Python guard, recorded public cleanup
identity and publication pipeline. No acceptance criteria or thresholds changed.

## Repair highlights

- **Cleanup discovery errors fail closed:** `scripts/kind-down.sh` captures the
  output of `kind get clusters` as a command whose failure terminates the
  script before any ownership record removal. A failed Docker/cluster lookup
  can no longer be mistaken for confirmed absence and delete the kubeconfig or
  marker while a cluster may remain. Negative tests exercise both a failing
  lookup (records preserved, nonzero exit) and confirmed absence (stale records
  removed successfully).
- **Quick-start download block fails closed:** the initial README shell block
  starts with `set -euo pipefail`; `mkdir` and `cd` are separate fail-terminating
  commands; `curl` failures, checksum mismatches or directory errors stop
  execution before `chmod` or later installation.
- **Prior repairs retained:** strict JSON/evidence verification, fail-closed
  controller recovery and verification-failure status handling, archive-derived
  image identity binding, disposable Kubernetes/Docker ownership checks,
  optimized-Python rejection with regression tests, complete artifact scanning
  and history boundary checks, materially changed controlled restoration,
  private Northlift draft boundary, and post-publication fresh-cluster
  verification with its own exports archive.

## Published artifacts

The release publishes the complete 19-asset inventory: Helm chart, manager and
worker image archives, binaries, examples archive, checksummed metadata, E2E
summary and exports, fresh-Kind release-verification receipt and exports
archive, and post-publication verification receipt and exports archive.

## Compatibility and limitations

Tested on Kind v0.33.0, Kubernetes v1.37.0, Helm v4.3.0 and Linux amd64.
Fixtures are synthetic deterministic trusted code, not a hostile-code sandbox.
No GPU, paid endpoint, cloud account or external credential is required.
NetworkPolicy enforcement depends on the CNI; metrics are process-local; the
evidence digest is integrity checksumming, not a signature. Vertical/hosted
artifact byte inspection remains subject to read-only audit limits.
