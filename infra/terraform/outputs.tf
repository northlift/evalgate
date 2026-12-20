output "namespace" {
  description = "Namespace prepared for the EvalGate Helm release."
  value       = kubernetes_namespace_v1.evalgate.metadata[0].name
}

output "resource_quota_name" {
  description = "Namespace ResourceQuota created by this reference."
  value       = kubernetes_resource_quota_v1.evalgate.metadata[0].name
}

output "limit_range_name" {
  description = "Namespace LimitRange created by this reference."
  value       = kubernetes_limit_range_v1.evalgate.metadata[0].name
}

output "helm_install_command" {
  description = "Example command to install the EvalGate chart into the prepared namespace."
  value       = "helm install evalgate ./evalgate-0.1.5.tgz --namespace ${kubernetes_namespace_v1.evalgate.metadata[0].name} --wait"
}
