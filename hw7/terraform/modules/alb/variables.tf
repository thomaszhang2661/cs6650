variable "service_name" {
  description = "Base name for the load balancer and target group"
  type        = string
}

variable "vpc_id" {
  description = "VPC the targets live in"
  type        = string
}

variable "subnet_ids" {
  description = "Subnets for the load balancer (at least two AZs)"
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

variable "idle_timeout" {
  description = "Seconds the ALB waits for a response before answering 504"
  type        = number
  default     = 60
}

variable "deregistration_delay" {
  description = "Seconds a deregistering target keeps draining in-flight requests"
  type        = number
  default     = 30
}
