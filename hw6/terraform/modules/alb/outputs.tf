output "dns_name" {
  description = "Public DNS name of the load balancer"
  value       = aws_lb.this.dns_name
}

output "target_group_arn" {
  description = "ARN of the target group, for the ECS service"
  value       = aws_lb_target_group.this.arn
}

output "alb_arn_suffix" {
  description = "Load balancer ID as used in CloudWatch metric dimensions"
  value       = aws_lb.this.arn_suffix
}

output "target_group_arn_suffix" {
  description = "Target group ID as used in CloudWatch metric dimensions"
  value       = aws_lb_target_group.this.arn_suffix
}
