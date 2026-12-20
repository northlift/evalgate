#!/usr/bin/env bash
# Shared project-local environment and safety defaults for EvalGate scripts.
# Never silently consumes ambient KUBECONFIG or Docker daemon state.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"

if [[ -f "$ROOT/.local/env.sh" ]]; then
  # shellcheck disable=SC1091
  source "$ROOT/.local/env.sh"
fi

# Mandatory harness assertions must never disappear under Python -O or
# PYTHONOPTIMIZE. Reject optimized execution before any cluster or artifact work.
if ! python3 - <<'PY_GUARD'
import sys
if sys.flags.optimize or not __debug__:
    raise SystemExit(1)
PY_GUARD
then
  echo "refusing optimized Python execution; unset PYTHONOPTIMIZE and do not pass -O" >&2
  exit 2
fi

CLUSTER_NAME="${EVALGATE_KIND_CLUSTER:-evalgate-e2e}"
DEFAULT_KUBECONFIG="$ROOT/.local/kubeconfig-evalgate"
KIND_KUBECONFIG_DIR="$ROOT/.local/kind-kubeconfigs"
KUBECONFIG="${EVALGATE_KUBECONFIG:-$DEFAULT_KUBECONFIG}"
export KUBECONFIG
OWNERSHIP_DIR="$ROOT/.local/kind-ownership"
OWNERSHIP_FILE="$OWNERSHIP_DIR/$CLUSTER_NAME"
NAMESPACE="${EVALGATE_NAMESPACE:-evalgate-system}"
MANAGER_IMAGE="${MANAGER_IMAGE:-evalgate-manager:local}"
WORKER_IMAGE="${WORKER_IMAGE:-evalgate-worker:local}"
GATE_BIN="${GATE_BIN:-$ROOT/dist/bin/gate}"
HELM_RELEASE="${EVALGATE_HELM_RELEASE:-evalgate}"
PROJECT_DOCKER_HOST="unix://$ROOT/.local/docker/docker.sock"

fail() {
  echo "$*" >&2
  exit 2
}

[[ "$CLUSTER_NAME" =~ ^[a-z0-9]([-a-z0-9]*[a-z0-9])?$ ]] || fail "invalid disposable Kind cluster name: $CLUSTER_NAME"

# Positive canonical kubeconfig path scoping. Allowed paths are anchored to the
# independently resolved physical project root; anchored project components are
# checked, and the supplied kubeconfig's canonical target must remain inside
# them so symlinks cannot escape (e.g. a symlinked default file or directory).
real_root="$(realpath -e -- "$ROOT")" || fail "unable to resolve project root: $ROOT"
real_kubeconfig="$(realpath -m -- "$KUBECONFIG")" || fail "unable to resolve kubeconfig path: $KUBECONFIG"
anchored_local="$real_root/.local"
anchored_default_kubeconfig="$anchored_local/kubeconfig-evalgate"
anchored_kind_kubeconfig_dir="$anchored_local/kind-kubeconfigs"
real_default_kubeconfig="$(realpath -m -- "$anchored_default_kubeconfig")" || fail "unable to resolve default kubeconfig anchor"
real_kind_kubeconfig_dir="$(realpath -m -- "$anchored_kind_kubeconfig_dir")" || fail "unable to resolve kind kubeconfig directory anchor"
[[ "$real_default_kubeconfig" == "$anchored_default_kubeconfig" ]] || fail "refusing symlinked default kubeconfig path outside project .local: $DEFAULT_KUBECONFIG"
[[ "$real_kind_kubeconfig_dir" == "$anchored_kind_kubeconfig_dir" ]] || fail "refusing symlinked kind kubeconfig directory outside project .local: $KIND_KUBECONFIG_DIR"
if [[ "$real_kubeconfig" != "$real_default_kubeconfig" && "$(dirname "$real_kubeconfig")" != "$real_kind_kubeconfig_dir" ]]; then
  fail "refusing to use a kubeconfig outside the dedicated canonical project paths: $KUBECONFIG"
fi

# Docker endpoint must be explicitly set; never silently inherit a default.
if [[ -z "${DOCKER_HOST:-}" ]]; then
  fail "refusing to run without an explicit DOCKER_HOST (expected $PROJECT_DOCKER_HOST)"
fi
if [[ "$DOCKER_HOST" != "$PROJECT_DOCKER_HOST" ]]; then
  if [[ "${EVALGATE_ALLOW_EXTERNAL_DOCKER:-0}" != "1" ]]; then
    fail "refusing to use a non-project Docker endpoint: $DOCKER_HOST"
  fi
  [[ "${GITHUB_ACTIONS:-}" == "true" && "${CI:-}" == "true" ]] || fail "external Docker override requires an explicit ephemeral GitHub Actions context"
  [[ "$DOCKER_HOST" == "unix:///var/run/docker.sock" ]] || fail "external Docker override is restricted to the hosted runner socket: $DOCKER_HOST"
fi

# Ambient selector and Helm API/credential overrides must not redirect a
# validated invocation to another daemon or Kubernetes API server.
unset DOCKER_CONTEXT
if [[ -n "${KIND_EXPERIMENTAL_PROVIDER:-}" && "${KIND_EXPERIMENTAL_PROVIDER}" != "docker" ]]; then
  fail "refusing non-Docker KIND_EXPERIMENTAL_PROVIDER: $KIND_EXPERIMENTAL_PROVIDER"
fi
export KIND_EXPERIMENTAL_PROVIDER=docker
unset HELM_KUBEAPISERVER HELM_KUBETOKEN HELM_KUBEASUSER HELM_KUBEASGROUPS HELM_KUBECAFILE HELM_KUBECONFIG HELM_KUBECONTEXT HELM_NAMESPACE
export HELM_KUBECONTEXT="kind-$CLUSTER_NAME"

require_owned_cluster() {
  local kubeconfig_flag=(--kubeconfig "$KUBECONFIG")
  [[ -f "$KUBECONFIG" ]] || fail "missing project kubeconfig: $KUBECONFIG"
  local context
  context="$(kubectl "${kubeconfig_flag[@]}" config current-context 2>/dev/null)" || fail "unable to read current-context from $KUBECONFIG"
  [[ "$context" == "kind-$CLUSTER_NAME" ]] || fail "selected context '$context' is not the owned disposable Kind context 'kind-$CLUSTER_NAME'"
  local uid
  uid="$(kubectl "${kubeconfig_flag[@]}" get namespace kube-system -o jsonpath='{.metadata.uid}' 2>/dev/null)" || fail "unable to read disposable cluster identity"
  [[ -n "$uid" ]] || fail "disposable cluster identity is empty"
  local nodes
  nodes="$(kubectl "${kubeconfig_flag[@]}" get nodes -o name 2>/dev/null)" || fail "unable to read disposable cluster nodes"
  grep -qx "node/$CLUSTER_NAME-control-plane" <<<"$nodes" || fail "cluster $context does not expose expected disposable node $CLUSTER_NAME-control-plane"
  [[ -f "$OWNERSHIP_FILE" ]] || fail "missing ownership marker $OWNERSHIP_FILE; refusing to mutate an unowned cluster"
  local marker_context marker_uid
  { IFS= read -r marker_context; IFS= read -r marker_uid; } < "$OWNERSHIP_FILE" || fail "malformed ownership marker $OWNERSHIP_FILE"
  [[ "$marker_context" == "$context" && "$marker_uid" == "$uid" ]] || fail "cluster identity/context does not match the recorded ownership marker"
}

write_ownership_marker() {
  local context="$1" uid="$2"
  mkdir -p "$OWNERSHIP_DIR"
  local tmp="$OWNERSHIP_FILE.tmp.$$"
  printf '%s\n%s\n' "$context" "$uid" > "$tmp"
  mv "$tmp" "$OWNERSHIP_FILE"
}
