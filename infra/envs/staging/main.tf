# The staging environment. The state bucket is passed at init time
# (-backend-config=bucket=...) so its name stays out of the repository.
terraform {
  required_version = ">= 1.10"
  required_providers {
    aws     = { source = "hashicorp/aws", version = "~> 6.0" }
    archive = { source = "hashicorp/archive", version = "~> 2.4" }
  }
  backend "s3" {
    key          = "staging/terraform.tfstate"
    region       = "ca-central-1"
    encrypt      = true
    use_lockfile = true
  }
}

provider "aws" {
  region = "ca-central-1"
  default_tags {
    tags = { project = "bide-aws", managed_by = "terraform", env = "staging" }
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
  env      = "staging"
  dist_dir = var.dist_dir

  # A full copy of prod with its schedules off: the pipeline's smoke test
  # invokes each function directly. Capacity is the free tier's leftover.
  read_capacity  = 2
  write_capacity = 2
  recording      = false
}

output "api_url" {
  value = module.stack.api_url
}

output "functions" {
  value = module.stack.functions
}
