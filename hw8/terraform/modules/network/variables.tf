variable "name" {
  description = "Prefix for resource names"
  type        = string
}

variable "container_port" {
  description = "Port the cart service listens on"
  type        = number
}

variable "vpc_cidr" {
  description = "CIDR block of the VPC"
  type        = string
  default     = "10.0.0.0/16"
}

variable "public_subnet_cidrs" {
  description = "Public subnets, one per AZ (ALB, NAT gateway)"
  type        = list(string)
  default     = ["10.0.1.0/24", "10.0.2.0/24"]
}

variable "private_subnet_cidrs" {
  description = "Private subnets, one per AZ (ECS tasks, RDS)"
  type        = list(string)
  default     = ["10.0.10.0/24", "10.0.11.0/24"]
}

variable "listener_ports" {
  description = "ALB listener ports to open"
  type        = list(number)
}
