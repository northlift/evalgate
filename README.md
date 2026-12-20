# EvalGate

[![CI](https://github.com/northlift/evalgate/actions/workflows/ci.yml/badge.svg)](https://github.com/northlift/evalgate/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/northlift/evalgate)](https://github.com/northlift/evalgate/releases/latest)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

EvalGate is a Kubernetes-native AI agent evaluation and release-verification
platform. It binds an exact candidate identity to real execution, independently
re-verifies behavioral evidence, records a fail-closed `Accepted`, `Rejected`,
`Inconclusive` or `Cancelled` decision, and blocks promotion when evidence is
missing, incomplete, tampered with, or bound to a different candidate, suite,
policy or evaluation.

The default demonstration is fully synthetic and deterministic. It needs no
GPU, paid inference endpoint, external credentials or cloud account, and never
trusts a verdict reported by the execution worker.

> **Scope of v0.1.8:** EvalGate runs trusted, allowlisted synthetic evaluation
> fixtures. It is not a sandbox for hostile LLM code and does not evaluate
> arbitrary user-supplied agents. See [Security](docs/security.md) for the
> precise trust model and limitations. Independent audits of v0.1.1 through
> v0.1.7 returned PARTIAL; v0.1.8 closes remaining Kind provider and cleanup
> Helm-override selection gaps while retaining strict evidence, recovery,
> environment and post-publication checks. An internal read-only conformance
> check of immutable v0.1.8 found no remaining release-blocking defects. The
> publicly verifiable evidence is the hosted tag CI run
> [50622156309](https://github.com/northlift/evalgate/actions/runs/50622156309)
> and the published `release-verification.json` and
> `post-publication-verification.json` release assets; this is not a
> third-party security certification.

## How it works

```mermaid
flowchart LR
    CR[AgentEvaluation CR] --> C[EvalGate controller]
    C -->|creates owned Job| J[Execution Job]
    J --> W[Python worker]
    W -->|raw observations, no verdict| E[Termination evidence]
    C -->|reads and digest-checks| E
    C --> V[Independent verifier]
    V --> P[Policy decision]
    P -->|status + evidence| CR
    CR --> G[evalgate-gate verify]
    G -->|PROMOTE / DENY| Release[Release gate]
```

1. A namespaced `AgentEvaluation` (`evalgate.northlift.dev/v1alpha1`) names an
   allowlisted candidate, an exact canonical suite digest and optional policy
   thresholds.
2. The Go controller validates the request, creates a restricted Kubernetes
   `Job` with deterministic identity `<uid>-g<generation>-a<attempt>`, and
   waits for completion.
3. The Python worker executes the pinned synthetic scenarios and writes only
   raw tool calls, annotations and final synthetic state to the termination
   log. It reports no verdict.
4. The controller hashes and validates the 4096-byte-limited evidence, then
   independently re-runs the verifier and policy decision. Only complete,
   correctly bound evidence can produce `Accepted` or a behavioral rejection.
5. The standalone `evalgate-gate` CLI re-checks an exported `AgentEvaluation`
   and prints `PROMOTE` with candidate, suite, policy and evidence digests, or
   exits non-zero with `DENY`. It never trusts status alone.

**Gate trust boundary:** `evalgate-gate verify` proves that an exported object is
internally consistent, digest-valid and behaviorally/policy accepted; it does
not authenticate who produced the JSON file. Obtain exports from the
authenticated Kubernetes API (or an equivalent trusted CI/artifact channel).
The evidence digest is an integrity checksum, not a signature. `evalgate-gate verify` also requires `--release-manifest` and binds the exported request, stored evidence, Job UID, timestamps/attempt/deadline, observed worker image and immutable image ID to the published release target. It validates the release revision, chart and image inventory in that manifest, but does not discover the manager's live image ID from an exported evaluation; release verification binds the running manager Pod image ID to the manifest separately. An authentic old export for the identical immutable release target cannot be distinguished from a fresh one without an external freshness/UID source; consumers must obtain exports from the intended authenticated API/CI channel.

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

## API example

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

Optional `spec.policy` overrides thresholds (`minimumPassRate: 0.95`,
`maximumToolCalls: 10`, `maximumDurationSeconds: 30`). A critical forbidden-tool
violation always rejects the candidate; if `spec.policy.rejectCriticalViolations`
is present it must be `true`. `spec.execution.maxRetries` is bounded from 0 to 5
and defaults to 0; `spec.execution.deadlineSeconds` is bounded from 1 to 3600
and defaults to 120 seconds for the whole lifecycle; `spec.cancel: true`
cancels an evaluation.
The API is single-namespace and namespaced; see
[docs/architecture.md](docs/architecture.md) for every field and phase.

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
- [v0.1.8 release notes](docs/release-notes-v0.1.8.md), [v0.1.7 release notes](docs/release-notes-v0.1.7.md), [v0.1.6 release notes](docs/release-notes-v0.1.6.md), [v0.1.5 release notes](docs/release-notes-v0.1.5.md), [v0.1.4 release notes](docs/release-notes-v0.1.4.md), [v0.1.3 release notes](docs/release-notes-v0.1.3.md), [v0.1.2 release notes](docs/release-notes-v0.1.2.md), [v0.1.1 release notes](docs/release-notes-v0.1.1.md) and [v0.1.0 release notes](docs/release-notes-v0.1.0.md)
- [EvalGate audit and repair case study](docs/case-study-evalgate.md)
- [Factual public narrative](docs/public-narrative.md)
- [Contributing](CONTRIBUTING.md) and [Security policy](SECURITY.md)
- [Examples and evidence provenance](examples/README.md)

## License

Apache License 2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE).
