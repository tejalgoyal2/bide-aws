variable "env" {
  description = "staging or prod. Names every resource bide-<env>-*."
  type        = string
  validation {
    condition     = contains(["staging", "prod"], var.env)
    error_message = "env must be staging or prod."
  }
}

variable "dist_dir" {
  description = "Directory holding <function>/bootstrap, built by `make build`."
  type        = string
}

variable "read_capacity" {
  description = "Provisioned read units. The always-free tier covers 25 across the account."
  type        = number
}

variable "write_capacity" {
  description = "Provisioned write units. The always-free tier covers 25 across the account."
  type        = number
}

variable "recording" {
  description = "Whether the ingest and nightly scoring schedules run."
  type        = bool
}

variable "metrics_namespace" {
  description = "CloudWatch namespace for custom metrics; empty logs them without creating metrics."
  type        = string
  default     = ""
}

variable "alarms" {
  description = "Whether to create alarms and the dashboard (they need the custom metrics)."
  type        = bool
  default     = false
}

variable "alert_email" {
  description = "Email subscribed to this environment's alerts; empty for none."
  type        = string
  default     = ""
  sensitive   = true
}

variable "log_retention_days" {
  type    = number
  default = 14
}
