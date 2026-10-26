# ECS Cluster
resource "aws_ecs_cluster" "this" {
  name = "${var.service_name}-cluster"

  # Publishes ECS/ContainerInsights metrics such as DesiredTaskCount and
  # RunningTaskCount, used to watch auto scaling. "enhanced" adds per-task metrics.
  setting {
    name  = "containerInsights"
    value = var.container_insights
  }
}

# Task Definition
resource "aws_ecs_task_definition" "this" {
  family                   = "${var.service_name}-task"
  network_mode             = "awsvpc"
  requires_compatibilities = ["FARGATE"]
  cpu                      = var.cpu
  memory                   = var.memory

  execution_role_arn = var.execution_role_arn
  task_role_arn      = var.task_role_arn

  container_definitions = jsonencode([{
    name      = local.container_name
    image     = var.image
    essential = true

    portMappings = [{
      containerPort = var.container_port
    }]

    environment = [
      for k, v in var.environment : { name = k, value = v }
    ]

    logConfiguration = {
      logDriver = "awslogs"
      options = {
        "awslogs-group"         = var.log_group_name
        "awslogs-region"        = var.region
        "awslogs-stream-prefix" = "ecs"
      }
    }
  }])
}

locals {
  container_name = "${var.service_name}-container"
}

# ECS Service
resource "aws_ecs_service" "this" {
  name            = var.service_name
  cluster         = aws_ecs_cluster.this.id
  task_definition = aws_ecs_task_definition.this.arn
  desired_count   = var.ecs_count
  launch_type     = "FARGATE"

  network_configuration {
    subnets          = var.subnet_ids
    security_groups  = var.security_group_ids
    assign_public_ip = true
  }

  # Behind a load balancer (Part III), ECS registers each task's IP in the
  # target group when it starts and deregisters it when it stops.
  dynamic "load_balancer" {
    for_each = var.target_group_arn == null ? [] : [var.target_group_arn]
    content {
      target_group_arn = load_balancer.value
      container_name   = local.container_name
      container_port   = var.container_port
    }
  }

  # Don't let ECS replace a new task for failing ALB health checks before it
  # has had a chance to start up.
  health_check_grace_period_seconds = var.target_group_arn == null ? null : 60

  lifecycle {
    # Once auto scaling manages the task count, a later `terraform apply`
    # must not reset it to ecs_count in the middle of an experiment.
    ignore_changes = [desired_count]
  }
}
