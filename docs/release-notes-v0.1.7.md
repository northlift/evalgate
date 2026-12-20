# EvalGate v0.1.7

> **Audit status:** an independent Astra Medium Oracle audit of v0.1.7 returned PARTIAL (T01–T20 and ten gates PASS) with remaining Kind provider-selection and standalone cleanup Helm-override findings. v0.1.7 is superseded by v0.1.8; its published assets were not modified.

v0.1.7 is the bounded public-quickstart repair release following the independent
Astra Medium Oracle audit of v0.1.6. All T01–T20 functional requirements and ten
release gates passed; the remaining finding was a Docker endpoint ordering gap
in the public README. Acceptance criteria, fixtures and thresholds are unchanged.

## Repair highlights

- **Explicit Docker endpoint established before discovery:** README quick start
  requires `DOCKER_HOST` via fail-closed parameter expansion, clears ambient
  `DOCKER_CONTEXT`, exports the explicit endpoint and validates `docker info`
  before the first `kind get clusters` call. The same explicit host is checked
  before cluster creation and image-archive imports. The README identifies Bash
  as required for `pipefail` and here-strings and marks command blocks `bash`.
- **Cleanup binds to the recorded Docker endpoint:** README installation records
  Docker host, cluster context and kube-system UID in the ownership file.
  Cleanup requires the same explicit `DOCKER_HOST`, clears `DOCKER_CONTEXT`,
  validates `docker info` and verifies the recorded Docker host/context/UID and
  expected node before uninstall, namespace/CRD deletion or Kind cluster
  deletion.
- **Negative README tests:** `worker/tests/test_readme_quickstart.py` extracts
  and runs real README blocks with fake Docker/Kind commands to prove missing
  `DOCKER_HOST` and conflicting `DOCKER_CONTEXT` are handled fail-closed, both
  validation and Kind discovery see the explicit endpoint with context cleared,
  and cleanup rejects a changed Docker endpoint before any destructive command.
- **Prior repairs retained:** optimized-Python rejection with tests, fail-closed
  cluster discovery in up/down automation, physical-root kubeconfig confinement
  with symlink negative tests, fail-closed README download/checksum ordering,
  strict evidence/recovery verification, archive-derived identity binding,
  artifact/history scanning, controlled restoration, private Northlift draft
  boundary and post-publication fresh-cluster verification.

## Published artifacts

Complete 19-asset release inventory: Helm chart, manager and worker image
archives, binaries, examples archive, checksummed metadata, E2E summary and
exports, clean-cluster verification receipt and exports archive, and
post-publication verification receipt and exports archive.

## Compatibility and limitations

Tested on Kind v0.33.0, Kubernetes v1.37.0, Helm v4.3.0 and Linux amd64.
Fixtures are trusted deterministic synthetic code, not a hostile-code sandbox.
No GPU, paid endpoint, cloud account or external credential is required.
NetworkPolicy enforcement depends on the CNI; metrics are process-local; the
evidence digest is integrity checksumming, not a signature. Read-only audits
cannot directly inspect hosted asset bytes or execute tests.
