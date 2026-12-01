variable "aws_region" {
  type    = string
  default = "us-west-2"
}

variable "az" {
  type    = string
  default = "us-west-2a"
}

variable "name" {
  type    = string
  default = "kv-hw10"
}

variable "nodes" {
  type    = number
  default = 5
}

variable "first_host" {
  type        = number
  default     = 200
  description = "Node i gets private IP cidrhost(subnet, first_host + i); the load tester gets first_host + nodes"
}

variable "instance_type" {
  type    = string
  default = "t3.small"
}

variable "client_instance_type" {
  type    = string
  default = "t3.medium"
}

variable "instance_profile" {
  type        = string
  default     = "LabInstanceProfile"
  description = "Learner Lab's instance profile (LabRole: ECR pull, S3 put)"
}

variable "key_name" {
  type        = string
  default     = null
  description = "Optional EC2 key pair for SSH, e.g. hw2-key"
}

variable "operator_cidr" {
  type        = string
  description = "Your public IP as a /32, for the KV ports and SSH, e.g. 203.0.113.7/32"
}

variable "run_loadtest" {
  type        = bool
  default     = true
  description = "Start the in-VPC load-test instance, which runs all 16 runs and uploads to S3"
}

variable "run_duration" {
  type    = string
  default = "60s"
}

variable "run_rate" {
  type    = number
  default = 200
}

variable "bucket" {
  type        = string
  description = "Existing S3 bucket for the source bundles and the results (create with aws s3 mb)"
}
