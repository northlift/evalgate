# Security and threat model

## Supported scope

EvalGate v0.1.3 evaluates a fixed allowlist of trusted synthetic fixtures. The
worker code is part of this repository and reads only its embedded suite and
environment configuration. It is **not** a sandbox for arbitrary user code,
untrusted container images, hostile model output or multi-tenant workloads. Do
not add arbitrary candidate images or user-supplied scripts without a separate
security design and review.

## Assets and trust boundaries

| Asset | Protection |
|---|---|
| Evaluation decision integrity | Worker emits raw observations only; controller and gate independently validate schema, identity, digest and policy |
| Candidate binding | Allowlisted fixture IDs, canonical configuration digest, controller-observed immutable worker image ID and release-manifest target matching in the gate; mismatched evidence cannot be accepted |
| Suite and policy binding | Suite digest and policy digest are part of the evidence envelope and rechecked by the gate |
| Kubernetes credentials | Worker ServiceAccount has `automountServiceAccountToken: false`, no RBAC bindings, no service links and a separate identity; controller uses a namespaced Role |
| Host/container execution | Non-root 65532, read-only root filesystem, all capabilities dropped, `RuntimeDefault` seccomp, no privilege escalation, bounded `/tmp`, CPU/memory limits, short termination grace |
| Namespace isolation | Namespace Pod Security `restricted` labels, controller RBAC restricted to one namespace, optional ResourceQuota/LimitRange reference |
| Supply chain | Manager image from `scratch`; worker base pinned by digest `python:3.12.12-slim@sha256:f3fa41d74a768c2fce8016b98c191ae8c1bacd8f1152870a3f9f87d350920b7c`; no worker runtime pip dependencies; GitHub Actions and CI tools pinned to commits/SHA-256; Apache-2.0 |

The controller's Role grants only `get/list/watch` on `agentevaluations`,
`get/update/patch` on `agentevaluations/status`, `get/list/watch/create/delete`
on `jobs`, and `get/list/watch` on `pods` in its watch namespace. It does not
read Secrets, create Pods directly, or have cluster-scoped RBAC.

## Evidence authenticity vs. integrity

The SHA-256 evidence envelope digest detects accidental corruption, partial
tampering and mismatched identity bindings, and `evalgate-gate verify`
independently re-runs the verifier and policy. It is **not a cryptographic
signature**: `evalgate-gate verify` does not authenticate who produced a
caller-supplied JSON file. An attacker who can rewrite the entire exported
object can recompute a self-consistent digest and observations. Therefore:

- Treat `evalgate-gate` input as trusted output obtained from the authenticated
  Kubernetes API (or an equivalent protected CI/artifact channel), not as
  untrusted user input.
- Do not describe the export as cryptographically attributable to a controller
  without an external signing/attestation layer. v0.1.3 has no signing key,
  admission webhook or in-cluster provenance service; signing was explicitly
  optional in the release plan.
- Manual forged status edits that do not also rewrite valid evidence and all
  identity fields are denied, as exercised by T03/T07/T16.
- `evalgate-gate verify` requires an independently supplied `--release-manifest`
  and checks the exported request, status, evidence identity and normalized
  observed worker image digest against all immutable identities derived from
  the distributed worker archive (Docker-reported image ID, config digest, OCI
  manifest digest, archive index digest and any nested OCI index digest), as well as the complete recomputed result summary; an export
  from a different worker artifact is denied.

## Fail-closed behavior

- Oversized (>4096 bytes), malformed, unknown-field or incomplete evidence is
  rejected; Kubernetes kubelet truncation is treated as malformed, never
  accepted.
- Evidence bound to a different candidate, digest, suite, policy, image,
  evaluation UID/generation or execution attempt is rejected.
- Missing worker evidence, worker crash, disappearance of a previously recorded
  Running/Verifying Job and execution/lifecycle deadlines produce `Inconclusive`,
  not `Accepted`.
- A critical forbidden-tool violation always rejects the candidate; setting
  `rejectCriticalViolations: false` is a validation error rather than an
  override.
- Controller cleanup trusts only Jobs/Pods with matching controller owner UID;
  foreign resources with copied labels are ignored.
- Retry accounting persists the incremented attempt before deleting the failed
  Job, and a disappearing recorded Job is never silently re-executed at the same
  execution identity.
- Terminal phases are frozen in the controller. A forged status update to an
  otherwise controller-produced object without matching evidence digest or
  identity fails `evalgate-gate verify`; whole-file fabrication is governed by
  the export trust boundary above.
- Changed candidate, suite or policy inputs cannot reuse previously accepted
  evidence; the gate re-derives candidate/suite/policy digests.
- Cleanup failures and reconcile errors are counted in metrics; owned Jobs have
  deterministic names and owner references.

## Network and cluster caveats

The Helm chart renders a deny-all ingress/egress `NetworkPolicy` selecting
`evalgate.northlift.dev/component=execution` (enabled by default). The chart is
tested on default Kind, whose default CNI does not enforce NetworkPolicy; the
acceptance suite verifies the policy object exists and is correct, not that
packets are dropped on that CNI. Clusters whose CNI enforces NetworkPolicy will
apply it. Do not claim network enforcement on a CNI that ignores it.

The controller manager image runs from `scratch` as 65532 and exposes metrics
on `:8080` and health probes on `:8081`; metrics are namespaced via the chart's
ClusterIP Service `evalgate-metrics` (or a ServiceMonitor when enabled). Use
`kubectl port-forward`/`kubectl get --raw` on a test cluster; do not expose
metrics publicly without an authenticated proxy.

## Out of scope and known limitations

- No admission webhook, multi-tenancy, user authentication, audit log shipping,
  policy engine integration, arbitrary container sandbox, GPU scheduling, paid
  inference, external secrets or production HA controller.
- The default demonstration uses fixed synthetic fixtures; the verifier proves
  deterministic fixture behavior, not general agent safety.
- The controller manager maintains process-local Prometheus counters that reset
  when it restarts; dashboards cannot assume monotonic counters across restarts.
- `scripts/lib.sh` requires an explicit project rootless Docker endpoint, a
  dedicated project kubeconfig path and an ownership marker for cluster cleanup.
  Hosted CI explicitly opts into its ephemeral runner Docker daemon and never
  uses ambient kubeconfig state. These safeguards apply to repository scripts,
  not arbitrary third-party tools.
- The cluster-scoped `AgentEvaluation` CRD outlives a Helm uninstall by
  design. Back up exported evidence before deleting the cluster or CRD.
- CI uses hosted GitHub Actions and a disposable Kind cluster; no permanent
  homelab or cloud infrastructure is provisioned by this repository. The
  hardened scripts intentionally support bare-metal/VM Docker hosts with
  user-subuid mappings rather than requiring sudo.

## Reporting a vulnerability

Please use GitHub's private vulnerability reporting for
[`northlift/evalgate`](https://github.com/northlift/evalgate/security/advisories/new).
Do not open a public issue containing secrets, credentials or an unpatched
exploit. Include the affected version, reproduction steps and impact; maintainers
will acknowledge and coordinate a fix on a best-effort basis. Never include
real cluster credentials, tokens, private hostnames or production data in
issues, evidence or logs.
