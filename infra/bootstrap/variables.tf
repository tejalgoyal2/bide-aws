variable "region" {
  description = "Region for everything bide-aws runs in."
  type        = string
  default     = "us-east-2"
}

variable "github_repo" {
  description = "owner/name of the repository allowed to deploy."
  type        = string
  default     = "tejalgoyal2/bide-aws"
}

variable "alert_email" {
  description = "Where budget alerts go. Set in terraform.tfvars, which is gitignored."
  type        = string
  sensitive   = true
}

variable "credit_watch_usd" {
  description = "Monthly gross spend (before credits) that should never be reached."
  type        = number
  default     = 2
}
