variable "aws_region" {
  type    = string
  default = "us-west-2"
}

variable "azs" {
  type    = list(string)
  default = ["us-west-2a", "us-west-2b"]
}

variable "name" {
  type    = string
  default = "album-store"
}

variable "instances" {
  type    = number
  default = 4
}

variable "instance_type" {
  type    = string
  default = "m5.large"
}

variable "instance_profile" {
  type    = string
  default = "LabInstanceProfile"
}

variable "key_name" {
  type    = string
  default = "hw2-key"
}

variable "operator_cidr" {
  type        = string
  description = "Your public IP as /32, for SSH"
}

variable "bucket" {
  type        = string
  description = "Existing S3 bucket (create with aws s3 mb): photo files and the build artifact"
}

variable "direct_urls" {
  type        = bool
  default     = true
  description = "Photo URLs point at the public S3 bucket; false = served through the ALB's /files route"
}

variable "workers" {
  type        = number
  default     = 128
  description = "Upload worker goroutines per instance (S3 uploads are I/O-bound)"
}
