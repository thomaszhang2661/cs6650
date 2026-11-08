# HW7 Part II: order receiver (ALB -> ECS) publishing to SNS -> SQS, drained by
# an order processor (ECS). Both services run the same image with a different ROLE.

locals {
  # Tag the image with a hash of the source, so a code change produces a new
  # tag and the new task definitions roll out new tasks.
  src_dir  = "${path.module}/../src"
  src_hash = sha1(join("", [for f in sort(fileset(local.src_dir, "{*.go,go.mod,go.sum,Dockerfile}")) : filesha1("${local.src_dir}/${f}")]))
  image    = "${module.ecr.repository_url}:${substr(local.src_hash, 0, 12)}"
}

module "network" {
  source         = "./modules/network"
  name           = var.name
  container_port = var.container_port
}

module "ecr" {
  source          = "./modules/ecr"
  repository_name = var.name
}

module "logging" {
  source            = "./modules/logging"
  service_name      = var.name
  retention_in_days = var.log_retention_days
}

module "messaging" {
  source     = "./modules/messaging"
  topic_name = "order-processing-events"
  queue_name = "order-processing-queue"
}

module "alb" {
  source            = "./modules/alb"
  service_name      = var.name
  vpc_id            = module.network.vpc_id
  subnet_ids        = module.network.public_subnet_ids
  security_group_id = module.network.alb_security_group_id
  container_port    = var.container_port
  idle_timeout      = var.alb_idle_timeout
}

# Reuse the lab's IAM role for ECS tasks (it can publish to SNS and use SQS)
data "aws_iam_role" "lab_role" {
  name = "LabRole"
}

resource "aws_ecs_cluster" "this" {
  name = "${var.name}-cluster"

  # Per-task CPU and memory for the "resource utilization" part of Phase 5
  setting {
    name  = "containerInsights"
    value = var.container_insights
  }
}

module "receiver" {
  source             = "./modules/ecs_service"
  service_name       = "order-receiver"
  cluster_id         = aws_ecs_cluster.this.id
  image              = local.image
  container_port     = var.container_port
  subnet_ids         = module.network.private_subnet_ids
  security_group_ids = [module.network.receiver_security_group_id]
  execution_role_arn = data.aws_iam_role.lab_role.arn
  task_role_arn      = data.aws_iam_role.lab_role.arn
  log_group_name     = module.logging.log_group_name
  region             = var.aws_region
  target_group_arn   = module.alb.target_group_arn

  environment = {
    ROLE             = "receiver"
    SNS_TOPIC_ARN    = module.messaging.topic_arn
    PAYMENT_SLOTS    = tostring(var.payment_slots)
    PAYMENT_DELAY_MS = tostring(var.payment_delay_ms)
    AWS_REGION       = var.aws_region
  }

  depends_on = [docker_registry_image.app]
}

module "processor" {
  source             = "./modules/ecs_service"
  service_name       = "order-processor"
  cluster_id         = aws_ecs_cluster.this.id
  image              = local.image
  container_port     = var.container_port
  subnet_ids         = module.network.private_subnet_ids
  security_group_ids = [module.network.processor_security_group_id]
  execution_role_arn = data.aws_iam_role.lab_role.arn
  task_role_arn      = data.aws_iam_role.lab_role.arn
  log_group_name     = module.logging.log_group_name
  region             = var.aws_region

  environment = {
    ROLE             = "processor"
    SQS_QUEUE_URL    = module.messaging.queue_url
    WORKERS          = tostring(var.processor_workers)
    PAYMENT_DELAY_MS = tostring(var.payment_delay_ms)
    AWS_REGION       = var.aws_region
  }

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
