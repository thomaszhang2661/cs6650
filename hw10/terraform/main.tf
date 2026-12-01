# HW10 on AWS: five EC2 nodes, each running two containers built from src/Dockerfile:
#
#   :8080  leader-follower node  (node 0 is the leader)
#   :8081  leaderless node
#
# The source is zipped and uploaded to S3; every instance downloads it and
# runs `docker build` with the same Dockerfile used locally, so no local
# Docker or ECR is needed to deploy.
#
# Discovery is static, as the assignment suggests: every node gets a fixed
# private IP (cidrhost of the subnet), so each container is started with the
# full peer list before any instance exists. A sixth instance runs the load
# tester inside the VPC (so latencies are not inflated by the laptop's round
# trip to Oregon) and uploads its CSVs to S3.

locals {
  node_ips  = [for i in range(var.nodes) : cidrhost(data.aws_subnet.s.cidr_block, var.first_host + i)]
  client_ip = cidrhost(data.aws_subnet.s.cidr_block, var.first_host + var.nodes)
  lf_peers  = join(",", [for ip in local.node_ips : "http://${ip}:8080"])
  ll_peers  = join(",", [for ip in local.node_ips : "http://${ip}:8081"])
}

data "aws_vpc" "default" { default = true }

data "aws_subnets" "az" {
  filter {
    name   = "vpc-id"
    values = [data.aws_vpc.default.id]
  }
  filter {
    name   = "availability-zone"
    values = [var.az]
  }
  filter {
    name   = "default-for-az"
    values = ["true"]
  }
}

data "aws_subnet" "s" { id = data.aws_subnets.az.ids[0] }

data "aws_ami" "al2023" {
  most_recent = true
  owners      = ["amazon"]
  filter {
    name   = "name"
    values = ["al2023-ami-2023.*-x86_64"]
  }
}

# --------------------------------------------------------- source bundles

# The bucket is created outside Terraform (`aws s3 mb`, see README): Learner
# Lab's service control policy denies s3:GetBucketObjectLockConfiguration,
# which the aws_s3_bucket resource needs. Putting objects is allowed.

data "archive_file" "src" {
  type        = "zip"
  source_dir  = "${path.module}/../src"
  excludes    = ["*_test.go"]
  output_path = "${path.module}/.build/src.zip"
}

data "archive_file" "load" {
  type        = "zip"
  output_path = "${path.module}/.build/loadtest.zip"
  source {
    filename = "main.go"
    content  = file("${path.module}/../loadtest/main.go")
  }
  source {
    filename = "go.mod"
    content  = file("${path.module}/../loadtest/go.mod")
  }
  source {
    filename = "Dockerfile"
    content  = file("${path.module}/../loadtest/Dockerfile")
  }
}

resource "aws_s3_object" "src" {
  bucket = var.bucket
  key    = "build/src-${data.archive_file.src.output_md5}.zip"
  source = data.archive_file.src.output_path
}

resource "aws_s3_object" "load" {
  bucket = var.bucket
  key    = "build/loadtest-${data.archive_file.load.output_md5}.zip"
  source = data.archive_file.load.output_path
}

# ------------------------------------------------------------ networking

resource "aws_security_group" "kv" {
  name   = "${var.name}-sg"
  vpc_id = data.aws_vpc.default.id

  ingress {
    description = "KV API from the operator IP"
    from_port   = 8080
    to_port     = 8081
    protocol    = "tcp"
    cidr_blocks = [var.operator_cidr]
  }
  ingress {
    description = "SSH from the operator IP"
    from_port   = 22
    to_port     = 22
    protocol    = "tcp"
    cidr_blocks = [var.operator_cidr]
  }
  ingress {
    description = "node-to-node and load tester"
    from_port   = 8080
    to_port     = 8081
    protocol    = "tcp"
    self        = true
  }
  egress {
    from_port   = 0
    to_port     = 0
    protocol    = "-1"
    cidr_blocks = ["0.0.0.0/0"]
  }
}

# ----------------------------------------------------------------- nodes

resource "aws_instance" "node" {
  count                       = var.nodes
  ami                         = data.aws_ami.al2023.id
  instance_type               = var.instance_type
  subnet_id                   = data.aws_subnet.s.id
  private_ip                  = local.node_ips[count.index]
  vpc_security_group_ids      = [aws_security_group.kv.id]
  iam_instance_profile        = var.instance_profile
  key_name                    = var.key_name
  associate_public_ip_address = true
  user_data_replace_on_change = true

  user_data = templatefile("${path.module}/node.sh.tftpl", {
    src      = "s3://${var.bucket}/${aws_s3_object.src.key}"
    node_id  = count.index
    lf_peers = local.lf_peers
    ll_peers = local.ll_peers
  })

  tags = { Name = "${var.name}-node-${count.index}" }
}

resource "aws_instance" "client" {
  count                       = var.run_loadtest ? 1 : 0
  ami                         = data.aws_ami.al2023.id
  instance_type               = var.client_instance_type
  subnet_id                   = data.aws_subnet.s.id
  private_ip                  = local.client_ip
  vpc_security_group_ids      = [aws_security_group.kv.id]
  iam_instance_profile        = var.instance_profile
  key_name                    = var.key_name
  associate_public_ip_address = true
  user_data_replace_on_change = true

  user_data = templatefile("${path.module}/client.sh.tftpl", {
    src      = "s3://${var.bucket}/${aws_s3_object.load.key}"
    lf_peers = local.lf_peers
    ll_peers = local.ll_peers
    bucket   = var.bucket
    duration = var.run_duration
    rate     = var.run_rate
  })

  tags       = { Name = "${var.name}-loadtest" }
  depends_on = [aws_instance.node]
}
