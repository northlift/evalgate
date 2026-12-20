#!/usr/bin/env bash
# Build a checksummed release bundle from an exact, clean source revision.
# Used by the tag-triggered GitHub Actions release workflow and locally.
set -euo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"
export ROOT

: "${VERSION:?set VERSION to the chart version without a leading v, for example 0.1.0}"
[[ "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "VERSION must be semver x.y.z" >&2; exit 2; }
RELEASE_DIR="${RELEASE_DIR:-$ROOT/dist/release}"
real_release_dir="$(realpath -m -- "$RELEASE_DIR")"
real_dist_dir="$(realpath -m -- "$ROOT/dist")"
[[ "$real_release_dir" == "$real_dist_dir/"* && "$real_release_dir" != "$real_dist_dir" ]] || {
  echo "RELEASE_DIR must resolve to a subdirectory of $ROOT/dist: $RELEASE_DIR" >&2
  exit 2
}
[[ ! -L "$RELEASE_DIR" ]] || { echo "RELEASE_DIR must not be a symlink: $RELEASE_DIR" >&2; exit 2; }
RELEASE_DIR="$real_release_dir"
E2E_SUMMARY="${E2E_SUMMARY:-$ROOT/dist/e2e-evidence/e2e-summary.json}"
RELEASE_NOTES="$ROOT/docs/release-notes-v${VERSION}.md"

if git -C "$ROOT" rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  if [[ -n "$(git -C "$ROOT" status --porcelain)" ]]; then
    echo "refusing to package a dirty worktree; commit changes first" >&2
    git -C "$ROOT" status --short >&2
    exit 2
  fi
  REVISION="$(git -C "$ROOT" rev-parse HEAD)"
else
  echo "refusing to package outside a git work tree" >&2
  exit 2
fi

[[ -f "$E2E_SUMMARY" ]] || { echo "missing e2e summary: $E2E_SUMMARY" >&2; exit 2; }
[[ -f "$RELEASE_NOTES" ]] || { echo "missing release notes: $RELEASE_NOTES" >&2; exit 2; }
[[ -x "$ROOT/dist/bin/manager" && -x "$ROOT/dist/bin/gate" ]] || { echo "run make build first" >&2; exit 2; }

rm -rf "$RELEASE_DIR"
mkdir -p "$RELEASE_DIR"

# Publish the exact tested images under version tags, then save portable archives.
docker image inspect "evalgate-manager:local" >/dev/null
docker image inspect "evalgate-worker:local" >/dev/null
docker tag "evalgate-manager:local" "evalgate-manager:${VERSION}"
docker tag "evalgate-worker:local" "evalgate-worker:${VERSION}"
docker save "evalgate-manager:${VERSION}" -o "$RELEASE_DIR/evalgate-manager-${VERSION}.tar"
docker save "evalgate-worker:${VERSION}" -o "$RELEASE_DIR/evalgate-worker-${VERSION}.tar"
chmod 0644 "$RELEASE_DIR/evalgate-manager-${VERSION}.tar" "$RELEASE_DIR/evalgate-worker-${VERSION}.tar"

install -m 0755 "$ROOT/dist/bin/gate" "$RELEASE_DIR/evalgate-gate-linux-amd64"
install -m 0755 "$ROOT/dist/bin/manager" "$RELEASE_DIR/evalgate-manager-linux-amd64"
cp "$ROOT/LICENSE" "$RELEASE_DIR/LICENSE"
[[ -f "$ROOT/NOTICE" ]] && cp "$ROOT/NOTICE" "$RELEASE_DIR/NOTICE"
cp "$RELEASE_NOTES" "$RELEASE_DIR/RELEASE_NOTES.md"
cp "$E2E_SUMMARY" "$RELEASE_DIR/e2e-summary.json"
E2E_DIR="$(dirname "$E2E_SUMMARY")"
for export_name in accepted-known-good.json rejected-behavioral-regression.json inconclusive-missing-evidence.json; do
  [[ -s "$E2E_DIR/$export_name" ]] || { echo "missing required e2e export $E2E_DIR/$export_name" >&2; exit 2; }
  cp "$E2E_DIR/$export_name" "$RELEASE_DIR/$export_name"
done

helm package "$ROOT/charts/evalgate" --destination "$RELEASE_DIR" >/dev/null
CHART_FILE="$RELEASE_DIR/evalgate-${VERSION}.tgz"
[[ -f "$CHART_FILE" ]] || { echo "helm package did not produce $CHART_FILE" >&2; exit 1; }
helm show chart "$CHART_FILE" | grep -Eq "^version: ${VERSION}$" || { echo "chart version does not match VERSION" >&2; exit 1; }

tar -C "$ROOT" --sort=name --mtime='UTC 2026-01-01' --owner=0 --group=0 --numeric-owner \
  -czf "$RELEASE_DIR/evalgate-examples-${VERSION}.tgz" examples

python3 - "$RELEASE_DIR" "$VERSION" "$REVISION" <<'PY'
import hashlib
import json
import os
import subprocess
import sys
from datetime import datetime, timezone
from pathlib import Path

sys.path.insert(0, os.path.join(os.environ["ROOT"], "scripts"))
release_dir = Path(sys.argv[1])
version = sys.argv[2]
revision = sys.argv[3]


def image_info(name: str) -> dict:
    from image_archive import inspect_saved_image

    image = f"{name}:{version}"
    image_id = subprocess.check_output(
        ["docker", "image", "inspect", "--format", "{{.Id}}", image], text=True
    ).strip()
    archive_name = f"{name}-{version}.tar"
    archive_path = release_dir / archive_name
    archive_info = inspect_saved_image(archive_path, image_id)
    return {
        "reference": image,
        **archive_info,
        "archive": archive_name,
        "archiveSha256": digest(archive_name),
    }


def digest(name: str) -> str:
    h = hashlib.sha256()
    with (release_dir / name).open("rb") as fh:
        for chunk in iter(lambda: fh.read(1024 * 1024), b""):
            h.update(chunk)
    return "sha256:" + h.hexdigest()


chart = f"evalgate-{version}.tgz"
e2e_exports = [
    "accepted-known-good.json",
    "rejected-behavioral-regression.json",
    "inconclusive-missing-evidence.json",
]
for export_name in e2e_exports:
    assert (release_dir / export_name).is_file(), f"required e2e export missing: {export_name}"
manifest = {
    "schema": "evalgate.release-manifest/v1",
    "product": "EvalGate",
    "version": version,
    "tag": f"v{version}",
    "sourceRevision": revision,
    "builtAt": datetime.now(timezone.utc).replace(microsecond=0).isoformat().replace("+00:00", "Z"),
    "license": "Apache-2.0",
    "chart": {
        "name": "evalgate",
        "version": version,
        "file": chart,
        "sha256": digest(chart),
    },
    "images": [
        {**image_info("evalgate-manager"), "base": "scratch"},
        {
            **image_info("evalgate-worker"),
            "base": "python:3.12.12-slim@sha256:f3fa41d74a768c2fce8016b98c191ae8c1bacd8f1152870a3f9f87d350920b7c",
        },
    ],
    "binaries": [
        {"name": "evalgate-gate", "platform": "linux/amd64", "file": "evalgate-gate-linux-amd64"},
        {"name": "evalgate-manager", "platform": "linux/amd64", "file": "evalgate-manager-linux-amd64"},
    ],
    "examples": {"file": f"evalgate-examples-{version}.tgz"},
    "evidence": {
        "e2eSummary": "e2e-summary.json",
        "e2eExports": e2e_exports,
        "releaseVerification": "release-verification.json (attached by release workflow after clean-cluster verification)",
        "releaseVerificationExports": "release-verification-exports.tgz (attached by release workflow after clean-cluster verification)",
    },
    "compatibility": {
        "kubernetesTested": "v1.37.0",
        "kind": "v0.33.0",
        "helm": "v4.3.0",
        "go": "go1.27.5",
        "pythonWorker": "3.12.12",
        "opentofuValidated": "1.13.11",
    },
}
(release_dir / "release-manifest.json").write_text(json.dumps(manifest, indent=2) + "\n", encoding="utf-8")
PY

rm -f "$RELEASE_DIR/SHA256SUMS"
(
  cd "$RELEASE_DIR"
  LC_ALL=C sha256sum $(LC_ALL=C ls -1 | LC_ALL=C sort) > SHA256SUMS
)
python3 "$ROOT/scripts/scan-release-artifacts.py" "$RELEASE_DIR"
echo "release bundle created at $RELEASE_DIR for revision $REVISION"
(cd "$RELEASE_DIR" && cat SHA256SUMS)
