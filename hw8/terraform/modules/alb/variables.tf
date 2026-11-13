variable "name" {
  description = "Prefix for the load balancer and target groups"
  type        = string
}

variable "vpc_id" {
  description = "VPC the targets live in"
  type        = string
}

variable "subnet_ids" {
  description = "Public subnets for the load balancer (at least two AZs)"
  type        = list(string)
}

variable "security_group_id" {
  description = "Security group for the load balancer"
  type        = string
}

variable "container_port" {
  description = "Port the targets listen on"
  type        = number
}

variable "services" {
  description = "Service key -> listener port, e.g. { mysql = 80, dynamodb = 8081 }"
  type        = map(number)
}
