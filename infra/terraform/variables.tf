variable "kubeconfig_path" {
  description = "Optional path to a project-specific kubeconfig. Null uses the standard KUBECONFIG chain. Never commit this file."
  type        = string
  default     = null
  nullable    = true
}

variable "kubeconfig_context" {
  description = "Optional explicit kubeconfig context. Set this to avoid targeting an ambient context."
  type        = string
  default     = null
  nullable    = true
}

variable "namespace" {
  description = "Dedicated namespace for one EvalGate installation."
  type        = string
  default     = "evalgate-system"

  validation {
    condition     = can(regex("^[a-z0-9]([-a-z0-9]*[a-z0-9])?$", var.namespace)) && length(var.namespace) <= 63
    error_message = "namespace must be a valid DNS-1123 label of at most 63 characters."
  }
}

variable "quota_max_jobs" {
  description = "Maximum number of batch Jobs (controller execution Jobs and any operator Jobs) in the namespace."
  type        = number
  default     = 8

  validation {
    condition     = var.quota_max_jobs >= 2 && var.quota_max_jobs <= 100 && floor(var.quota_max_jobs) == var.quota_max_jobs
    error_message = "quota_max_jobs must be an integer from 2 to 100."
  }
}

variable "quota_max_pods" {
  description = "Maximum number of Pods in the namespace."
  type        = number
  default     = 10

  validation {
    condition     = var.quota_max_pods >= 2 && var.quota_max_pods <= 100 && floor(var.quota_max_pods) == var.quota_max_pods
    error_message = "quota_max_pods must be an integer from 2 to 100."
  }
}

variable "quota_requests_cpu" {
  description = "Aggregate CPU request quota for the namespace."
  type        = string
  default     = "2"

  validation {
    condition     = can(regex("^[0-9]+m?$", var.quota_requests_cpu))
    error_message = "quota_requests_cpu must be a positive integer number of CPUs or millicores, such as \"2\" or \"500m\"."
  }
}

variable "quota_requests_memory" {
  description = "Aggregate memory request quota for the namespace."
  type        = string
  default     = "1Gi"

  validation {
    condition     = can(regex("^[0-9]+(Mi|Gi)$", var.quota_requests_memory))
    error_message = "quota_requests_memory must use Mi or Gi units, such as \"1Gi\"."
  }
}

variable "quota_limits_cpu" {
  description = "Aggregate CPU limit quota for the namespace."
  type        = string
  default     = "4"
}

variable "quota_limits_memory" {
  description = "Aggregate memory limit quota for the namespace."
  type        = string
  default     = "2Gi"
}

variable "container_default_cpu_limit" {
  description = "Default CPU limit applied to containers without an explicit limit."
  type        = string
  default     = "250m"
}

variable "container_default_memory_limit" {
  description = "Default memory limit applied to containers without an explicit limit."
  type        = string
  default     = "256Mi"
}

variable "container_default_cpu_request" {
  description = "Default CPU request applied to containers without an explicit request."
  type        = string
  default     = "20m"
}

variable "container_default_memory_request" {
  description = "Default memory request applied to containers without an explicit request."
  type        = string
  default     = "64Mi"
}
