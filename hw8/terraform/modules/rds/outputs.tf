output "address" {
  description = "Hostname of the instance"
  value       = aws_db_instance.this.address
}

output "port" {
  value = aws_db_instance.this.port
}

output "db_name" {
  value = aws_db_instance.this.db_name
}

output "username" {
  value = aws_db_instance.this.username
}

output "password" {
  value     = random_password.master.result
  sensitive = true
}

output "identifier" {
  description = "DBInstanceIdentifier, the dimension of the RDS CloudWatch metrics"
  value       = aws_db_instance.this.identifier
}
