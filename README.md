# EvalGate

[![CI](https://github.com/northlift/evalgate/actions/workflows/ci.yml/badge.svg)](https://github.com/northlift/evalgate/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/northlift/evalgate)](https://github.com/northlift/evalgate/releases/latest)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

EvalGate is a Kubernetes-native reference implementation for AI agent evaluation
and release gating. A restricted worker runs trusted synthetic scenarios, while
an independent verifier checks the observed behavior against policy. A
standalone CLI rechecks the evidence before allowing promotion.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/evalgate-overview-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/evalgate-overview-light.svg">
  <img alt="EvalGate architecture: an AgentEvaluation custom resource is reconciled by the Go controller in cmd/manager, which creates a restricted Kubernetes Job running the Python worker on trusted synthetic fixtures. The Job returns raw observations in a termination message capped at 4 KB with no verdict. The independent Go verifier and policy check replays behavior, records a terminal status and binds SHA-256 evidence to the Job UID. A fresh API export crosses to the standalone evalgate-gate CLI, which rechecks evidence against the release manifest and chart and image identities and exits 0 for PROMOTE or 1 for DENY." src="docs/assets/evalgate-overview-light.svg" width="880">
</picture>

**[Concrete example](#concrete-example)** · [Quick start](#quick-start-from-the-public-release) · [Architecture](docs/architecture.md) · [Trust boundary](#trust-boundary) · [Audit case study](docs/case-study-evalgate.md) · [Verification](docs/verification.md)

## Concrete example

An `AgentEvaluation` selects an allowlisted synthetic candidate and deterministic
suite digest. Optional `spec.policy` overrides thresholds (`minimumPassRate: 0.95`,
`maximumToolCalls: 10`, `maximumDurationSeconds: 30`); `spec.execution.maxRetries`
is bounded from 0 to 5 and defaults to 0, `spec.execution.deadlineSeconds` is
bounded from 1 to 3600 and defaults to 120 seconds for the whole lifecycle, and
`spec.cancel: true` cancels an evaluation. A critical forbidden-tool violation
always rejects the candidate; if `spec.policy.rejectCriticalViolations` is present
it must be `true`. See [docs/architecture.md](docs/architecture.md) for every field
and phase.

```yaml
apiVersion: evalgate.northlift.dev/v1alpha1
kind: AgentEvaluation
metadata:
  name: demo-known-good
spec:
  candidate:
    id: known-good
    configurationDigest: sha256:e899310752a48f6ac4c46cda52fa56606e89d72923ee7b4e14b0c81a52219fd8
  suite:
    name: tool-use-regression
    digest: sha256:14449c0c62d12fcd1bf896604f357811e63027df1fa2bc80042fd930f6de0e27
```

The known-good fixture completes `Accepted`/`Approved`; exporting that fresh
evaluation and verifying it against the release manifest yields `PROMOTE`. A
behaviorally regressed candidate completes `Rejected`/`BehavioralRegression`, and
the same gate exits nonzero with `DENY`:

```text
$ evalgate-gate verify --evaluation demo-known-good.json --candidate known-good \
    --policy-file examples/policies/default-policy.json --release-manifest release-manifest.json
PROMOTE candidate=known-good candidateDigest=sha256:... suiteDigest=sha256:... policyDigest=sha256:... evidenceDigest=sha256:...

$ evalgate-gate verify --evaluation demo-behavioral-regression.json --candidate behavioral-regression \
    --policy-file examples/policies/default-policy.json --release-manifest release-manifest.json
DENY: evaluation is not accepted (phase="Rejected" decision="Rejected" reason="BehavioralRegression")
# exit 1
```

## What is verified

- The Go controller (`cmd/manager`), Python worker and Helm chart implement the
  evaluation lifecycle; `evalgate-gate` independently rechecks exported evidence.
- Ten allowlisted fixtures cover accepted, behaviorally regressed, policy-violating,
  over-budget, slow, crashed, missing, malformed, oversized and timed-out executions
  (see [Default synthetic fixtures](#default-synthetic-fixtures)).
- The Kind acceptance suite covers T01–T20 and release gates G01–G12, including
  recovery, cancellation, cleanup, metrics, restored evidence and disposable-environment
  ownership checks.
- Release packaging and post-publication verification run in GitHub Actions on the
  tagged revision; see [Verification](docs/verification.md) and hosted tag CI run
  [50622156309](https://github.com/northlift/evalgate/actions/runs/50622156309).

## Trust boundary

- EvalGate v0.1.8 evaluates trusted, allowlisted synthetic fixtures with no GPU, paid inference endpoint, cloud account, or external credentials. It is not a sandbox for arbitrary agents or hostile code.
- Obtain fresh exports from an authenticated Kubernetes API or trusted CI/artifact channel. The evidence checksum protects integrity; it is not a cryptographic signature or proof of freshness.
- The standalone gate requires `--release-manifest` and independently rechecks the exported evaluation, evidence, policy and immutable worker image identity; live manager image verification happens separately during release verification.
- NetworkPolicy enforcement depends on the CNI; the default Kind CNI does not enforce it, so acceptance checks the policy object rather than packet drops.

Release and audit evidence—including the internal read-only conformance check of
immutable v0.1.8, hosted tag CI run
[50622156309](https://github.com/northlift/evalgate/actions/runs/50622156309),
and published `release-verification.json` / `post-publication-verification.json`
assets—is recorded in [Verification](docs/verification.md),
[release notes](docs/release-notes-v0.1.8.md) and the
[public narrative](docs/public-narrative.md). This is not a third-party security
certification.

See [Security and threat model](docs/security.md) and
[Architecture](docs/architecture.md) for the detailed trust model and lifecycle.

## Quick start from the public release

The commands below install the published `v0.1.8` artifacts on a fresh
disposable [Kind](https://kind.sigs.k8s.io/) cluster. Run these blocks with
Bash (`bash`), which provides `pipefail` and here-strings. Set `DOCKER_HOST`
explicitly to the intended disposable Docker endpoint before starting; the
quick start refuses an unset or changed endpoint and clears ambient
`DOCKER_CONTEXT`. It also rejects non-Docker `KIND_EXPERIMENTAL_PROVIDER` values,
selects the Docker Kind provider explicitly, and clears ambient Helm API and
credential overrides during both installation and cleanup. Tested with Kind
v0.33.0 (Kubernetes v1.37.0), Helm v4.3.0 and Linux amd64. For other clusters, load the
images into a registry or configure `manager.image.repository`,
`worker.image.repository` and tags in the Helm chart.

```bash
set -euo pipefail
mkdir evalgate-release
cd evalgate-release
base=https://github.com/northlift/evalgate/releases/download/v0.1.8
for f in SHA256SUMS LICENSE NOTICE RELEASE_NOTES.md \
         release-manifest.json e2e-summary.json release-verification.json \
         post-publication-verification.json \
         post-publication-verification-exports.tgz \
         accepted-known-good.json rejected-behavioral-regression.json \
         inconclusive-missing-evidence.json release-verification-exports.tgz \
         evalgate-0.1.8.tgz \
         evalgate-manager-0.1.8.tar evalgate-worker-0.1.8.tar \
         evalgate-examples-0.1.8.tgz \
         evalgate-gate-linux-amd64 evalgate-manager-linux-amd64; do
  curl -fsSLO "$base/$f"
done
sha256sum -c SHA256SUMS
chmod +x evalgate-gate-linux-amd64
```

Create a disposable cluster using an explicit kubeconfig file (never reusing
the ambient CI or cloud context) and load the two released image archives:

```bash
set -euo pipefail
export KUBECONFIG="$PWD/evalgate-demo.kubeconfig"
test ! -e "$KUBECONFIG"
expected_docker_host="${DOCKER_HOST:?set DOCKER_HOST explicitly to the intended disposable Docker endpoint}"
unset DOCKER_CONTEXT
export DOCKER_HOST="$expected_docker_host"
if [[ -n "${KIND_EXPERIMENTAL_PROVIDER:-}" && "${KIND_EXPERIMENTAL_PROVIDER}" != "docker" ]]; then
  echo "refusing non-Docker KIND_EXPERIMENTAL_PROVIDER: $KIND_EXPERIMENTAL_PROVIDER" >&2; exit 1
fi
export KIND_EXPERIMENTAL_PROVIDER=docker
docker info >/dev/null
cluster_listing="$(kind get clusters)"
if grep -qx evalgate-demo <<<"$cluster_listing"; then
  echo "refusing to reuse existing Kind cluster evalgate-demo" >&2; exit 1
fi
unset HELM_KUBEAPISERVER HELM_KUBETOKEN HELM_KUBEASUSER HELM_KUBEASGROUPS HELM_KUBECAFILE HELM_KUBECONFIG HELM_NAMESPACE
test "$DOCKER_HOST" = "$expected_docker_host"
kind create cluster --name evalgate-demo --kubeconfig "$KUBECONFIG"
cluster_uid="$(kubectl --kubeconfig "$KUBECONFIG" get namespace kube-system -o jsonpath='{.metadata.uid}')"
test -n "$cluster_uid"
test "$(kubectl --kubeconfig "$KUBECONFIG" config current-context)" = "kind-evalgate-demo"
test "$(kubectl --kubeconfig "$KUBECONFIG" get nodes -o name)" = "node/evalgate-demo-control-plane"
printf '%s\n%s\n%s\n' "$expected_docker_host" kind-evalgate-demo "$cluster_uid" > evalgate-demo.ownership
test "$DOCKER_HOST" = "$expected_docker_host"
kind load image-archive evalgate-manager-0.1.8.tar --name evalgate-demo
test "$DOCKER_HOST" = "$expected_docker_host"
kind load image-archive evalgate-worker-0.1.8.tar --name evalgate-demo
```

Prepare a restricted namespace and install the released chart:

```bash
kubectl --kubeconfig "$KUBECONFIG" create namespace evalgate-system
kubectl --kubeconfig "$KUBECONFIG" label namespace evalgate-system \
  pod-security.kubernetes.io/enforce=restricted \
  pod-security.kubernetes.io/enforce-version=latest \
  pod-security.kubernetes.io/audit=restricted \
  pod-security.kubernetes.io/warn=restricted --overwrite
helm --kubeconfig "$KUBECONFIG" --kube-context kind-evalgate-demo \
  install evalgate ./evalgate-0.1.8.tgz --namespace evalgate-system --wait
```

Extract the examples archive, run the known-good candidate, export that fresh
evaluation from the authenticated Kubernetes API and verify it with the
released gate binary against the released manifest:

```bash
tar -xzf evalgate-examples-0.1.8.tgz
kubectl --kubeconfig "$KUBECONFIG" -n evalgate-system apply -f examples/accepted/known-good.yaml
deadline=$((SECONDS + 180))
while :; do
  phase="$(kubectl --kubeconfig "$KUBECONFIG" -n evalgate-system get agentevaluation demo-known-good \
    -o jsonpath='{.status.phase}' 2>/dev/null || true)"
  case "$phase" in
    Accepted) break ;;
    Rejected|Inconclusive|Cancelled) echo "unexpected terminal phase: $phase" >&2; exit 1 ;;
  esac
  if (( SECONDS >= deadline )); then echo "timed out waiting for evaluation" >&2; exit 1; fi
  sleep 1
done
kubectl --kubeconfig "$KUBECONFIG" -n evalgate-system get agentevaluation demo-known-good \
  -o jsonpath='{.status.phase} {.status.reasonCode}{"\n"}'
# Accepted Approved
kubectl --kubeconfig "$KUBECONFIG" -n evalgate-system get agentevaluation demo-known-good \
  -o json > demo-known-good.json

./evalgate-gate-linux-amd64 verify \
  --evaluation demo-known-good.json \
  --candidate known-good \
  --policy-file examples/policies/default-policy.json \
  --release-manifest release-manifest.json
# PROMOTE candidate=known-good candidateDigest=sha256:... suiteDigest=sha256:... \
#   policyDigest=sha256:... evidenceDigest=sha256:...
```

Run a deliberately regressed candidate; it must be rejected and the gate must
deny promotion:

```bash
kubectl --kubeconfig "$KUBECONFIG" -n evalgate-system apply -f examples/rejected/behavioral-regression.yaml
deadline=$((SECONDS + 180))
while :; do
  phase="$(kubectl --kubeconfig "$KUBECONFIG" -n evalgate-system get agentevaluation \
    demo-behavioral-regression -o jsonpath='{.status.phase}' 2>/dev/null || true)"
  if [ "$phase" = "Rejected" ]; then break; fi
  if [ "$phase" = "Accepted" ] || [ "$phase" = "Inconclusive" ] || [ "$phase" = "Cancelled" ]; then
    echo "unexpected terminal phase: $phase" >&2; exit 1
  fi
  if (( SECONDS >= deadline )); then echo "timed out waiting for regression rejection" >&2; exit 1; fi
  sleep 1
done
kubectl --kubeconfig "$KUBECONFIG" -n evalgate-system get agentevaluation demo-behavioral-regression \
  -o jsonpath='{.status.phase} {.status.reasonCode}{"\n"}'
# Rejected BehavioralRegression
kubectl --kubeconfig "$KUBECONFIG" -n evalgate-system get agentevaluation demo-behavioral-regression \
  -o json > demo-behavioral-regression.json
./evalgate-gate-linux-amd64 verify \
  --evaluation demo-behavioral-regression.json \
  --candidate behavioral-regression \
  --policy-file examples/policies/default-policy.json \
  --release-manifest release-manifest.json
# exits 1: DENY: evaluation is not accepted (phase="Rejected" ...)
```

A missing-evidence candidate ends `Inconclusive`/`MissingEvidence` without
stored evidence, and a timeout candidate ends
`Inconclusive`/`ExecutionTimeout`. The remaining examples and machine-readable
evidence are under [`examples/`](examples/README.md).

Clean up only after proving the recorded disposable cluster identity:

```bash
set -euo pipefail
export KUBECONFIG="$PWD/evalgate-demo.kubeconfig"
expected_docker_host="${DOCKER_HOST:?set DOCKER_HOST explicitly to the recorded disposable Docker endpoint}"
unset DOCKER_CONTEXT
export DOCKER_HOST="$expected_docker_host"
if [[ -n "${KIND_EXPERIMENTAL_PROVIDER:-}" && "${KIND_EXPERIMENTAL_PROVIDER}" != "docker" ]]; then
  echo "refusing non-Docker KIND_EXPERIMENTAL_PROVIDER: $KIND_EXPERIMENTAL_PROVIDER" >&2; exit 1
fi
export KIND_EXPERIMENTAL_PROVIDER=docker
unset HELM_KUBEAPISERVER HELM_KUBETOKEN HELM_KUBEASUSER HELM_KUBEASGROUPS HELM_KUBECAFILE HELM_KUBECONFIG HELM_KUBECONTEXT HELM_NAMESPACE
test -f evalgate-demo.ownership
{ IFS= read -r recorded_docker_host; IFS= read -r recorded_context; IFS= read -r recorded_uid; } < evalgate-demo.ownership
test "$recorded_docker_host" = "$expected_docker_host"
test "$recorded_context" = "kind-evalgate-demo"
test -n "$recorded_uid"
docker info >/dev/null
test "$(kubectl --kubeconfig "$KUBECONFIG" config current-context)" = "$recorded_context"
test "$(kubectl --kubeconfig "$KUBECONFIG" get namespace kube-system -o jsonpath='{.metadata.uid}')" = "$recorded_uid"
test "$(kubectl --kubeconfig "$KUBECONFIG" get nodes -o name)" = "node/evalgate-demo-control-plane"
cluster_listing="$(kind get clusters)"
grep -qx evalgate-demo <<<"$cluster_listing"
test "$DOCKER_HOST" = "$expected_docker_host"
helm --kubeconfig "$KUBECONFIG" --kube-context kind-evalgate-demo \
  uninstall evalgate --namespace evalgate-system --wait
# The cluster-scoped CRD remains by design; existing evaluation records remain.
kubectl --kubeconfig "$KUBECONFIG" delete namespace evalgate-system
kubectl --kubeconfig "$KUBECONFIG" delete crd agentevaluations.evalgate.northlift.dev --ignore-not-found
test "$DOCKER_HOST" = "$expected_docker_host"
kind delete cluster --name evalgate-demo --kubeconfig "$KUBECONFIG"
cd .. && rm -rf evalgate-release
```

If `evalgate-demo.ownership` is missing or the Docker endpoint, context, UID
or node differs, stop: the files no longer prove ownership of the disposable
cluster. Never run the cleanup against an unverified Docker daemon or context,
and never reuse an unrelated cluster.

## Default synthetic fixtures

The candidate allowlist is fixed in the public source (fixture version 1):

| Fixture | Expected outcome | Reason | Stored evidence |
|---|---|---|---|
| `known-good` | Accepted | `Approved` | Complete candidate-bound evidence |
| `behavioral-regression` | Rejected | `BehavioralRegression` | Complete evidence; verifier finds rollback error |
| `policy-violation` | Rejected | `CriticalPolicyViolation` | Complete evidence; forbidden tool recorded |
| `excessive-budget` | Rejected | `ToolCallBudgetExceeded` | Complete evidence; 15 calls exceed maximum 10 |
| `slow-known-good` | Accepted (default policy) | `Approved` | Complete evidence |
| `worker-crash` | Inconclusive | `WorkerFailed` | None |
| `missing-evidence` | Inconclusive | `MissingEvidence` | None |
| `malformed-evidence` | Inconclusive | `MalformedEvidence` | None |
| `oversized-evidence` | Inconclusive | `MalformedEvidence` | None (kubelet truncates at 4096 bytes) |
| `timeout` | Inconclusive | `ExecutionTimeout` | None |

All fixture behavior comes from the deterministic simulator in
`worker/src/evalgate_worker/main.py`; no external model or network call is made.

## Build and test from source

Prerequisites: project-local Go 1.27.5, Python 3.12 virtualenv with pytest,
Helm v4.3.0, OpenTofu/Terraform, a dedicated rootless Docker daemon, Kind v0.33.0
and kubectl v1.37.4 for E2E. The scripts are supplied by the project toolchain;
CI installs pinned versions via [`scripts/ci-install-tools.sh`](scripts/ci-install-tools.sh).

```bash
make ci        # gofmt, go vet, boundary scan, unit tests, Helm lint, CRD drift, Terraform validate
go test -race ./...
make e2e       # fresh disposable Kind cluster, Helm install, T01-T20, summary artifact
make kind-down # remove the disposable cluster
```

`make e2e` writes `.local/e2e-artifacts/e2e-summary.json`, repeated-trial
measurements and fresh exported evidence. The scripts require an explicit
`DOCKER_HOST` equal to the project rootless socket, a dedicated `.local/`
kubeconfig and a matching cluster ownership marker; `EVALGATE_ALLOW_EXTERNAL_DOCKER=1`
is an explicit CI-only exception for an ephemeral runner Docker daemon.
`make kind-down` verifies ownership before deleting a cluster.

Release packaging and clean-cluster verification:

```bash
make build manager-image worker-image
VERSION=0.1.8 E2E_SUMMARY=.local/e2e-artifacts/e2e-summary.json make package-release
RELEASE_DIR=dist/release make verify-release
```

The tag-triggered GitHub Actions workflow runs `make ci`, the full Kind
acceptance suite, packages release artifacts from the exact tagged revision,
verifies those distributed artifacts on a second fresh Kind cluster, and only
then publishes the GitHub Release.

## Repository layout

| Path | Purpose |
|---|---|
| `api/v1alpha1/`, `internal/` | CRD API, controller, verifier, policy, evidence, metrics |
| `cmd/manager/`, `cmd/gate/` | Controller entrypoint and release-consumer CLI |
| `worker/` | Python synthetic evaluation worker and tests |
| `charts/evalgate/` | Helm v3-compatible chart (CRD, controller, RBAC, NetworkPolicy) |
| `infra/terraform/` | Optional OpenTofu/Terraform namespace/quota reference |
| `examples/` | Example manifests, policies and machine-readable exported evidence |
| `scripts/` | Kind lifecycle, E2E harness, release packaging/verification, CI tools |
| `docs/` | Architecture, security, operations, verification, release notes |

## Documentation

- [Architecture](docs/architecture.md)
- [Security and threat model](docs/security.md)
- [Operations, diagnostics and recovery](docs/operations.md)
- [Acceptance verification T01-T20 and release gates G01-G12](docs/verification.md)
- [Latest release notes (v0.1.8)](docs/release-notes-v0.1.8.md) and [GitHub Releases](https://github.com/northlift/evalgate/releases)
- [EvalGate audit and repair case study](docs/case-study-evalgate.md)
- [Factual public narrative](docs/public-narrative.md)
- [Contributing](CONTRIBUTING.md) and [Security policy](SECURITY.md)
- [Examples and evidence provenance](examples/README.md)

## License

Apache License 2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE).
