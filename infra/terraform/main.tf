# This reference manages only namespace-level isolation resources. The EvalGate
# Helm release owns the controller, RBAC, Service, NetworkPolicy, worker
# ServiceAccount and CRD; it is installed separately into this namespace so
# Terraform and Helm never compete over the same objects.

resource "kubernetes_namespace_v1" "evalgate" {
  metadata {
    name = var.namespace

    labels = {
      "app.kubernetes.io/part-of"                  = "evalgate"
      "pod-security.kubernetes.io/enforce"         = "restricted"
      "pod-security.kubernetes.io/enforce-version" = "latest"
      "pod-security.kubernetes.io/audit"           = "restricted"
      "pod-security.kubernetes.io/warn"            = "restricted"
    }
  }
}

resource "kubernetes_resource_quota_v1" "evalgate" {
  metadata {
    name      = "evalgate-quota"
    namespace = kubernetes_namespace_v1.evalgate.metadata[0].name

    labels = {
      "app.kubernetes.io/part-of" = "evalgate"
    }
  }

  spec {
    hard = {
      "count/jobs.batch" = tostring(var.quota_max_jobs)
      "pods"             = tostring(var.quota_max_pods)
      "requests.cpu"     = var.quota_requests_cpu
      "requests.memory"  = var.quota_requests_memory
      "limits.cpu"       = var.quota_limits_cpu
      "limits.memory"    = var.quota_limits_memory
    }
  }
}

resource "kubernetes_limit_range_v1" "evalgate" {
  metadata {
    name      = "evalgate-limits"
    namespace = kubernetes_namespace_v1.evalgate.metadata[0].name

    labels = {
      "app.kubernetes.io/part-of" = "evalgate"
    }
  }

  spec {
    limit {
      type = "Container"

      default = {
        cpu    = var.container_default_cpu_limit
        memory = var.container_default_memory_limit
      }

      default_request = {
        cpu    = var.container_default_cpu_request
        memory = var.container_default_memory_request
      }

      max = {
        cpu    = var.quota_limits_cpu
        memory = var.quota_limits_memory
      }
    }
  }
}
