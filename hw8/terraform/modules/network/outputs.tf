output "vpc_id" {
  description = "ID of the VPC"
  value       = aws_vpc.this.id
}

output "public_subnet_ids" {
  description = "Public subnets, for the load balancer"
  value       = aws_subnet.public[*].id
}

output "private_subnet_ids" {
  description = "Private subnets, for the ECS tasks"
  value       = aws_subnet.private[*].id
}

output "alb_security_group_id" {
  description = "Security group of the load balancer"
  value       = aws_security_group.alb.id
}

output "app_security_group_id" {
  description = "Security group of the cart service tasks"
  value       = aws_security_group.app.id
}

output "db_security_group_id" {
  description = "Security group of the RDS instance"
  value       = aws_security_group.db.id
}
