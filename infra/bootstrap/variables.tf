variable "region" {
  description = "Region for everything bide-aws runs in."
  type        = string
  default     = "us-east-2"
}

variable "github_sub_prefix" {
  description = <<-EOT
    Start of the subject claim in the repository's GitHub OIDC tokens. The
    repository uses GitHub's immutable subject format, owner@owner-id/name@repo-id,
    so a renamed or recreated repository with the same name cannot deploy.
    Read it with: gh api repos/OWNER/NAME/actions/oidc/customization/sub
  EOT
  type        = string
  default     = "repo:tejalgoyal2@132282123/bide-aws@1500339394"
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
