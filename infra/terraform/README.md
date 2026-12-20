# Terraform / OpenTofu reference

This directory is a small, optional reference for preparing namespace-level
isolation before installing the EvalGate Helm chart. It is intentionally not a
provider for a cloud cluster: it creates only a namespace, a `ResourceQuota`
and a `LimitRange` on an existing disposable or test cluster.

## Ownership boundary

| Owner | Resources |
|---|---|
| Terraform/OpenTofu reference | Namespace `evalgate-system`, `evalgate-quota`, `evalgate-limits` |
| Helm chart `charts/evalgate` in `evalgate-0.1.3.tgz` | CRD, controller Deployment/RBAC/Service, worker ServiceAccount, NetworkPolicy |

The two layers never manage the same object. The chart does not create the
namespace, so install the chart with the existing namespace name (do not pass
`--create-namespace`). Use a dedicated namespace per installation.

## Requirements

- OpenTofu 1.13.11 was used to validate this configuration (`tofu init
  -backend=false && tofu validate`); Terraform 1.8+ compatible syntax is used.
- Provider `hashicorp/kubernetes` is pinned to `3.6.0` in `versions.tf` and
  `.terraform.lock.hcl`.
- Access to a disposable or test Kubernetes cluster. Do not point it at an
  ambient production context; set `kubeconfig_path` and `kubeconfig_context`
  explicitly.

## Usage

```sh
cd infra/terraform
cp terraform.tfvars.example terraform.tfvars
# edit terraform.tfvars with your disposable cluster's kubeconfig/context
tofu init
tofu plan
tofu apply
```

Then install the chart from a verified release bundle:

```sh
helm package ../../charts/evalgate
helm install evalgate ./evalgate-0.1.3.tgz \
  --namespace evalgate-system --wait
```

The output `helm_install_command` prints this example. Do not run Terraform
against a real production cluster; state and plan files can contain cluster
details and must stay untracked (`.gitignore` excludes `*.tfstate*`,
`terraform.tfvars` remains an operator-local file).

## Validation and cleanup

```sh
tofu fmt -recursive
tofu init -backend=false
tofu validate
tofu fmt -check -recursive
```

To remove only this layer after removing the Helm release:

```sh
tofu destroy
```

The chart's cluster-scoped `AgentEvaluation` CRD survives Helm uninstall; see
[docs/operations.md](../../docs/operations.md) for the retention and recovery
procedure.
