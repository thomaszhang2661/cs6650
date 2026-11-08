variable "aws_region" {
  type    = string
  default = "us-west-2"
}

variable "name" {
  type        = string
  default     = "order-service"
  description = "Prefix for the VPC, ALB, ECR repository, cluster and log group"
}

variable "container_port" {
  type    = number
  default = 8080
}

variable "payment_slots" {
  type        = number
  default     = 1
  description = "Payments the sync endpoint verifies at once (1 = one every 3 s)"
}

variable "payment_delay_ms" {
  type        = number
  default     = 3000
  description = "How long one payment verification takes, in both services"
}

variable "processor_workers" {
  type        = number
  default     = 1
  description = "Worker goroutines in the order processor (Phase 5: 1, 5, 20, 100)"
}

variable "alb_idle_timeout" {
  type        = number
  default     = 60
  description = "Seconds the ALB waits for a sync order before answering 504"
}

variable "container_insights" {
  type        = string
  default     = "enabled"
  description = "Container Insights for the cluster: disabled, enabled, or enhanced"
}

variable "log_retention_days" {
  type    = number
  default = 7
}

variable "enable_lambda" {
  type        = bool
  default     = false
  description = "Subscribe the Part III Lambda to the order topic. Keep false while load testing Part II."
}

variable "lambda_name" {
  type    = string
  default = "order-lambda"
}

variable "lambda_runtime" {
  type        = string
  default     = "provided.al2"
  description = "Custom runtime for the Go binary (the assignment asks for provided.al2)"
}
