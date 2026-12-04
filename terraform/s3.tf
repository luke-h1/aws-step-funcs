resource "aws_s3_bucket" "orders" {
  bucket        = "${local.name_prefix}-orders-${data.aws_caller_identity.current.account_id}"
  force_destroy = true
  tags = merge(var.tags, {
    Environment = var.env
  })
}

resource "aws_s3_bucket_lifecycle_configuration" "orders" {
  bucket = aws_s3_bucket.orders.id

  rule {
    id     = "expire-claim-checks"
    status = "Enabled"
    filter {
      prefix = "orders/"
    }
    expiration {
      days = var.claim_check_retention_days
    }
  }
}

resource "aws_s3_bucket" "imports" {
  bucket        = "${local.name_prefix}-imports-${data.aws_caller_identity.current.account_id}"
  force_destroy = true
  tags = merge(var.tags, {
    Environment = var.env
  })
}

resource "aws_s3_bucket" "results" {
  bucket        = "${local.name_prefix}-results-${data.aws_caller_identity.current.account_id}"
  force_destroy = true
  tags = merge(var.tags, {
    Environment = var.env
  })
}

resource "aws_s3_bucket_public_access_block" "all" {
  for_each = {
    orders  = aws_s3_bucket.orders.id
    imports = aws_s3_bucket.imports.id
    results = aws_s3_bucket.results.id
  }
  bucket                  = each.value
  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}
