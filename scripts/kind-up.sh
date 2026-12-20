#!/usr/bin/env bash
# Create the dedicated disposable Kind cluster used for EvalGate verification.
set -euo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"

cluster_listing="$(kind get clusters)"
if grep -qx "$CLUSTER_NAME" <<<"$cluster_listing"; then
  # Never adopt a pre-existing cluster: it must already carry our marker and
  # match the live disposable cluster identity.
  require_owned_cluster
  echo "verified existing project-owned Kind cluster $CLUSTER_NAME"
else
  [[ ! -e "$OWNERSHIP_FILE" && ! -e "$KUBECONFIG" ]] || fail "stale project ownership state exists without cluster $CLUSTER_NAME; run scripts/kind-down.sh first"
  mkdir -p "$(dirname "$KUBECONFIG")"
  kind create cluster \
    --name "$CLUSTER_NAME" \
    --kubeconfig "$KUBECONFIG" \
    --wait 120s
  context="$(kubectl --kubeconfig "$KUBECONFIG" config current-context)"
  [[ "$context" == "kind-$CLUSTER_NAME" ]] || fail "unexpected Kind context: $context"
  uid="$(kubectl --kubeconfig "$KUBECONFIG" get namespace kube-system -o jsonpath='{.metadata.uid}')"
  [[ -n "$uid" ]] || fail "unable to record disposable cluster identity"
  write_ownership_marker "$context" "$uid"
  require_owned_cluster
fi
kubectl --kubeconfig "$KUBECONFIG" get nodes -o wide
