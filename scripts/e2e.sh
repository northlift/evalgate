#!/usr/bin/env bash
# Build images, create a fresh disposable Kind cluster and run the EvalGate
# acceptance suite T01-T20. The cluster is left for inspection/debugging;
# run `make clean` (or scripts/kind-down.sh) to remove it.
set -euo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"

VERSION="${VERSION:-$(sed -n 's/^VERSION ?= //p' "$ROOT/Makefile")}"
MANAGER_IMAGE="evalgate-manager:${VERSION}"
WORKER_IMAGE="evalgate-worker:${VERSION}"
ARTIFACT_DIR="$ROOT/.local/e2e-artifacts"
MANAGER_ARCHIVE="$ARTIFACT_DIR/evalgate-manager-${VERSION}.tar"
WORKER_ARCHIVE="$ARTIFACT_DIR/evalgate-worker-${VERSION}.tar"
export ROOT NAMESPACE MANAGER_IMAGE WORKER_IMAGE GATE_BIN HELM_RELEASE CLUSTER_NAME KUBECONFIG OWNERSHIP_FILE VERSION
export ARTIFACT_DIR MANAGER_ARCHIVE WORKER_ARCHIVE
mkdir -p "$ARTIFACT_DIR"

"$ROOT/scripts/kind-down.sh"
make -C "$ROOT" build manager-image worker-image \
  MANAGER_IMAGE=evalgate-manager:local WORKER_IMAGE=evalgate-worker:local \
  > "$ARTIFACT_DIR/build.log" 2>&1 || {
  cat "$ARTIFACT_DIR/build.log" >&2
  exit 1
}
docker tag evalgate-manager:local "$MANAGER_IMAGE"
docker tag evalgate-worker:local "$WORKER_IMAGE"
docker image save "$MANAGER_IMAGE" -o "$MANAGER_ARCHIVE"
docker image save "$WORKER_IMAGE" -o "$WORKER_ARCHIVE"
"$ROOT/scripts/kind-up.sh"
kind load image-archive "$MANAGER_ARCHIVE" --name "$CLUSTER_NAME"
kind load image-archive "$WORKER_ARCHIVE" --name "$CLUSTER_NAME"
python3 "$ROOT/scripts/e2e.py"
