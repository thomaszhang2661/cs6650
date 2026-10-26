output "policy_name" {
  description = "Name of the target tracking policy"
  value       = aws_appautoscaling_policy.this.name
}
