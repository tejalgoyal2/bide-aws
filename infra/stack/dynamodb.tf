# One table, keyed for the reads bide makes (see internal/store):
#   pk "vp#<service day>" / "tu#<service day>", sk feed timestamp: snapshots
#   pk "day", sk YYYYMMDD: scored days
# Provisioned capacity, because the always-free tier covers provisioned units
# and not on-demand requests. Writes average under 2 units a second; the
# nightly read of a day is throttled to the provisioned rate on purpose and
# retried by the scorer.
resource "aws_dynamodb_table" "this" {
  name           = local.name
  billing_mode   = "PROVISIONED"
  read_capacity  = var.read_capacity
  write_capacity = var.write_capacity
  hash_key       = "pk"
  range_key      = "sk"

  attribute {
    name = "pk"
    type = "S"
  }
  attribute {
    name = "sk"
    type = "N"
  }

  # Snapshots expire 30 days after they were recorded; deletes by TTL are free.
  ttl {
    attribute_name = "ttl"
    enabled        = true
  }

  deletion_protection_enabled = var.env == "prod"
}
