output "api_url" {
  value = aws_lambda_function_url.api.function_url
}

output "table" {
  value = aws_dynamodb_table.this.name
}

output "functions" {
  value = { for k, f in aws_lambda_function.fn : k => f.function_name }
}
