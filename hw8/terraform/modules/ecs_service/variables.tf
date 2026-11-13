variable "service_name" {
  type        = string
  description = "Name of the ECS service and prefix of its task definition"
}

variable "cluster_id" {
  type        = string
  description = "ECS cluster to run in"
}

variable "image" {
  type        = string
  description = "ECR image URI (with tag)"
}

variable "container_port" {
  type        = number
  description = "Port the app listens on"
}

variable "subnet_ids" {
  type        = list(string)
  description = "Subnets for the Fargate tasks"
}

variable "security_group_ids" {
  type        = list(string)
  description = "Security groups for the Fargate tasks"
}

variable "execution_role_arn" {
  type        = string
  description = "ECS task execution role ARN"
}

variable "task_role_arn" {
  type        = string
  description = "IAM role the app runs as (SNS publish, SQS receive/delete)"
}

variable "log_group_name" {
  type        = string
  description = "CloudWatch log group name"
}

variable "region" {
  type        = string
  description = "AWS region (for the awslogs driver)"
}

variable "task_count" {
  type        = number
  default     = 1
  description = "Desired number of tasks"
}

variable "cpu" {
  type        = string
  default     = "256"
  description = "vCPU units"
}

variable "memory" {
  type        = string
  default     = "512"
  description = "Memory (MiB)"
}

variable "environment" {
  type        = map(string)
  default     = {}
  description = "Environment variables for the container"
}

variable "target_group_arn" {
  type        = string
  default     = null
  description = "Target group to register tasks in; null runs without a load balancer"
}

variable "health_command" {
  type        = list(string)
  description = "Container health check command"
}
