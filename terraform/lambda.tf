locals {
  lambda_runtime       = "provided.al2023"
  lambda_architectures = ["arm64"]
  build_dir            = "${path.module}/../build"
  name_prefix          = "${var.project_name}-${var.env}"
  account_id           = data.aws_caller_identity.current.account_id
  region               = data.aws_region.current.name

  # State machine ARNs are built as strings. The saga definition needs Lambda
  # ARNs, and the api and import-batch Lambdas need the saga ARN, so a resource
  # reference here would form a dependency cycle.
  state_machine_names = {
    validate  = "${local.name_prefix}-order-validate"
    saga      = "${local.name_prefix}-order-saga"
    import    = "${local.name_prefix}-bulk-import"
    reconcile = "${local.name_prefix}-reconcile"
  }
  state_machine_arns = {
    for k, name in local.state_machine_names : k => "arn:aws:states:${local.region}:${local.account_id}:stateMachine:${name}"
  }
  execution_arns = {
    for k, name in local.state_machine_names : k => "arn:aws:states:${local.region}:${local.account_id}:execution:${name}:*"
  }

  orders_objects  = "${aws_s3_bucket.orders.arn}/orders/*"
  imports_objects = "${aws_s3_bucket.imports.arn}/imports/*"
  results_objects = "${aws_s3_bucket.results.arn}/*"

  common_env = {
    DEPLOYED_BY = var.deployed_by
    GIT_SHA     = var.git_sha
    ENVIRONMENT = var.env
  }

  read_orders = {
    Effect   = "Allow"
    Action   = ["s3:GetObject"]
    Resource = [local.orders_objects]
  }

  functions = {
    api = {
      description = "HTTP API: starts sagas and imports, sends approval task tokens"
      timeout     = 10
      env = {
        API_KEY         = var.api_key
        ORDERS_BUCKET   = aws_s3_bucket.orders.id
        IMPORTS_BUCKET  = aws_s3_bucket.imports.id
        APPROVALS_TABLE = aws_dynamodb_table.approvals.name
        SAGA_ARN        = local.state_machine_arns.saga
        IMPORT_ARN      = local.state_machine_arns.import
      }
      statements = [
        { Effect = "Allow", Action = ["s3:PutObject"], Resource = [local.orders_objects, local.imports_objects] },
        { Effect = "Allow", Action = ["states:StartExecution"], Resource = [local.state_machine_arns.saga, local.state_machine_arns.import] },
        { Effect = "Allow", Action = ["states:DescribeExecution"], Resource = [local.execution_arns.saga] },
        { Effect = "Allow", Action = ["states:SendTaskSuccess", "states:SendTaskFailure"], Resource = [local.state_machine_arns.saga] },
        { Effect = "Allow", Action = ["dynamodb:GetItem", "dynamodb:DeleteItem"], Resource = [aws_dynamodb_table.approvals.arn] },
      ]
    }
    validate-order = {
      description = "Validates an order loaded from its claim check"
      timeout     = 10
      env         = { MAX_ORDER_TOTAL_MINOR = tostring(var.max_order_total_minor) }
      statements  = [local.read_orders]
    }
    fraud-check = {
      description = "Scores fraud risk for an order"
      timeout     = 10
      env         = {}
      statements  = [local.read_orders]
    }
    inventory-reserve = {
      description = "Reserves stock in one DynamoDB transaction"
      timeout     = 10
      env = {
        INVENTORY_TABLE    = aws_dynamodb_table.inventory.name
        RESERVATIONS_TABLE = aws_dynamodb_table.reservations.name
      }
      statements = [
        local.read_orders,
        { Effect = "Allow", Action = ["dynamodb:PutItem", "dynamodb:UpdateItem"], Resource = [aws_dynamodb_table.reservations.arn, aws_dynamodb_table.inventory.arn] },
      ]
    }
    inventory-release = {
      description = "Compensation: returns reserved stock"
      timeout     = 10
      env = {
        INVENTORY_TABLE    = aws_dynamodb_table.inventory.name
        RESERVATIONS_TABLE = aws_dynamodb_table.reservations.name
      }
      statements = [
        { Effect = "Allow", Action = ["dynamodb:GetItem", "dynamodb:UpdateItem"], Resource = [aws_dynamodb_table.reservations.arn, aws_dynamodb_table.inventory.arn] },
      ]
    }
    payment-charge = {
      description = "Charges the order total through the fake provider"
      timeout     = 15
      env         = { PAYMENTS_TABLE = aws_dynamodb_table.payments.name }
      statements = [
        local.read_orders,
        { Effect = "Allow", Action = ["dynamodb:GetItem", "dynamodb:PutItem"], Resource = [aws_dynamodb_table.payments.arn] },
      ]
    }
    payment-refund = {
      description = "Compensation: refunds a recorded charge"
      timeout     = 15
      env         = { PAYMENTS_TABLE = aws_dynamodb_table.payments.name }
      statements = [
        { Effect = "Allow", Action = ["dynamodb:GetItem", "dynamodb:UpdateItem"], Resource = [aws_dynamodb_table.payments.arn] },
      ]
    }
    payment-settle = {
      description = "Settles one page of charged payments"
      timeout     = 30
      env         = { PAYMENTS_TABLE = aws_dynamodb_table.payments.name }
      statements = [
        { Effect = "Allow", Action = ["dynamodb:Query"], Resource = ["${aws_dynamodb_table.payments.arn}/index/status-index"] },
        { Effect = "Allow", Action = ["dynamodb:UpdateItem"], Resource = [aws_dynamodb_table.payments.arn] },
      ]
    }
    request-approval = {
      description = "Stores a task token and asks a human to approve"
      timeout     = 10
      env = {
        APPROVALS_TABLE          = aws_dynamodb_table.approvals.name
        APPROVAL_TIMEOUT_SECONDS = tostring(var.approval_timeout_seconds)
      }
      statements = [
        { Effect = "Allow", Action = ["dynamodb:PutItem"], Resource = [aws_dynamodb_table.approvals.arn] },
      ]
    }
    ship-order = {
      description = "Books a shipment with the fake carrier"
      timeout     = 10
      env         = {}
      statements  = [local.read_orders]
    }
    import-batch = {
      description = "Distributed Map child: turns CSV rows into saga executions"
      timeout     = 60
      env = {
        ORDERS_BUCKET         = aws_s3_bucket.orders.id
        SAGA_ARN              = local.state_machine_arns.saga
        MAX_ORDER_TOTAL_MINOR = tostring(var.max_order_total_minor)
      }
      statements = [
        { Effect = "Allow", Action = ["s3:PutObject"], Resource = [local.orders_objects] },
        { Effect = "Allow", Action = ["states:StartExecution"], Resource = [local.state_machine_arns.saga] },
      ]
    }
    import-summary = {
      description = "Reads the Distributed Map ResultWriter manifest"
      timeout     = 60
      env         = { RESULTS_BUCKET = aws_s3_bucket.results.id }
      statements = [
        { Effect = "Allow", Action = ["s3:GetObject", "s3:PutObject"], Resource = [local.results_objects] },
      ]
    }
  }
}

locals {
  function_names = toset(keys(local.functions))
}

resource "aws_iam_role" "lambda" {
  for_each = local.function_names
  name     = "${local.name_prefix}-${each.key}-exec-role"
  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Action    = "sts:AssumeRole"
      Effect    = "Allow"
      Principal = { Service = "lambda.amazonaws.com" }
    }]
  })
  tags = var.tags
}

resource "aws_iam_role_policy_attachment" "lambda_basic" {
  for_each   = local.function_names
  role       = aws_iam_role.lambda[each.key].name
  policy_arn = "arn:aws:iam::aws:policy/service-role/AWSLambdaBasicExecutionRole"
}

resource "aws_iam_role_policy" "lambda" {
  for_each = local.function_names
  name     = "${local.name_prefix}-${each.key}"
  role     = aws_iam_role.lambda[each.key].id
  policy = jsonencode({
    Version   = "2012-10-17"
    Statement = local.functions[each.key].statements
  })
}

resource "aws_lambda_function" "this" {
  for_each         = local.function_names
  function_name    = "${local.name_prefix}-${each.key}"
  runtime          = local.lambda_runtime
  handler          = "bootstrap"
  role             = aws_iam_role.lambda[each.key].arn
  filename         = "${local.build_dir}/${each.key}.zip"
  source_code_hash = filebase64sha256("${local.build_dir}/${each.key}.zip")
  timeout          = local.functions[each.key].timeout
  memory_size      = 128
  architectures    = local.lambda_architectures
  description      = "${local.functions[each.key].description} (${var.env})"

  environment {
    variables = merge(local.common_env, local.functions[each.key].env)
  }

  tags = merge(var.tags, {
    Environment = var.env
  })

  depends_on = [
    aws_iam_role_policy.lambda,
    aws_iam_role_policy_attachment.lambda_basic,
  ]
}

resource "aws_cloudwatch_log_group" "lambda" {
  for_each          = local.function_names
  name              = "/aws/lambda/${aws_lambda_function.this[each.key].function_name}"
  retention_in_days = 14
  log_group_class   = "STANDARD"

  tags = merge(var.tags, {
    Environment = var.env
  })
}
