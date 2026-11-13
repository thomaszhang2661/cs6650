variable "name" {
  description = "Prefix for the instance and subnet group"
  type        = string
}

variable "subnet_ids" {
  description = "Private subnets for the DB subnet group (two AZs)"
  type        = list(string)
}

variable "security_group_id" {
  description = "Security group that allows 3306 from the ECS tasks only"
  type        = string
}

variable "engine_version" {
  description = "MySQL major version (8.4; see main.tf for why not 8.0)"
  type        = string
  default     = "8.4"
}

variable "instance_class" {
  type    = string
  default = "db.t3.micro"
}

variable "db_name" {
  type    = string
  default = "carts"
}

variable "username" {
  type    = string
  default = "cartadmin"
}
