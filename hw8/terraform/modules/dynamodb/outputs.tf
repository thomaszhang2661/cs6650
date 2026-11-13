output "table_name" {
  value = aws_dynamodb_table.carts.name
}

output "customer_index" {
  value = var.customer_index
}
