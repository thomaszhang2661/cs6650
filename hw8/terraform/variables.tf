variable "aws_region" {
  type    = string
  default = "us-west-2"
}

variable "name" {
  type        = string
  default     = "cart"
  description = "Prefix for the VPC, ALB, ECR repository, cluster, RDS instance and log group"
}

variable "container_port" {
  type    = number
  default = 8080
}

variable "mysql_tasks" {
  type        = number
  default     = 2
  description = "Tasks of the MySQL-backed service (stateless, so it scales horizontally)"
}

variable "dynamodb_tasks" {
  type        = number
  default     = 2
  description = "Tasks of the DynamoDB-backed service"
}

variable "db_max_open" {
  type        = number
  default     = 20
  description = "Max open MySQL connections per task; tasks × this must stay under the instance's max_connections"
}

variable "db_max_idle" {
  type        = number
  default     = 20
  description = "Idle MySQL connections kept per task"
}

variable "ddb_max_idle_conns" {
  type        = number
  default     = 100
  description = "Idle HTTPS connections to DynamoDB kept per task (the AWS SDK default is 10)"
}

variable "gsi_projection" {
  type        = string
  default     = "ALL"
  description = "Projection of the customer-index GSI: ALL or KEYS_ONLY"
}
