# One table, one item per cart (items embedded as a map), partition key
# cart_id (random 31-bit numbers: even spread, no hot key), no sort key.
# The customer-index GSI (customer_id, created_at) serves customer history.
# On-demand capacity: no capacity planning, pay per request.

resource "aws_dynamodb_table" "carts" {
  name         = var.table_name
  billing_mode = "PAY_PER_REQUEST"
  hash_key     = "cart_id"

  attribute {
    name = "cart_id"
    type = "N"
  }

  attribute {
    name = "customer_id"
    type = "N"
  }

  attribute {
    name = "created_at"
    type = "S"
  }

  global_secondary_index {
    name            = var.customer_index
    hash_key        = "customer_id"
    range_key       = "created_at"
    projection_type = var.gsi_projection
  }
}
