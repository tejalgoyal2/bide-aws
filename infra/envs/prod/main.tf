# The prod environment. The state bucket is passed at init time
# (-backend-config=bucket=...) so its name stays out of the repository.
terraform {
  required_version = ">= 1.10"
  required_providers {
    aws     = { source = "hashicorp/aws", version = "~> 6.0" }
    archive = { source = "hashicorp/archive", version = "~> 2.4" }
  }
  backend "s3" {
    key          = "prod/terraform.tfstate"
    region       = "ca-central-1"
    encrypt      = true
    use_lockfile = true
  }
}

provider "aws" {
  region = "ca-central-1"
  default_tags {
    tags = { project = "bide-aws", managed_by = "terraform", env = "prod" }
  }
}

variable "dist_dir" {
  type    = string
  default = "../../../dist"
}

variable "alert_email" {
  type      = string
  default   = ""
  sensitive = true
}

module "stack" {
  source   = "../../stack"
  env      = "prod"
  dist_dir = var.dist_dir

  # 20 of the free tier's 25 read and write units; staging has the rest.
  read_capacity     = 20
  write_capacity    = 20
  recording         = true
  metrics_namespace = "bide"
  alarms            = true
  alert_email       = var.alert_email
}

output "api_url" {
  value = module.stack.api_url
}

output "functions" {
  value = module.stack.functions
}
