locals {
  lambda_arns = { for name in local.function_names : name => aws_lambda_function.this[name].arn }

  # templatefile fails on a placeholder with no value, but not on a value that
  # no placeholder uses, so every definition gets the same variables.
  asl_vars = merge(
    { for name, arn in local.lambda_arns : "fn_${replace(name, "-", "_")}" => arn },
    {
      validate_state_machine_arn          = local.state_machine_arns.validate
      orders_table                        = aws_dynamodb_table.orders.name
      results_bucket                      = aws_s3_bucket.results.id
      approval_threshold_minor            = var.approval_threshold_minor
      fraud_reject_score                  = var.fraud_reject_score
      approval_timeout_seconds            = var.approval_timeout_seconds
      import_batch_size                   = var.import_batch_size
      import_max_concurrency              = var.import_max_concurrency
      import_tolerated_failure_percentage = var.import_tolerated_failure_percentage
      reconcile_max_iterations            = var.reconcile_max_iterations
    },
  )
}

locals {
  # Express workflows record nothing unless logging is on, so the child logs
  # everything. Standard workflows keep history for 90 days and log errors only.
  state_machines = {
    validate  = { file = "order-validate", type = "EXPRESS", level = "ALL", include_data = true }
    saga      = { file = "order-saga", type = "STANDARD", level = "ERROR", include_data = false }
    import    = { file = "bulk-import", type = "STANDARD", level = "ERROR", include_data = false }
    reconcile = { file = "reconcile", type = "STANDARD", level = "ERROR", include_data = false }
  }

  sfn_statements = {
    validate = [
      {
        Effect   = "Allow"
        Action   = ["lambda:InvokeFunction"]
        Resource = flatten([for f in ["validate-order", "fraud-check"] : [local.lambda_arns[f], "${local.lambda_arns[f]}:*"]])
      },
    ]
    saga = [
      {
        Effect   = "Allow"
        Action   = ["lambda:InvokeFunction"]
        Resource = flatten([for f in ["inventory-reserve", "inventory-release", "payment-charge", "payment-refund", "request-approval", "ship-order"] : [local.lambda_arns[f], "${local.lambda_arns[f]}:*"]])
      },
      { Effect = "Allow", Action = ["dynamodb:PutItem", "dynamodb:UpdateItem"], Resource = [aws_dynamodb_table.orders.arn] },
      { Effect = "Allow", Action = ["states:StartExecution"], Resource = [local.state_machine_arns.validate] },
      {
        Effect = "Allow"
        Action = ["states:DescribeExecution", "states:StopExecution"]
        Resource = [
          local.execution_arns.validate,
          "arn:aws:states:${local.region}:${local.account_id}:express:${local.state_machine_names.validate}:*",
        ]
      },
      {
        # startExecution.sync polls through a managed EventBridge rule that the
        # state machine role must be able to create and read.
        Effect   = "Allow"
        Action   = ["events:PutTargets", "events:PutRule", "events:DescribeRule"]
        Resource = ["arn:aws:events:${local.region}:${local.account_id}:rule/StepFunctionsGetEventsForStepFunctionsExecutionRule"]
      },
    ]
    import = [
      {
        Effect   = "Allow"
        Action   = ["lambda:InvokeFunction"]
        Resource = flatten([for f in ["import-batch", "import-summary"] : [local.lambda_arns[f], "${local.lambda_arns[f]}:*"]])
      },
      { Effect = "Allow", Action = ["s3:GetObject"], Resource = [local.imports_objects] },
      {
        Effect   = "Allow"
        Action   = ["s3:PutObject", "s3:GetObject", "s3:ListMultipartUploadParts", "s3:AbortMultipartUpload"]
        Resource = [local.results_objects]
      },
      # A Distributed Map starts its child executions on the parent state
      # machine itself, so the role needs these on its own ARN.
      { Effect = "Allow", Action = ["states:StartExecution"], Resource = [local.state_machine_arns.import] },
      { Effect = "Allow", Action = ["states:DescribeExecution", "states:StopExecution"], Resource = [local.execution_arns.import] },
    ]
    reconcile = [
      {
        Effect   = "Allow"
        Action   = ["lambda:InvokeFunction"]
        Resource = [local.lambda_arns["payment-settle"], "${local.lambda_arns["payment-settle"]}:*"]
      },
      { Effect = "Allow", Action = ["states:StartExecution"], Resource = [local.state_machine_arns.reconcile] },
    ]
  }

  # Vended log delivery and X-Ray do not support resource-level permissions.
  sfn_common_statements = [
    {
      Effect = "Allow"
      Action = [
        "logs:CreateLogDelivery",
        "logs:GetLogDelivery",
        "logs:UpdateLogDelivery",
        "logs:DeleteLogDelivery",
        "logs:ListLogDeliveries",
        "logs:PutResourcePolicy",
        "logs:DescribeResourcePolicies",
        "logs:DescribeLogGroups",
      ]
      Resource = ["*"]
    },
    {
      Effect   = "Allow"
      Action   = ["xray:PutTraceSegments", "xray:PutTelemetryRecords", "xray:GetSamplingRules", "xray:GetSamplingTargets"]
      Resource = ["*"]
    },
  ]
}

resource "aws_iam_role" "sfn" {
  for_each = local.state_machines
  name     = "${local.state_machine_names[each.key]}-role"
  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Action    = "sts:AssumeRole"
      Effect    = "Allow"
      Principal = { Service = "states.amazonaws.com" }
      Condition = {
        StringEquals = { "aws:SourceAccount" = local.account_id }
      }
    }]
  })
  tags = var.tags
}

resource "aws_iam_role_policy" "sfn" {
  for_each = local.state_machines
  name     = "${local.state_machine_names[each.key]}-policy"
  role     = aws_iam_role.sfn[each.key].id
  policy = jsonencode({
    Version   = "2012-10-17"
    Statement = concat(local.sfn_common_statements, local.sfn_statements[each.key])
  })
}

# The vendedlogs prefix matters: CloudWatch Logs caps resource policies at 5120
# characters, and log groups under /aws/vendedlogs/ do not add to that policy.
resource "aws_cloudwatch_log_group" "sfn" {
  for_each          = local.state_machines
  name              = "/aws/vendedlogs/states/${local.state_machine_names[each.key]}"
  retention_in_days = 14
  log_group_class   = "STANDARD"

  tags = merge(var.tags, {
    Environment = var.env
  })
}

resource "aws_sfn_state_machine" "this" {
  for_each   = local.state_machines
  name       = local.state_machine_names[each.key]
  type       = each.value.type
  role_arn   = aws_iam_role.sfn[each.key].arn
  definition = templatefile("${path.module}/../statemachines/${each.value.file}.asl.json", local.asl_vars)
  publish    = true

  logging_configuration {
    log_destination        = "${aws_cloudwatch_log_group.sfn[each.key].arn}:*"
    include_execution_data = each.value.include_data
    level                  = each.value.level
  }

  tracing_configuration {
    enabled = true
  }

  tags = merge(var.tags, {
    Environment = var.env
  })

  depends_on = [aws_iam_role_policy.sfn]
}

