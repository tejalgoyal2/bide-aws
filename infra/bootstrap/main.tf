# One-time setup, applied by hand from a laptop with an admin session
# (`aws login`). Everything after this deploys from GitHub Actions.
#
# Apply the budgets before anything else exists:
#   terraform init
#   terraform apply -target=aws_budgets_budget.zero_spend -target=aws_budgets_budget.credits
#   terraform apply
#
# State stays local (it is gitignored): it holds the account ID and ARNs.

terraform {
  required_version = ">= 1.10"
  required_providers {
    aws    = { source = "hashicorp/aws", version = "~> 6.0" }
    random = { source = "hashicorp/random", version = "~> 3.6" }
  }
}

provider "aws" {
  region = var.region
  default_tags {
    tags = { project = "bide-aws", managed_by = "terraform", stack = "bootstrap" }
  }
}

data "aws_caller_identity" "me" {}
data "aws_partition" "this" {}

locals {
  account = data.aws_caller_identity.me.account_id
  arn     = data.aws_partition.this.partition
}
