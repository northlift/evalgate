#!/usr/bin/env bash
# Build images, create a fresh disposable Kind cluster and run the EvalGate
# acceptance suite T01-T20. The cluster is left for inspection/debugging;
# run `make clean` (or scripts/kind-down.sh) to remove it.
set -euo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"

export ROOT NAMESPACE MANAGER_IMAGE WORKER_IMAGE GATE_BIN HELM_RELEASE CLUSTER_NAME KUBECONFIG OWNERSHIP_FILE
ARTIFACT_DIR="$ROOT/.local/e2e-artifacts"
export ARTIFACT_DIR
mkdir -p "$ARTIFACT_DIR"

"$ROOT/scripts/kind-down.sh" >/dev/null 2>&1 || true
make -C "$ROOT" build manager-image worker-image > "$ARTIFACT_DIR/build.log" 2>&1 || {
  cat "$ARTIFACT_DIR/build.log" >&2
  exit 1
}
"$ROOT/scripts/kind-up.sh"
kind load docker-image --name "$CLUSTER_NAME" "$MANAGER_IMAGE" "$WORKER_IMAGE"
python3 "$ROOT/scripts/e2e.py"
