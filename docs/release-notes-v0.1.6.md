# EvalGate v0.1.6

> **Audit status:** an internal read-only conformance review of v0.1.6 returned PARTIAL (T01–T20 and ten gates PASS) with one public-quickstart Docker endpoint selection finding. v0.1.6 is superseded by v0.1.7; its published assets were not modified.

v0.1.6 is the bounded operational repair release following the internal read-only
conformance review of v0.1.5. All T01–T20 behavioral requirements and ten
release gates passed; the review found two remaining operational safeguards and
a handoff-ledger freshness issue. Frozen fixtures, policies and thresholds are
unchanged.

## Repair highlights

- **Cluster creation prechecks fail closed:** `scripts/kind-up.sh` captures
  `kind get clusters` in a standalone assignment before testing membership;
  discovery failure exits nonzero before stale-state checks or cluster creation.
  README public creation and cleanup blocks use the same fail-closed capture
  rather than a conditional pipeline that masks discovery errors.
- **Kubeconfig confinement rejects symlink escapes:** `scripts/lib.sh` resolves
  the physical project root and anchors the default kubeconfig, kind kubeconfig
  directory and `.local` component lexically before canonical comparison.
  Symlinked default files, symlinked kind directories, `.local` redirected
  outside the root, or target files resolving elsewhere are rejected before any
  kubeconfig-consuming mutation. Negative tests prove kind-up discovery failure
  and kubeconfig symlink escapes fail without creating or removing records.
- **Prior repairs retained:** optimized-Python rejection with negative tests,
  recorded public cleanup identity, fail-closed teardown discovery, strict
  quick-start download/checksum ordering, strict evidence and recovery
  verification, archive-derived identity binding, complete artifact/history
  scanning, controlled restoration, private Northlift draft boundary and
  post-publication fresh-cluster verification with exports archives.

## Published artifacts

The release publishes the complete 19-asset inventory: Helm chart, manager and
worker image archives, binaries, examples archive, checksummed metadata, E2E
summary and exports, fresh-Kind release-verification receipt and exports
archive, and post-publication verification receipt and exports archive.

## Compatibility and limitations

Tested on Kind v0.33.0, Kubernetes v1.37.0, Helm v4.3.0 and Linux amd64.
Fixtures are deterministic trusted synthetic code, not a hostile-code sandbox.
No GPU, paid endpoint, cloud account or external credential is required.
NetworkPolicy enforcement depends on the CNI; metrics are process-local; the
evidence digest is integrity checksumming, not a signature. Read-only audits
cannot independently inspect hosted asset bytes or execute tests.
