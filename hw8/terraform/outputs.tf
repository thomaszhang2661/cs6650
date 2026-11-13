output "mysql_url" {
  value = "http://${module.alb.dns_name}:80"
}

output "dynamodb_url" {
  value = "http://${module.alb.dns_name}:8081"
}

output "memory_url" {
  value = "http://${module.alb.dns_name}:8082"
}

output "rds_identifier" {
  description = "DBInstanceIdentifier for the RDS CloudWatch metrics"
  value       = module.rds.identifier
}

output "dynamodb_table" {
  value = module.dynamodb.table_name
}

output "cluster_name" {
  value = aws_ecs_cluster.this.name
}
