#!/usr/bin/env bash
# Delete only the dedicated disposable EvalGate Kind cluster and local kubeconfig.
set -euo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"

if kind get clusters | grep -qx "$CLUSTER_NAME"; then
  require_owned_cluster
  kind delete cluster --name "$CLUSTER_NAME" --kubeconfig "$KUBECONFIG"
  rm -f "$KUBECONFIG" "$OWNERSHIP_FILE"
elif [[ -f "$OWNERSHIP_FILE" ]]; then
  # No cluster remains; remove only the project-owned stale marker/kubeconfig.
  rm -f "$KUBECONFIG" "$OWNERSHIP_FILE"
else
  echo "no owned Kind cluster or ownership marker present for $CLUSTER_NAME; nothing to remove"
fi
