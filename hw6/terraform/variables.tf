# Region to deploy into
variable "aws_region" {
  type    = string
  default = "us-west-2"
}

# ECR & ECS settings. Named differently from HW5's product-service, so the
# two stacks can exist side by side without name clashes.
variable "ecr_repository_name" {
  type    = string
  default = "product-search"
}

variable "service_name" {
  type    = string
  default = "product-search"
}

variable "container_port" {
  type    = number
  default = 8080
}

# Task count when auto scaling is off (Part II)
variable "ecs_count" {
  type    = number
  default = 1
}

variable "task_cpu" {
  description = "CPU units per task (256 = 0.25 vCPU)"
  type        = string
  default     = "256"
}

variable "task_memory" {
  description = "Memory per task in MiB"
  type        = string
  default     = "512"
}

variable "seed_products" {
  description = "Products generated at startup"
  type        = number
  default     = 100000
}

variable "enable_admin" {
  description = "Expose POST /admin/health to make a task fail its health checks"
  type        = bool
  default     = true
}

variable "container_insights" {
  description = "Container Insights: enabled (task counts) or enhanced (adds per-task CPU, costs more)"
  type        = string
  default     = "enabled"
}

variable "cidr_blocks" {
  description = "CIDRs that may reach tasks directly on the container port (Part II and Prometheus)"
  type        = list(string)
  default     = ["0.0.0.0/0"]
}

# How long to keep logs
variable "log_retention_days" {
  type    = number
  default = 7
}

# ---------- Part III: load balancer and auto scaling ----------

variable "enable_scaling" {
  description = "Put the service behind an ALB with auto scaling (Part III)"
  type        = bool
  default     = false
}

variable "min_tasks" {
  type    = number
  default = 2
}

variable "max_tasks" {
  type    = number
  default = 4
}

variable "scaling_metric" {
  description = "Metric the auto scaler tracks: cpu, requests, or latency"
  type        = string
  default     = "cpu"
}

variable "cpu_target" {
  description = "Target average CPU utilization in percent (scaling_metric = cpu)"
  type        = number
  default     = 70
}

variable "request_count_target" {
  description = "Target requests per task per minute (scaling_metric = requests). Calibrate from Part II: ~70% of one task's saturated throughput x 60."
  type        = number
  default     = 6000
}

variable "latency_target_seconds" {
  description = "Target average ALB target response time in seconds (scaling_metric = latency)"
  type        = number
  default     = 0.05
}

variable "scale_out_cooldown" {
  type    = number
  default = 300
}

variable "scale_in_cooldown" {
  type    = number
  default = 300
}

variable "deregistration_delay" {
  description = "Seconds a stopping task keeps draining requests before leaving the target group"
  type        = number
  default     = 30
}
