# Alerts go to one SNS topic per environment, by email. The always-free tier
# covers 10 alarms and 10 custom metrics; prod uses 8 and 9.

resource "aws_sns_topic" "alerts" {
  name = "${local.name}-alerts"
}

resource "aws_sns_topic_subscription" "email" {
  count     = var.alert_email == "" ? 0 : 1
  topic_arn = aws_sns_topic.alerts.arn
  protocol  = "email"
  endpoint  = var.alert_email
}

locals {
  ns = var.metrics_namespace
  alarms = var.alarms ? {
    # The recorder stopped, or BC Transit's feed did: either way bide is blind.
    # No data counts as breaching, because a dead recorder sends none.
    feed-stale = {
      description = "Newest vehicle snapshot is over 5 minutes old"
      namespace   = local.ns, metric = "FeedAgeSeconds", stat = "Maximum", dims = {}
      period      = 300, periods = 2, threshold = 300, op = "GreaterThanThreshold", missing = "breaching"
    }
    # The feed answers, fresh and valid, with no buses in it: from the evening
    # of 2026-12-31 it did that for over a day and nothing else here noticed.
    # Overnight is normally empty for up to 3 clock hours in a row.
    no-buses = {
      description = "BC Transit's vehicle feed has had no buses in it for 5 hours"
      namespace   = local.ns, metric = "Vehicles", stat = "Maximum", dims = {}
      period      = 3600, periods = 5, threshold = 1, op = "LessThanThreshold", missing = "notBreaching"
    }
    poll-errors = {
      description = "Feed polls failing (bad responses or write errors)"
      namespace   = local.ns, metric = "PollErrors", stat = "Sum", dims = {}
      period      = 900, periods = 1, threshold = 20, op = "GreaterThanOrEqualToThreshold", missing = "notBreaching"
    }
    ingest-errors = {
      description = "Recorder invocations failing outright"
      namespace   = "AWS/Lambda", metric = "Errors", stat = "Sum", dims = { FunctionName = "${local.name}-ingest" }
      period      = 300, periods = 2, threshold = 3, op = "GreaterThanOrEqualToThreshold", missing = "notBreaching"
    }
    score-errors = {
      description = "Nightly scoring failed"
      namespace   = "AWS/Lambda", metric = "Errors", stat = "Sum", dims = { FunctionName = "${local.name}-score" }
      period      = 3600, periods = 1, threshold = 1, op = "GreaterThanOrEqualToThreshold", missing = "notBreaching"
    }
    # No scored day in 24 hours: the schedule, the function or the data failed.
    score-missing = {
      description = "No service day scored in the last 24 hours"
      namespace   = local.ns, metric = "EventsScored", stat = "SampleCount", dims = {}
      period      = 86400, periods = 1, threshold = 1, op = "LessThanThreshold", missing = "breaching"
    }
    api-errors = {
      description = "Read API returning errors"
      namespace   = "AWS/Lambda", metric = "Errors", stat = "Sum", dims = { FunctionName = "${local.name}-api" }
      period      = 300, periods = 1, threshold = 5, op = "GreaterThanOrEqualToThreshold", missing = "notBreaching"
    }
    # Sustained write throttling means snapshots are queueing behind the
    # provisioned capacity; a few are normal and retried.
    write-throttles = {
      description = "DynamoDB writes throttled beyond the retry budget"
      namespace   = "AWS/DynamoDB", metric = "WriteThrottleEvents", stat = "Sum", dims = { TableName = local.name }
      period      = 900, periods = 1, threshold = 25, op = "GreaterThanOrEqualToThreshold", missing = "notBreaching"
    }
  } : {}
}

resource "aws_cloudwatch_metric_alarm" "this" {
  for_each            = local.alarms
  alarm_name          = "${local.name}-${each.key}"
  alarm_description   = each.value.description
  namespace           = each.value.namespace
  metric_name         = each.value.metric
  statistic           = each.value.stat
  dimensions          = each.value.dims
  period              = each.value.period
  evaluation_periods  = each.value.periods
  threshold           = each.value.threshold
  comparison_operator = each.value.op
  treat_missing_data  = each.value.missing
  alarm_actions       = [aws_sns_topic.alerts.arn]
  ok_actions          = [aws_sns_topic.alerts.arn]
}

resource "aws_cloudwatch_dashboard" "this" {
  count          = var.alarms ? 1 : 0
  dashboard_name = local.name
  dashboard_body = jsonencode({
    widgets = [
      for i, w in [
        { title = "Feed age (s)", metrics = [[local.ns, "FeedAgeSeconds", { stat = "Maximum" }]] },
        { title = "Vehicles in feed", metrics = [[local.ns, "Vehicles", { stat = "Average" }]] },
        { title = "Snapshots written / poll errors", metrics = [[local.ns, "SnapshotsWritten", { stat = "Sum" }], [local.ns, "PollErrors", { stat = "Sum" }]] },
        { title = "Daily MAE (s): BC Transit vs bide+", metrics = [[local.ns, "OfficialMAE", { stat = "Maximum", period = 86400 }], [local.ns, "BidePlusMAE", { stat = "Maximum", period = 86400 }]] },
        { title = "Lambda errors", metrics = [for f in keys(local.functions) : ["AWS/Lambda", "Errors", "FunctionName", "${local.name}-${f}", { stat = "Sum" }]] },
        { title = "Ingest duration (ms)", metrics = [["AWS/Lambda", "Duration", "FunctionName", "${local.name}-ingest", { stat = "Average" }]] },
        { title = "DynamoDB consumed capacity", metrics = [["AWS/DynamoDB", "ConsumedWriteCapacityUnits", "TableName", local.name, { stat = "Sum" }], ["AWS/DynamoDB", "ConsumedReadCapacityUnits", "TableName", local.name, { stat = "Sum" }]] },
        { title = "DynamoDB throttles", metrics = [["AWS/DynamoDB", "WriteThrottleEvents", "TableName", local.name, { stat = "Sum" }], ["AWS/DynamoDB", "ReadThrottleEvents", "TableName", local.name, { stat = "Sum" }]] },
        ] : {
        type   = "metric"
        x      = (i % 2) * 12
        y      = floor(i / 2) * 6
        width  = 12
        height = 6
        properties = {
          title   = w.title
          metrics = w.metrics
          region  = data.aws_region.this.region
          period  = 300
          view    = "timeSeries"
        }
      }
    ]
  })
}
