variable "env" {
  type        = string
  description = "The environment to deploy to"
}

variable "tags" {
  type        = map(string)
  description = "The tags to apply to the resources"
  default = {
    "Service"   = "AwsStepFuncs"
    "ManagedBy" = "Terraform"
  }
}

variable "git_sha" {
  type        = string
  description = "the git sha that triggered the deployment"
  default     = "change-me"
}

variable "deployed_by" {
  type        = string
  description = "Who initiated the deployment?"
  default     = "luke-h1"
}

variable "project_name" {
  type        = string
  description = "name of the project"
  default     = "aws-step-funcs"
}

variable "api_key" {
  type        = string
  description = "Value the API compares against the x-api-key header"
  sensitive   = true
}

variable "max_order_total_minor" {
  type        = number
  description = "Largest order total, in minor units, that validation accepts"
  default     = 1000000
}

variable "approval_threshold_minor" {
  type        = number
  description = "Orders above this total, in minor units, wait for a human approval. Rendered into the order-validate ASL as a literal."
  default     = 50000
}

variable "fraud_reject_score" {
  type        = number
  description = "Fraud score at or above which validation rejects the order"
  default     = 80
}

variable "approval_timeout_seconds" {
  type        = number
  description = "How long the saga waits on a task token before States.Timeout. Also the TTL of the stored token."
  default     = 86400

  validation {
    condition     = var.approval_timeout_seconds >= 60 && var.approval_timeout_seconds < var.claim_check_retention_days * 86400
    error_message = "approval_timeout_seconds must be at least 60 and shorter than the claim-check retention, or an execution can outlive its order payload."
  }
}

variable "claim_check_retention_days" {
  type        = number
  description = "Days before S3 deletes claim-check order payloads. Must be longer than the longest saga."
  default     = 30
}

variable "import_batch_size" {
  type        = number
  description = "CSV rows per Distributed Map child execution"
  default     = 50
}

variable "import_max_concurrency" {
  type        = number
  description = "Concurrent Distributed Map child executions. This does not limit the sagas that those children start."
  default     = 10
}

variable "import_tolerated_failure_percentage" {
  type        = number
  description = "Percentage of failed batches before the Map Run fails"
  default     = 5
}

variable "reconcile_max_iterations" {
  type        = number
  description = "Pages a reconcile execution settles before it continues as a new execution. Keeps each execution far below the 25,000 history event limit (about 11 events per page)."
  default     = 1000

  validation {
    condition     = var.reconcile_max_iterations * 11 < 25000
    error_message = "reconcile_max_iterations * 11 history events must stay below 25,000."
  }
}

variable "reconcile_schedule" {
  type        = string
  description = "EventBridge Scheduler expression for the reconcile workflow"
  default     = "rate(1 day)"
}

variable "alarm_email" {
  type        = string
  description = "Email address subscribed to the alarm topic. Empty means no subscription."
  default     = ""
}
