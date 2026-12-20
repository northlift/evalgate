#!/usr/bin/env bash
# Create the dedicated disposable Kind cluster used for EvalGate verification.
set -euo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"

mkdir -p "$(dirname "$KUBECONFIG")"
if kind get clusters | grep -qx "$CLUSTER_NAME"; then
  echo "Kind cluster $CLUSTER_NAME already exists"
else
  # A fresh project-owned kubeconfig is required for a fresh owned cluster.
  rm -f "$KUBECONFIG" "$OWNERSHIP_FILE"
  kind create cluster \
    --name "$CLUSTER_NAME" \
    --kubeconfig "$KUBECONFIG" \
    --wait 120s
fi
context="$(kubectl --kubeconfig "$KUBECONFIG" config current-context)"
[[ "$context" == "kind-$CLUSTER_NAME" ]] || { echo "unexpected Kind context: $context" >&2; exit 2; }
uid="$(kubectl --kubeconfig "$KUBECONFIG" get namespace kube-system -o jsonpath='{.metadata.uid}')"
[[ -n "$uid" ]] || { echo "unable to record disposable cluster identity" >&2; exit 2; }
if [[ -f "$OWNERSHIP_FILE" ]]; then
  require_owned_cluster
else
  write_ownership_marker "$context" "$uid"
fi
require_owned_cluster
kubectl --kubeconfig "$KUBECONFIG" get nodes -o wide
