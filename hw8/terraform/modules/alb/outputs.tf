output "dns_name" {
  description = "Public DNS name of the load balancer"
  value       = aws_lb.this.dns_name
}

output "target_group_arns" {
  description = "Service key -> target group ARN"
  value       = { for k, tg in aws_lb_target_group.this : k => tg.arn }
}

output "alb_arn_suffix" {
  description = "Load balancer ID as used in CloudWatch metric dimensions"
  value       = aws_lb.this.arn_suffix
}

output "target_group_arn_suffixes" {
  description = "Service key -> target group ID as used in CloudWatch metric dimensions"
  value       = { for k, tg in aws_lb_target_group.this : k => tg.arn_suffix }
}
