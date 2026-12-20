# EvalGate v0.1.3

> **Audit status:** an independent Astra Medium Oracle audit of v0.1.3 returned PARTIAL with bounded findings (Python assertion-disablement under optimization, public cleanup ownership check, stale local receipt). v0.1.3 is superseded by v0.1.4; its published assets remain historical and were not modified.

v0.1.3 is the repair release following the independent Neon High Oracle re-audit
of v0.1.2, which returned **PARTIAL** with no P0/P1 functional blockers and four
concrete P2 findings. Acceptance criteria, fixtures, thresholds and the v0.1.2
functional repairs remain unchanged.

## Repair highlights

- **Artifact-scanner coverage matches its claims:** `scripts/scan-release-artifacts.py`
  now applies all six public boundary rule classes (user-home path, private
  IPv4, private key, credential assignment, GitHub token, cloud access key) to
  distributed files, archive members and compiled binaries (with the documented
  upstream-embedded ELF IP exception). OCI `blobs/sha256/*` members are no
  longer skipped wholesale: every valid JSON config/manifest blob is scanned,
  while opaque compressed binary layer payloads remain the documented excluded
  text-scan boundary.
- **Git-history hygiene:** `scripts/check-boundaries.sh` flags tracked local
  state in reachable history instead of skipping it, and fails closed when
  `git cat-file --batch` returns a non-zero status.
- **Verification-failure status honesty:** the controller stores neither
  `status.evidence` nor `status.resultSummary` when independent verification
  returns an error, matching the documented contract that malformed or partial
  observations never persist a partial envelope. Unit coverage exercises a
  structurally decodable worker result whose malformed action fails closed.
- **Stricter manifest parsing:** release-manifest decoding uses the strict JSON
  decoder, rejecting duplicate or case-folded duplicate keys, unknown fields and
  trailing data. Duplicate-key detection in shared strict JSON decoding is
  case-insensitive to match Go struct field matching.
- **Documentation and example consistency:** corrected the `spec.cancel` YAML
  indentation example, documented the remaining-lifecycle bound on Job
  `activeDeadlineSeconds`, fixed the superseded-version sentence, updated the
  examples archive version, and documented the exact hosted-CI external-Docker
  conditions.
- **Private case-study boundary:** the public EvalGate audit/repair narrative is
  now [docs/case-study-evalgate.md](case-study-evalgate.md). The separate
  sanitized Northlift delivery-platform case study required by the plan is
  maintained outside the public repository as a private draft pending separate
  publication approval, and the public narrative no longer claims otherwise.
- **Consistent E2E image import:** `scripts/e2e.sh` saves each versioned image
  archive once, imports that exact archive with `kind load image-archive`, and
  has `scripts/e2e.py` inspect the same archive for its release-manifest
  identities.
- **Complete post-publication attachments:** post-publication verification
  writes and uploads `post-publication-verification-exports.tgz` alongside its
  receipt, and the receipt names that archive; SHA256SUMS covers both new
  attachments, and the README download loop includes every checksummed asset.
  The examples archive is consistently versioned `0.1.3`.

## Published artifacts

The release contains the Helm chart, manager and worker saved image archives,
gate/manager binaries, examples archive, license/notice, release manifest, E2E
summary and fresh execution exports, clean-cluster verification receipt and
export archive, and the post-publication receipt plus its own export archive.
`release-verification.json`, `post-publication-verification.json` and the
attached `e2e-summary.json` are the evidence of record for the exact tag.

## Compatibility and limitations

Tested on Kind v0.33.0 with Kubernetes v1.37.0, Helm v4.3.0 and Linux amd64.
Fixtures are deterministic and synthetic; this is not a hostile-code sandbox,
requires no GPU, paid endpoint, credentials or cloud account, and makes no
production HA claim. NetworkPolicy enforcement depends on the CNI. Prometheus
counters are process-local. The evidence digest is an integrity checksum, not a
cryptographic signature; obtain exports from an authenticated fresh API/CI
channel. Removing the chart retains the CRD and existing records by design.
