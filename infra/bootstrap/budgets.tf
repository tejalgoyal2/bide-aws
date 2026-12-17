# Two budgets, both free (AWS's first two budgets cost nothing).
#
# zero_spend guards the wallet: cost after credits, alert on the first cent.
# credits guards the free-tier design: gross cost before credits. bide-aws is
# built to run inside the always-free tier, so any gross spend means something
# fell out of it (a public URL being hammered, a forgotten resource) and
# should be looked at long before credits run out.

resource "aws_budgets_budget" "zero_spend" {
  name         = "bide-zero-spend"
  budget_type  = "COST"
  limit_amount = "0.01"
  limit_unit   = "USD"
  time_unit    = "MONTHLY"

  notification {
    comparison_operator        = "GREATER_THAN"
    threshold                  = 100
    threshold_type             = "PERCENTAGE"
    notification_type          = "ACTUAL"
    subscriber_email_addresses = [var.alert_email]
  }
}

resource "aws_budgets_budget" "credits" {
  name         = "bide-gross-spend"
  budget_type  = "COST"
  limit_amount = tostring(var.credit_watch_usd)
  limit_unit   = "USD"
  time_unit    = "MONTHLY"

  cost_types {
    include_credit = false
    include_refund = false
  }

  notification {
    comparison_operator        = "GREATER_THAN"
    threshold                  = 10
    threshold_type             = "PERCENTAGE"
    notification_type          = "ACTUAL"
    subscriber_email_addresses = [var.alert_email]
  }

  notification {
    comparison_operator        = "GREATER_THAN"
    threshold                  = 100
    threshold_type             = "PERCENTAGE"
    notification_type          = "FORECASTED"
    subscriber_email_addresses = [var.alert_email]
  }
}
