# Album Store on AWS (us-west-2, same region as ChaosArena):
#
#   ChaosArena ──HTTP──▶ ALB :80 ──▶ EC2 × N  (Go binary, systemd, :8080)
#                                      │  ├── DynamoDB: albums / counters / photos
#                                      │  └── S3: photo files (public-read photos/*)
#                                      └── local spool dir + in-process worker pool
#
# The binary is cross-compiled locally (scripts/deploy.sh) and uploaded to
# s3://<bucket>/build/albumstore; instances download it at boot. The bucket is
# created with the CLI, not Terraform (Learner Lab's SCP breaks aws_s3_bucket).

terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.7.0"
    }
  }
}

provider "aws" {
  region = var.aws_region
}

data "aws_vpc" "default" { default = true }

data "aws_subnets" "default" {
  filter {
    name   = "vpc-id"
    values = [data.aws_vpc.default.id]
  }
  filter {
    name   = "default-for-az"
    values = ["true"]
  }
  filter {
    name   = "availability-zone"
    values = var.azs
  }
}

data "aws_ami" "al2023" {
  most_recent = true
  owners      = ["amazon"]
  filter {
    name   = "name"
    values = ["al2023-ami-2023.*-x86_64"]
  }
}

# ----------------------------------------------------------------- DynamoDB

resource "aws_dynamodb_table" "albums" {
  name         = "${var.name}-albums"
  billing_mode = "PAY_PER_REQUEST"
  hash_key     = "album_id"
  attribute {
    name = "album_id"
    type = "S"
  }
}

resource "aws_dynamodb_table" "counters" {
  name         = "${var.name}-counters"
  billing_mode = "PAY_PER_REQUEST"
  hash_key     = "album_id"
  attribute {
    name = "album_id"
    type = "S"
  }
}

# Keyed by photo_id (random UUID) so one busy album does not become a hot
# partition; album_id is an ordinary attribute checked by the service.
resource "aws_dynamodb_table" "photos" {
  name         = "${var.name}-photos-v2"
  billing_mode = "PAY_PER_REQUEST"
  hash_key     = "photo_id"
  attribute {
    name = "photo_id"
    type = "S"
  }
}

# ----------------------------------------------------------------- network

resource "aws_security_group" "alb" {
  name   = "${var.name}-alb"
  vpc_id = data.aws_vpc.default.id
  ingress {
    description = "public HTTP"
    from_port   = 80
    to_port     = 80
    protocol    = "tcp"
    cidr_blocks = ["0.0.0.0/0"]
  }
  egress {
    from_port   = 0
    to_port     = 0
    protocol    = "-1"
    cidr_blocks = ["0.0.0.0/0"]
  }
}

resource "aws_security_group" "app" {
  name   = "${var.name}-app"
  vpc_id = data.aws_vpc.default.id
  ingress {
    description     = "app port from the ALB only"
    from_port       = 8080
    to_port         = 8080
    protocol        = "tcp"
    security_groups = [aws_security_group.alb.id]
  }
  ingress {
    description = "SSH from the operator"
    from_port   = 22
    to_port     = 22
    protocol    = "tcp"
    cidr_blocks = [var.operator_cidr]
  }
  egress {
    from_port   = 0
    to_port     = 0
    protocol    = "-1"
    cidr_blocks = ["0.0.0.0/0"]
  }
}

# ----------------------------------------------------------------- ALB

resource "aws_lb" "alb" {
  name               = "${var.name}-alb"
  load_balancer_type = "application"
  security_groups    = [aws_security_group.alb.id]
  subnets            = data.aws_subnets.default.ids
  idle_timeout       = 300 # 200 MB uploads must not be cut off mid-stream
}

resource "aws_lb_target_group" "app" {
  name                 = "${var.name}-tg"
  port                 = 8080
  protocol             = "HTTP"
  vpc_id               = data.aws_vpc.default.id
  deregistration_delay = 30
  health_check {
    path                = "/health"
    interval            = 5
    timeout             = 3
    healthy_threshold   = 2
    unhealthy_threshold = 3
    matcher             = "200"
  }
}

resource "aws_lb_listener" "http" {
  load_balancer_arn = aws_lb.alb.arn
  port              = 80
  protocol          = "HTTP"
  default_action {
    type             = "forward"
    target_group_arn = aws_lb_target_group.app.arn
  }
}

# ----------------------------------------------------------------- EC2

resource "aws_instance" "app" {
  count                       = var.instances
  ami                         = data.aws_ami.al2023.id
  instance_type               = var.instance_type
  subnet_id                   = data.aws_subnets.default.ids[count.index % length(data.aws_subnets.default.ids)]
  vpc_security_group_ids      = [aws_security_group.app.id]
  iam_instance_profile        = var.instance_profile
  key_name                    = var.key_name
  associate_public_ip_address = true
  user_data_replace_on_change = true

  root_block_device {
    volume_type = "gp3"
    volume_size = 20 # spool space for concurrent 200 MB uploads (Learner Lab denies custom iops/throughput)
  }

  user_data = templatefile("${path.module}/app.sh.tftpl", {
    bucket          = var.bucket
    region          = var.aws_region
    albums_table    = aws_dynamodb_table.albums.name
    counters_table  = aws_dynamodb_table.counters.name
    photos_table    = aws_dynamodb_table.photos.name
    direct_urls     = var.direct_urls
    public_base_url = "http://${aws_lb.alb.dns_name}"
    workers         = var.workers
  })

  tags = { Name = "${var.name}-app-${count.index}" }
}

resource "aws_lb_target_group_attachment" "app" {
  count            = var.instances
  target_group_arn = aws_lb_target_group.app.arn
  target_id        = aws_instance.app[count.index].id
  port             = 8080
}
