#!/usr/bin/env bash
# Install pinned CI-only CLI tools into a runner-local directory and add each
# one to GITHUB_PATH. Downloads are verified against pinned SHA-256 digests.
set -euo pipefail

DEST="${RUNNER_TEMP:-/tmp}/evalgate-ci-tools"
BIN="$DEST/bin"
mkdir -p "$BIN"
export PATH="$BIN:$PATH"

HELM_VERSION="v4.3.0"
HELM_SHA="86584a54def73570558f66f5111cc53dfed56689637ae32c1201205d494f54fb"
KIND_VERSION="v0.33.0"
KIND_SHA="aee6151561422756b764a4ae28e7f44cda5af5a9eead3cc9985112b1de8d8e0d"
KUBECTL_VERSION="v1.37.4"
KUBECTL_SHA="dbb78632a3ce9f64c5dbe98bf4200d3063ef67f806745cdf95caf0e1497f4ca8"
TOFU_VERSION="1.13.11"
TOFU_SHA="3bbd03884e96daa05e11c94ae3d785ba4506d945993c636868eb9b847e3298ba"

fetch_verified() {
  local url="$1" sha="$2" dest="$3"
  curl -fsSL --retry 3 --retry-delay 2 "$url" -o "$dest"
  printf '%s  %s\n' "$sha" "$dest" | sha256sum -c -
}

install_helm() {
  local tgz="$DEST/helm.tar.gz"
  fetch_verified "https://get.helm.sh/helm-${HELM_VERSION}-linux-amd64.tar.gz" "$HELM_SHA" "$tgz"
  tar -xzf "$tgz" -C "$DEST"
  install -m 0755 "$DEST/linux-amd64/helm" "$BIN/helm"
}

install_kind() {
  fetch_verified "https://kind.sigs.k8s.io/dl/${KIND_VERSION}/kind-linux-amd64" "$KIND_SHA" "$BIN/kind"
  chmod 0755 "$BIN/kind"
}

install_kubectl() {
  fetch_verified "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/linux/amd64/kubectl" "$KUBECTL_SHA" "$BIN/kubectl"
  chmod 0755 "$BIN/kubectl"
}

install_tofu() {
  local zip="$DEST/tofu.zip"
  fetch_verified "https://github.com/opentofu/opentofu/releases/download/v${TOFU_VERSION}/tofu_${TOFU_VERSION}_linux_amd64.zip" "$TOFU_SHA" "$zip"
  rm -rf "$DEST/tofu-extract"
  mkdir -p "$DEST/tofu-extract"
  unzip -qo "$zip" -d "$DEST/tofu-extract"
  install -m 0755 "$DEST/tofu-extract/tofu" "$BIN/tofu"
}

if [[ $# -eq 0 ]]; then
  set -- helm kind kubectl tofu
fi

for tool in "$@"; do
  case "$tool" in
    helm) install_helm ;;
    kind) install_kind ;;
    kubectl) install_kubectl ;;
    tofu) install_tofu ;;
    *) echo "unknown tool: $tool" >&2; exit 2 ;;
  esac
done

if [[ -n "${GITHUB_PATH:-}" ]]; then
  echo "$BIN" >> "$GITHUB_PATH"
fi
export PATH="$BIN:$PATH"
helm version --short
if command -v kind >/dev/null 2>&1; then kind version; fi
if command -v kubectl >/dev/null 2>&1; then kubectl version --client; fi
if command -v tofu >/dev/null 2>&1; then tofu version | head -2; fi
