# Operations, diagnostics and recovery

## Prerequisites and compatibility

Tested baseline (2026-12-19): Linux x86_64, Go 1.27.5, Python 3.12.12 (worker image; hosted CI unit tests use 3.12.16),
Kubernetes v1.37.0 via Kind v0.33.0, kubectl v1.37.4, Helm v4.3.0, OpenTofu
v1.13.11 (`hashicorp/kubernetes` provider 3.6.0). The chart advertises
`kubeVersion: >=1.30.0-0` and is Helm v3-compatible; use a disposable or test
cluster and an explicit kubeconfig. Do not point test commands at an ambient
production context. Repository scripts enforce these boundaries (see
[Disposable-environment safeguards](#disposable-environment-safeguards)).

## Installation

### From a public release

See [README Quick start](../README.md#quick-start-from-the-public-release).
Summary:

```sh
sha256sum -c SHA256SUMS
export KUBECONFIG="$PWD/evalgate-demo.kubeconfig"
kind load image-archive evalgate-manager-0.1.8.tar --name evalgate-demo
kind load image-archive evalgate-worker-0.1.8.tar --name evalgate-demo
kubectl --kubeconfig "$KUBECONFIG" create namespace evalgate-system
kubectl --kubeconfig "$KUBECONFIG" label namespace evalgate-system pod-security.kubernetes.io/enforce=restricted --overwrite
helm --kubeconfig "$KUBECONFIG" install evalgate evalgate-0.1.8.tgz --namespace evalgate-system --wait
```

On a non-Kind cluster, publish the two images to a registry and override
`manager.image.repository/tag`, `manager.image.pullPolicy` and
`worker.image.repository/tag/pullPolicy`. `release-manifest.json` records each
image's `imageId` reported by Docker, optional `configDigest`,
`manifestDigest`, `indexDigest`, optional `ociIndexDigests`, archive filename and `archiveSha256`; the guard compares the running pod's normalized CRI digest
against those archive-derived immutable identities. Import release archives
directly with `kind load image-archive` as shown above so containerd retains
the archive manifest/index identity recorded in `release-manifest.json`; do
not re-save them through `docker save` + `kind load docker-image`, which can
create a daemon-specific wrapper index digest. Defaults are `evalgate-manager` and
`evalgate-worker` with tag equal to `.Chart.AppVersion` (`0.1.8`). The controller
receives `worker.image.pullPolicy` through `--worker-image-pull-policy` and
applies it to every execution Job; valid values are `Always`, `IfNotPresent`
(default) and `Never`.

### Chart values of interest

| Value | Default | Meaning |
|---|---|---|
| `manager.replicas` | `1` | Controller replicas; the chart uses `Recreate`. Keep 1 with leader election disabled |
| `manager.maxConcurrentEvaluations` | `1` | Maximum active execution Jobs in the namespace |
| `manager.jobRetentionSeconds` | `300` | Job `ttlSecondsAfterFinished`; set lower for demos (`15` in E2E) |
| `manager.evaluatorVersion` | `0.1.8` | Recorded in evidence |
| `worker.image.pullPolicy` | `IfNotPresent` | Pull policy applied to execution Job worker containers |
| `worker.networkPolicy.enabled` | `true` | Render deny-all NetworkPolicy for execution pods |
| `serviceMonitor.enabled` | `false` | Optional Prometheus Operator ServiceMonitor |
| `rbac.create` | `true` | Namespaced controller Role/RoleBinding |

The chart does **not** create the namespace; label it restricted and create it
before install. The optional Terraform reference
[`infra/terraform`](../infra/terraform/README.md) manages namespace, quota and
limits only; never let it and Helm own the same object.

## Running the demo

```sh
export KUBECONFIG="$PWD/evalgate-demo.kubeconfig"
kubectl --kubeconfig "$KUBECONFIG" -n evalgate-system apply -f examples/accepted/known-good.yaml
kubectl --kubeconfig "$KUBECONFIG" -n evalgate-system get agentevaluation demo-known-good -o yaml
kubectl --kubeconfig "$KUBECONFIG" -n evalgate-system get jobs,pods -l evalgate.northlift.dev/component=execution
```

The example manifests intentionally omit `metadata.namespace`. Useful status
fields:

```sh
kubectl --kubeconfig "$KUBECONFIG" -n evalgate-system get agentevaluation demo-known-good \
  -o jsonpath='{.status.phase} {.status.reasonCode} {.status.attempt} {.status.jobName}{"\n"}'
kubectl --kubeconfig "$KUBECONFIG" -n evalgate-system get agentevaluation demo-known-good \
  -o jsonpath='{.status.evidence.digest}{"\n"}'
```

Export an evaluation and run the independent release gate:

```sh
kubectl --kubeconfig "$KUBECONFIG" -n evalgate-system get agentevaluation demo-known-good -o json > accepted.json
./evalgate-gate-linux-amd64 verify \
  --evaluation accepted.json \
  --candidate known-good \
  --policy-file examples/policies/default-policy.json \
  --release-manifest release-manifest.json
```

The gate exits 0 only for a fully accepted, digest-valid, re-verified object
whose request, status, evidence, result summary and observed worker image/image
ID match the release manifest target, and
prints `PROMOTE candidate=... candidateDigest=... suiteDigest=... policyDigest=...
evidenceDigest=...`. Any detectable tampering that leaves evidence or
identity bindings invalid, wrong policy/suite/candidate, non-Accepted phase or
missing/invalid evidence exits 1 with `DENY: ...`. Export JSON must come from the authenticated Kubernetes API or
an equivalent trusted channel: the digest checks integrity, not file authorship
(see [Security](security.md#evidence-authenticity-vs-integrity)).

## Diagnostics

- **Controller logs:** `kubectl -n evalgate-system logs deploy -l
  app.kubernetes.io/instance=evalgate`. The controller is a single binary from
  `scratch`; use the Kubernetes log stream.
- **Job/Pod state:** inspect the deterministic Job name recorded in
  `status.jobName` and labels `evalgate.northlift.dev/evaluation-uid`,
  `generation`, `attempt`, `component=execution`. Controller ownership filters
  require a matching controller owner-reference UID, so foreign resources that
  only copy labels are not trusted or cleaned up.
- **Evidence:** `kubectl -n evalgate-system get agentevaluation NAME -o
  jsonpath='{.status.evidence}'`. Container termination messages are limited to
  4096 bytes by kubelet; larger worker output is truncated and rejected as
  malformed.
- **Metrics:** `kubectl -n evalgate-system get --raw
  /api/v1/namespaces/evalgate-system/services/evalgate-metrics:8080/proxy/metrics`
  (replace release name if not `evalgate`). Exported metrics:
  `evalgate_evaluations_total{outcome=...}` (lowercased labels accepted,
  rejected, inconclusive, cancelled), `evalgate_evaluation_duration_seconds`,
  `evalgate_active_evaluations`, `evalgate_queue_depth`,
  `evalgate_reconcile_errors_total`, `evalgate_evaluation_timeouts_total`,
  `evalgate_execution_retries_total`, `evalgate_cleanup_failures_total`, plus
  standard controller-runtime/Go metrics. Counters are process-local and reset
  on controller restart.
- **Prometheus Operator:** enable `serviceMonitor.enabled=true` and set labels
  expected by your Prometheus selector; no CRD is installed by this chart.

## Failure handling and cleanup

| Symptom | Expected behavior | Operator action |
|---|---|---|
| Worker crashes | Failed Job; retry up to `maxRetries`, then `Inconclusive`/`WorkerFailed` | Inspect Job Pod termination; fix worker image or raise bounded retries |
| No evidence written | `Inconclusive`/`MissingEvidence` | Inspect worker env/logs; do not hand-edit status |
| Malformed or >4096-byte evidence | `Inconclusive`/`MalformedEvidence` (or `EvidenceTooLarge` when applicable) | Fix worker output; evidence is not stored |
| Execution deadline exceeded | Job terminated; `Inconclusive`/`ExecutionTimeout` | Raise policy `maximumDurationSeconds` within 1..3600 only for the request, or inspect slow scenario |
| Whole-lifecycle deadline exceeded | Owned Jobs deleted; `Inconclusive`/`EvaluationDeadlineExceeded` and no stored evidence | Raise `spec.execution.deadlineSeconds` within 1..3600 for a new request; investigate queueing/retries |
| Recorded Running/Verifying Job disappears | Fail closed to `Inconclusive`/`MissingEvidence`; never recreated at same attempt | Recreate a fresh evaluation request; investigate TTL/manual deletion |
| Retry fails while controller updates status | Incremented attempt is persisted before failed Job deletion; limits re-execution of an ambiguous attempt | Inspect events/logs; do not reuse terminal records |
| Capacity saturated | New request stays `Queued`/`CapacityReached` and requeues | Wait; raise `manager.maxConcurrentEvaluations` only within node capacity |
| Cancellation | `spec.cancel: true` deletes owned Jobs and finalizes `Cancelled`/`RequestCancelled` | Remove object or resubmit new evaluation |
| Controller restart | Deleted/restarted manager reconciles existing Jobs and terminal statuses without duplicating Jobs | Check readiness on `:8081/healthz` and `:8081/readyz` |
| Version/generation change | Owned Jobs deleted; status reset to `Pending` and new attempt | Re-submit or update spec deliberately |

## Upgrade, uninstall, backup and recovery

1. **Upgrade:** install the next chart version in the same namespace; Helm
   applies CRD updates only on install (`helm upgrade` does not upgrade CRDs).
   For CRD schema changes, back up exported evaluations, apply the new CRD from
   the release bundle explicitly with review, then upgrade the chart.
2. **Backup evidence:** before uninstall or cluster deletion, export all
   `AgentEvaluation` JSON objects (`kubectl get agentevaluations -o json`) and
   retain the release verification and E2E summaries. Do not include cluster
   credentials or unrelated secrets in backups.
3. **Uninstall:** `helm uninstall evalgate --namespace evalgate-system` removes
   controller Deployment, Service, ServiceAccount, RBAC and NetworkPolicy. The
   cluster-scoped `AgentEvaluation` CRD and existing evaluation records remain
   by design, so a fresh `helm install` can reconcile them.
4. **Recovery from incomplete data:** disappearance of a recorded `Running` or
   `Verifying` Job ends `Inconclusive`/`MissingEvidence`. Recreate the request under a new name;
   never mutate a terminal object's status or evidence by hand. If the
   controller pod is gone, reinstall the chart and verify readiness before
   resubmitting.
5. **Full cleanup:** delete the namespace to remove evaluation records, then
   delete `crd/agentevaluations.evalgate.northlift.dev` only when no
   installation needs it. Remove the disposable Kind cluster with
   `kind delete cluster --name evalgate-demo`.

Release verification on a clean cluster, including uninstall/CRD retention and
reinstall, is recorded in the `release-verification.json` release asset and in
[docs/verification.md](verification.md).


### Restoration between controlled development revisions

For v0.1.8 there is no previously published production version to be
compatible with. Earlier v0.1.0–v0.1.7 releases were withdrawn or superseded
after conformance audits returned PARTIAL findings; v0.1.8 closes those
findings. An internal read-only conformance check of immutable v0.1.8 found no
remaining release-blocking defects. Publicly verifiable evidence is hosted tag
CI run [50622156309](https://github.com/northlift/evalgate/actions/runs/50622156309)
and the published `release-verification.json` and
`post-publication-verification.json` release assets; this is not a third-party
security certification. The supported first-release restoration procedure is:

1. Complete or cancel active evaluations and export any retained decision you
   need to keep.
2. `helm --kubeconfig "$KUBECONFIG" uninstall evalgate -n evalgate-system --wait`.
   This removes the controller, services, RBAC and NetworkPolicy; the
   cluster-scoped CRD and `AgentEvaluation` records remain.
3. Install the replacement controlled chart revision with
   `helm --kubeconfig "$KUBECONFIG" install evalgate <replacement-chart>.tgz -n evalgate-system --wait`.
   Do not delete the CRD as a shortcut.
4. Confirm retained `Accepted` records and their gate-verifiable exports are
   unchanged, then run a fresh known-good evaluation to confirm the restored
   controller and worker path.

The E2E suite executes this between controlled development chart revisions
`0.1.8-dev.1`, defective `0.1.8-dev.2` (controller disabled), and restored `0.1.8-dev.3`, including fresh post-restoration re-exports of retained evidence and a recovered pending evaluation
acceptance. It does not claim rollback compatibility with a previously
published production release or automatic CRD schema rollback.

## Disposable-environment safeguards

Repository scripts fail closed unless the execution environment is explicit:

- `DOCKER_HOST` must name the project's dedicated rootless Docker socket
  (unix://$ROOT/.local/docker/docker.sock). A missing value, ambient daemon or different endpoint
  is rejected. Hosted CI may set `EVALGATE_ALLOW_EXTERNAL_DOCKER=1` only for its
  ephemeral GitHub-hosted runner daemon.
- `KUBECONFIG` must resolve to the project kubeconfig
  (`$ROOT/.local/kubeconfig-evalgate`) or a file directly under
  `$ROOT/.local/kind-kubeconfigs/`. The selected context must be
  `kind-<cluster>`, the selected cluster's `kube-system` namespace UID and
  `<cluster>-control-plane` node must match the project ownership marker, and
  `scripts/kind-down.sh` refuses deletion without that proof.
- `scripts/env-exec.sh` builds this sanitized environment for direct tool
  invocations; `scripts/kind-up.sh`, `scripts/e2e.sh`, release verification and
  Make image/e2e targets use the same checks. The guard clears ambient
  `DOCKER_CONTEXT` and Helm API/credential/kubeconfig selectors so they cannot
  redirect a validated invocation. Hosted CI opt-in requires a GitHub Actions
  context and the exact hosted socket `unix:///var/run/docker.sock`.
- The public README quick start is for an external operator's fresh disposable
  cluster and uses an explicit new kubeconfig path; it is separate from the
  repository's host safety wrapper.
