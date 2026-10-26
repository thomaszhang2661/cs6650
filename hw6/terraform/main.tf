# Wire together the modules. Part II runs one task reached directly by its
# public IP; `enable_scaling = true` (Part III) adds an ALB, a target group,
# and CPU-based auto scaling in front of the same service.

locals {
  # Tag the image with a hash of the source, so a code change produces a new
  # tag: Terraform rebuilds and pushes it, and the new task definition makes
  # ECS roll out new tasks. No manual -replace or force-new-deployment needed.
  src_dir  = "${path.module}/../src"
  src_hash = sha1(join("", [for f in sort(fileset(local.src_dir, "{*.go,go.mod,go.sum,Dockerfile}")) : filesha1("${local.src_dir}/${f}")]))
  image    = "${module.ecr.repository_url}:${substr(local.src_hash, 0, 12)}"

  scaling_targets = {
    cpu      = var.cpu_target
    requests = var.request_count_target
    latency  = var.latency_target_seconds
  }
}

module "network" {
  source         = "./modules/network"
  service_name   = var.service_name
  container_port = var.container_port
  cidr_blocks    = var.cidr_blocks
}

module "ecr" {
  source          = "./modules/ecr"
  repository_name = var.ecr_repository_name
}

module "logging" {
  source            = "./modules/logging"
  service_name      = var.service_name
  retention_in_days = var.log_retention_days
}

# Reuse an existing IAM role for ECS tasks
data "aws_iam_role" "lab_role" {
  name = "LabRole"
}

module "alb" {
  source               = "./modules/alb"
  count                = var.enable_scaling ? 1 : 0
  service_name         = var.service_name
  vpc_id               = module.network.vpc_id
  subnet_ids           = module.network.subnet_ids
  security_group_id    = module.network.alb_security_group_id
  container_port       = var.container_port
  deregistration_delay = var.deregistration_delay
}

module "ecs" {
  source             = "./modules/ecs"
  service_name       = var.service_name
  image              = local.image
  container_port     = var.container_port
  subnet_ids         = module.network.subnet_ids
  security_group_ids = [module.network.security_group_id]
  execution_role_arn = data.aws_iam_role.lab_role.arn
  task_role_arn      = data.aws_iam_role.lab_role.arn
  log_group_name     = module.logging.log_group_name
  ecs_count          = var.enable_scaling ? var.min_tasks : var.ecs_count
  region             = var.aws_region
  cpu                = var.task_cpu
  memory             = var.task_memory
  container_insights = var.container_insights
  target_group_arn   = var.enable_scaling ? module.alb[0].target_group_arn : null

  environment = {
    SEED_PRODUCTS = tostring(var.seed_products)
    ENABLE_ADMIN  = tostring(var.enable_admin)
  }

  # Create the ECS service only after the image is in ECR,
  # so the first tasks don't fail trying to pull a missing image.
  depends_on = [docker_registry_image.app]
}

module "autoscaling" {
  source                  = "./modules/autoscaling"
  count                   = var.enable_scaling ? 1 : 0
  cluster_name            = module.ecs.cluster_name
  service_name            = module.ecs.service_name
  min_capacity            = var.min_tasks
  max_capacity            = var.max_tasks
  scaling_metric          = var.scaling_metric
  target_value            = local.scaling_targets[var.scaling_metric]
  scale_out_cooldown      = var.scale_out_cooldown
  scale_in_cooldown       = var.scale_in_cooldown
  alb_arn_suffix          = module.alb[0].alb_arn_suffix
  target_group_arn_suffix = module.alb[0].target_group_arn_suffix
}

module "dashboard" {
  source                  = "./modules/dashboard"
  service_name            = module.ecs.service_name
  cluster_name            = module.ecs.cluster_name
  region                  = var.aws_region
  task_cpu                = var.task_cpu
  container_insights      = var.container_insights
  cpu_target              = var.enable_scaling && var.scaling_metric == "cpu" ? var.cpu_target : null
  alb_arn_suffix          = var.enable_scaling ? module.alb[0].alb_arn_suffix : null
  target_group_arn_suffix = var.enable_scaling ? module.alb[0].target_group_arn_suffix : null
}

# Build & push the Go app image into ECR
resource "docker_image" "app" {
  name = local.image

  build {
    # Relative path from terraform/ to src/
    context = "../src"
  }
}

resource "docker_registry_image" "app" {
  name = docker_image.app.name
}
