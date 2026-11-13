variable "table_name" {
  type    = string
  default = "shopping-carts"
}

variable "customer_index" {
  type    = string
  default = "customer-index"
}

variable "gsi_projection" {
  type        = string
  default     = "ALL"
  description = "ALL: every write also writes the index. KEYS_ONLY: adds skip the index; history reads do a BatchGetItem"
}
