variable "cluster_name" {
  description = "ECS cluster of the service to scale"
  type        = string
}

variable "service_name" {
  description = "ECS service to scale"
  type        = string
}

variable "min_capacity" {
  description = "Fewest tasks to run"
  type        = number
}

variable "max_capacity" {
  description = "Most tasks to run"
  type        = number
}

variable "scaling_metric" {
  description = "Metric to track: cpu, requests, or latency"
  type        = string

  validation {
    condition     = contains(["cpu", "requests", "latency"], var.scaling_metric)
    error_message = "scaling_metric must be cpu, requests, or latency."
  }
}

variable "target_value" {
  description = "Target for the metric: percent (cpu), requests per target per minute (requests), or seconds (latency)"
  type        = number
}

variable "scale_out_cooldown" {
  description = "Seconds after a scale-out before another scale-out"
  type        = number
}

variable "scale_in_cooldown" {
  description = "Seconds after a scale-in before another scale-in"
  type        = number
}

variable "alb_arn_suffix" {
  description = "Load balancer ID for CloudWatch dimensions (requests and latency metrics only)"
  type        = string
}

variable "target_group_arn_suffix" {
  description = "Target group ID for CloudWatch dimensions (requests and latency metrics only)"
  type        = string
}
