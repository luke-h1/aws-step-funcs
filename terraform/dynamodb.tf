resource "aws_dynamodb_table" "dynamodb_terraform_lock" {
  name         = "${var.project_name}-${var.env}-terraform-state-lock"
  hash_key     = "LockID"
  billing_mode = "PAY_PER_REQUEST"
  attribute {
    name = "LockID"
    type = "S"
  }

  tags = merge(var.tags, {
    Name = "${var.project_name}-${var.env}-terraform-state-lock"
  })
}

resource "aws_dynamodb_table" "orders" {
  name         = "${local.name_prefix}-orders"
  hash_key     = "orderId"
  billing_mode = "PAY_PER_REQUEST"

  attribute {
    name = "orderId"
    type = "S"
  }

  tags = merge(var.tags, {
    Environment = var.env
  })
}

resource "aws_dynamodb_table" "inventory" {
  name         = "${local.name_prefix}-inventory"
  hash_key     = "sku"
  billing_mode = "PAY_PER_REQUEST"

  attribute {
    name = "sku"
    type = "S"
  }

  tags = merge(var.tags, {
    Environment = var.env
  })
}

resource "aws_dynamodb_table" "reservations" {
  name         = "${local.name_prefix}-reservations"
  hash_key     = "reservationId"
  billing_mode = "PAY_PER_REQUEST"

  attribute {
    name = "reservationId"
    type = "S"
  }

  tags = merge(var.tags, {
    Environment = var.env
  })
}

resource "aws_dynamodb_table" "payments" {
  name         = "${local.name_prefix}-payments"
  hash_key     = "idempotencyKey"
  billing_mode = "PAY_PER_REQUEST"

  attribute {
    name = "idempotencyKey"
    type = "S"
  }

  attribute {
    name = "status"
    type = "S"
  }

  global_secondary_index {
    name            = "status-index"
    hash_key        = "status"
    range_key       = "idempotencyKey"
    projection_type = "ALL"
  }

  tags = merge(var.tags, {
    Environment = var.env
  })
}

resource "aws_dynamodb_table" "approvals" {
  name         = "${local.name_prefix}-approvals"
  hash_key     = "orderId"
  billing_mode = "PAY_PER_REQUEST"

  attribute {
    name = "orderId"
    type = "S"
  }

  ttl {
    attribute_name = "expiresAt"
    enabled        = true
  }

  tags = merge(var.tags, {
    Environment = var.env
  })
}
