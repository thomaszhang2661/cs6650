variable "service_name" {
  description = "ECS service name; also the dashboard name"
  type        = string
}

variable "cluster_name" {
  description = "ECS cluster name"
  type        = string
}

variable "region" {
  description = "Region the metrics live in"
  type        = string
}

variable "task_cpu" {
  description = "CPU units per task, for the per-task CPU widget's title"
  type        = string
}

variable "container_insights" {
  description = "Container Insights level of the cluster; per-task widgets need enhanced"
  type        = string
}

variable "cpu_target" {
  description = "CPU scaling target to draw on the CPU widget; null for none"
  type        = number
  default     = null
}

variable "alb_arn_suffix" {
  description = "Load balancer ID for CloudWatch dimensions; null without a load balancer"
  type        = string
  default     = null
}

variable "target_group_arn_suffix" {
  description = "Target group ID for CloudWatch dimensions; null without a load balancer"
  type        = string
  default     = null
}
