# One bide-aws environment: the table, three functions, their schedules, the
# public read API, and (where enabled) alarms and a dashboard. Staging and
# prod are two instances of this module with different settings.

terraform {
  required_version = ">= 1.10"
  required_providers {
    aws     = { source = "hashicorp/aws", version = "~> 6.0" }
    archive = { source = "hashicorp/archive", version = "~> 2.4" }
  }
}

data "aws_region" "this" {}

locals {
  name = "bide-${var.env}"
  functions = {
    ingest = { memory = 128, timeout = 60, description = "Records BC Transit's feeds: six vehicle polls and one trip poll a minute" }
    score  = { memory = 2048, timeout = 900, description = "Scores yesterday's predictions against observed arrivals" }
    api    = { memory = 256, timeout = 10, description = "Read API: scores, live vehicles, health" }
  }
}
