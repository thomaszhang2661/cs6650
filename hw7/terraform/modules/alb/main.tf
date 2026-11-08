# Internet-facing Application Load Balancer in front of the ECS tasks
resource "aws_lb" "this" {
  name               = "${var.service_name}-alb"
  load_balancer_type = "application"
  internal           = false
  subnets            = var.subnet_ids
  security_groups    = [var.security_group_id]

  # A sync order that waits longer than this for the payment slot gets a 504.
  idle_timeout = var.idle_timeout
}

# Fargate tasks get their own ENI, so targets are registered by IP.
# ECS registers and deregisters task IPs here as tasks start and stop.
resource "aws_lb_target_group" "this" {
  name        = "${var.service_name}-tg"
  target_type = "ip"
  protocol    = "HTTP"
  port        = var.container_port
  vpc_id      = var.vpc_id

  # How long a stopping target keeps finishing in-flight requests before it is
  # removed. The 300 s default makes every redeploy drag on.
  deregistration_delay = var.deregistration_delay

  health_check {
    path                = "/health"
    protocol            = "HTTP"
    matcher             = "200"
    interval            = 30
    timeout             = 5
    healthy_threshold   = 2
    unhealthy_threshold = 2
  }
}

resource "aws_lb_listener" "http" {
  load_balancer_arn = aws_lb.this.arn
  port              = 80
  protocol          = "HTTP"

  default_action {
    type             = "forward"
    target_group_arn = aws_lb_target_group.this.arn
  }
}
