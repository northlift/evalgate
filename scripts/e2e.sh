#!/usr/bin/env bash
# Build images, create a fresh disposable Kind cluster and run the EvalGate
# acceptance suite T01-T20. The cluster is left for inspection/debugging;
# run `make clean` (or scripts/kind-down.sh) to remove it.
set -euo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"

VERSION="${VERSION:-$(sed -n 's/^VERSION ?= //p' "$ROOT/Makefile")}"
MANAGER_IMAGE="evalgate-manager:${VERSION}"
WORKER_IMAGE="evalgate-worker:${VERSION}"
export ROOT NAMESPACE MANAGER_IMAGE WORKER_IMAGE GATE_BIN HELM_RELEASE CLUSTER_NAME KUBECONFIG OWNERSHIP_FILE VERSION
ARTIFACT_DIR="$ROOT/.local/e2e-artifacts"
export ARTIFACT_DIR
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
"$ROOT/scripts/kind-up.sh"
kind load docker-image --name "$CLUSTER_NAME" "$MANAGER_IMAGE"
kind load docker-image --name "$CLUSTER_NAME" "$WORKER_IMAGE"
python3 "$ROOT/scripts/e2e.py"
