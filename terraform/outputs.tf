output "base_url" {
  description = "invoke URL of the API Gateway stage"
  value       = aws_apigatewayv2_stage.api.invoke_url
}

output "state_machine_arns" {
  description = "ARNs of the state machines"
  value       = { for k, m in aws_sfn_state_machine.this : k => m.arn }
}

output "inventory_table" {
  description = "Table to seed with stock before placing orders"
  value       = aws_dynamodb_table.inventory.name
}
