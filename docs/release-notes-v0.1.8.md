# EvalGate v0.1.8

> **Audit status:** An internal read-only conformance check of immutable v0.1.8
> found no remaining release-blocking defects. Publicly verifiable evidence is
> the hosted tag CI run
> [50622156309](https://github.com/northlift/evalgate/actions/runs/50622156309)
> and the published `release-verification.json` and
> `post-publication-verification.json` release assets. This is not a
> third-party security certification.

v0.1.8 is the bounded environment-selection repair release following the
internal read-only conformance review of v0.1.7. All T01–T20 functional
requirements and ten release gates passed; two ambient-selector gaps remained
in the public quickstart and shared automation. Acceptance criteria, fixtures
and thresholds are unchanged.

## Repair highlights

- **Kind provider constrained to Docker:** shared `scripts/lib.sh` and both
  public README lifecycle blocks reject non-Docker
  `KIND_EXPERIMENTAL_PROVIDER` values before any Kind invocation and explicitly
  export `KIND_EXPERIMENTAL_PROVIDER=docker`. Validated `DOCKER_HOST` plus the
  cleared `DOCKER_CONTEXT` therefore selects the Docker runtime rather than an
  ambient alternate provider.
- **Standalone cleanup clears Helm overrides:** the README cleanup block repeats
  `unset HELM_KUBEAPISERVER HELM_KUBETOKEN HELM_KUBEASUSER HELM_KUBEASGROUPS
  HELM_KUBECAFILE HELM_KUBECONFIG HELM_KUBECONTEXT HELM_NAMESPACE` before
  `helm uninstall`, so ambient API/credential selectors cannot redirect cleanup
  away from the verified cluster.
- **Extracted-README negative tests:** `worker/tests/test_readme_quickstart.py`
  proves conflicting Kind providers are rejected before Docker/Kind calls in
  creation and cleanup, and ambient Helm API/token/context/namespace overrides
  are cleared before the successful cleanup `helm uninstall`.
- **Prior repairs retained:** explicit validated `DOCKER_HOST`, recorded Docker
  endpoint in cleanup ownership, optimized-Python rejection with tests,
  fail-closed cluster discovery, physical-root kubeconfig confinement,
  fail-closed README download/checksum ordering, strict evidence/recovery
  verification, archive-derived identity binding, artifact/history scanning,
  controlled restoration, private Northlift draft boundary and
  post-publication fresh-cluster verification.

## Published artifacts

Complete 19-asset release inventory: Helm chart, manager and worker image
archives, binaries, examples archive, checksummed metadata, E2E summary and
exports, fresh-Kind release-verification receipt and exports archive, and
post-publication verification receipt and exports archive.

## Compatibility and limitations

Tested on Kind v0.33.0, Kubernetes v1.37.0, Helm v4.3.0 and Linux amd64.
Fixtures are trusted deterministic synthetic code, not a hostile-code sandbox.
No GPU, paid endpoint, cloud account or external credential is required.
NetworkPolicy enforcement depends on the CNI; metrics are process-local; the
evidence digest is integrity checksumming, not a signature. Read-only audits
cannot directly inspect hosted asset bytes or execute tests.
