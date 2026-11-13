# HW8: the same cart service three times behind one ALB, differing only in STORE:
#
#   :80    cart-mysql     RDS MySQL (db.t3.micro, private subnets)
#   :8081  cart-dynamodb  DynamoDB (on demand)
#   :8082  cart-memory    in-memory, the Week 5 baseline (1 task: nothing is shared)

locals {
  src_dir  = "${path.module}/../src"
  src_hash = sha1(join("", [for f in sort(fileset(local.src_dir, "{*.go,go.mod,go.sum,Dockerfile}")) : filesha1("${local.src_dir}/${f}")]))
  image    = "${module.ecr.repository_url}:${substr(local.src_hash, 0, 12)}"

  listener_ports = { mysql = 80, dynamodb = 8081, memory = 8082 }

  services = {
    mysql = {
      tasks = var.mysql_tasks
      env = {
        STORE              = "mysql"
        MYSQL_HOST         = module.rds.address
        MYSQL_PORT         = tostring(module.rds.port)
        MYSQL_DB           = module.rds.db_name
        MYSQL_USER         = module.rds.username
        MYSQL_PASSWORD     = module.rds.password # plain env var: fine for a lab, use Secrets Manager in production
        DB_MAX_OPEN        = tostring(var.db_max_open)
        DB_MAX_IDLE        = tostring(var.db_max_idle)
        DB_MAX_LIFETIME_S  = "300"
        DB_MAX_IDLE_TIME_S = "120"
      }
    }
    dynamodb = {
      tasks = var.dynamodb_tasks
      env = {
        STORE                 = "dynamodb"
        DYNAMO_TABLE          = module.dynamodb.table_name
        DYNAMO_CUSTOMER_INDEX = module.dynamodb.customer_index
        AWS_REGION            = var.aws_region
        DDB_MAX_IDLE_CONNS    = tostring(var.ddb_max_idle_conns)
      }
    }
    memory = {
      tasks = 1
      env   = { STORE = "memory" }
    }
  }
}

module "network" {
  source         = "./modules/network"
  name           = var.name
  container_port = var.container_port
  listener_ports = values(local.listener_ports)
}

module "ecr" {
  source          = "./modules/ecr"
  repository_name = var.name
}

module "logging" {
  source            = "./modules/logging"
  service_name      = var.name
  retention_in_days = 7
}

module "rds" {
  source            = "./modules/rds"
  name              = var.name
  subnet_ids        = module.network.private_subnet_ids
  security_group_id = module.network.db_security_group_id
}

module "dynamodb" {
  source         = "./modules/dynamodb"
  gsi_projection = var.gsi_projection
}

module "alb" {
  source            = "./modules/alb"
  name              = var.name
  vpc_id            = module.network.vpc_id
  subnet_ids        = module.network.public_subnet_ids
  security_group_id = module.network.alb_security_group_id
  container_port    = var.container_port
  services          = local.listener_ports
}

# Reuse the lab's IAM role for the tasks (it can use DynamoDB)
data "aws_iam_role" "lab_role" {
  name = "LabRole"
}

resource "aws_ecs_cluster" "this" {
  name = "${var.name}-cluster"

  setting {
    name  = "containerInsights"
    value = "enabled"
  }
}

module "service" {
  source   = "./modules/ecs_service"
  for_each = local.services

  service_name       = "cart-${each.key}"
  cluster_id         = aws_ecs_cluster.this.id
  image              = local.image
  container_port     = var.container_port
  subnet_ids         = module.network.private_subnet_ids
  security_group_ids = [module.network.app_security_group_id]
  execution_role_arn = data.aws_iam_role.lab_role.arn
  task_role_arn      = data.aws_iam_role.lab_role.arn
  log_group_name     = module.logging.log_group_name
  region             = var.aws_region
  target_group_arn   = module.alb.target_group_arns[each.key]
  task_count         = each.value.tasks
  environment        = each.value.env
  health_command     = ["CMD", "/cart-service", "healthcheck"]

  depends_on = [docker_registry_image.app]
}

# Build & push the Go app image into ECR
resource "docker_image" "app" {
  name = local.image

  build {
    context = "../src"
  }
}

resource "docker_registry_image" "app" {
  name = docker_image.app.name
}
