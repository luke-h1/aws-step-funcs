resource "aws_sns_topic" "alarms" {
  name = "${local.name_prefix}-alarms"
  tags = merge(var.tags, {
    Environment = var.env
  })
}

resource "aws_sns_topic_policy" "alarms" {
  arn = aws_sns_topic.alarms.arn

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "cloudwatch.amazonaws.com" }
      Action    = "SNS:Publish"
      Resource  = aws_sns_topic.alarms.arn
      Condition = {
        ArnLike      = { "aws:SourceArn" = "arn:aws:cloudwatch:${local.region}:${local.account_id}:alarm:*" }
        StringEquals = { "aws:SourceAccount" = local.account_id }
      }
    }]
  })
}

resource "aws_sns_topic_subscription" "email" {
  count     = var.alarm_email == "" ? 0 : 1
  topic_arn = aws_sns_topic.alarms.arn
  protocol  = "email"
  endpoint  = var.alarm_email
}

locals {
  execution_alarms = merge([
    for k, m in aws_sfn_state_machine.this : {
      "${k}-failed"    = { machine = m.arn, metric = "ExecutionsFailed" }
      "${k}-timed-out" = { machine = m.arn, metric = "ExecutionsTimedOut" }
      "${k}-throttled" = { machine = m.arn, metric = "ExecutionThrottled" }
    }
  ]...)
}

resource "aws_cloudwatch_metric_alarm" "executions" {
  for_each = local.execution_alarms

  alarm_name          = "${local.name_prefix}-${each.key}"
  alarm_description   = "${each.value.metric} on ${each.value.machine}"
  comparison_operator = "GreaterThanOrEqualToThreshold"
  evaluation_periods  = 1
  threshold           = 1
  treat_missing_data  = "notBreaching"
  alarm_actions       = [aws_sns_topic.alarms.arn]
  ok_actions          = [aws_sns_topic.alarms.arn]

  metric_name = each.value.metric
  namespace   = "AWS/States"
  period      = 300
  statistic   = "Sum"

  dimensions = {
    StateMachineArn = each.value.machine
  }

  tags = merge(var.tags, {
    Environment = var.env
  })
}

# ExecutionsFailed cannot tell a failed compensation apart from other failures,
# so a log metric picks out the error name from the ERROR-level execution log.
resource "aws_cloudwatch_log_metric_filter" "compensation_failed" {
  name           = "${local.name_prefix}-compensation-failed"
  log_group_name = aws_cloudwatch_log_group.sfn["saga"].name
  pattern        = "{ $.type = \"ExecutionFailed\" && $.details.error = \"CompensationFailed\" }"

  metric_transformation {
    name          = "CompensationFailed"
    namespace     = var.project_name
    value         = "1"
    default_value = "0"
  }
}

resource "aws_cloudwatch_metric_alarm" "compensation_failed" {
  alarm_name          = "${local.name_prefix}-compensation-failed"
  alarm_description   = "An order saga could not refund or release stock. Fix by hand."
  comparison_operator = "GreaterThanOrEqualToThreshold"
  evaluation_periods  = 1
  threshold           = 1
  treat_missing_data  = "notBreaching"
  alarm_actions       = [aws_sns_topic.alarms.arn]

  metric_name = "CompensationFailed"
  namespace   = var.project_name
  period      = 60
  statistic   = "Sum"

  tags = merge(var.tags, {
    Environment = var.env
  })
}
