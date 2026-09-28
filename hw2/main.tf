# You probably want to keep your ip address a secret as well
variable "ssh_cidr" {
  type        = string
  description = "Your home IP in CIDR notation"
}

# name of the existing AWS key pair
variable "ssh_key_name" {
  type        = string
  description = "Name of your existing AWS key pair"
}

# The provider of your cloud service, in this case it is AWS. 
provider "aws" {
  region = "us-west-2" # Which region you are working on
}

# Your ec2 instances (now 2!)
resource "aws_instance" "demo-instance" {
  count                  = 2
  ami                    = data.aws_ami.al2023.id
  instance_type          = "t2.micro"
  iam_instance_profile   = "LabInstanceProfile"
  vpc_security_group_ids = [aws_security_group.ssh.id]
  key_name               = var.ssh_key_name

  # 开机自动装好 git + docker,不用再手动 SSH 进去装一遍。
  # user_data 只在实例【首次启动】时执行一次,所以改了它必须重建实例
  # (见下面的 user_data_replace_on_change)。
  user_data = <<-EOF
    #!/bin/bash
    set -euxo pipefail

    dnf install -y git docker

    systemctl enable --now docker

    # 让 ec2-user 不用 sudo 就能跑 docker
    # (注意:SSH 进去后组权限才生效,已有会话需要重新登录)
    usermod -aG docker ec2-user

    # 留个完成标记,方便确认 bootstrap 真的跑完了
    echo "bootstrap finished at $(date -Is)" > /var/log/bootstrap-complete
  EOF

  # 默认是 false —— 那样改了 user_data 也不会重建实例,
  # 脚本就永远不会在现有机器上执行,等于白改。
  user_data_replace_on_change = true

  tags = {
    Name = "terraform-created-instance-${count.index}"
  }
}

# Your security that grants ssh access from 
# your ip address to your ec2 instance
resource "aws_security_group" "ssh" {
  name        = "allow_ssh_from_me"
  description = "SSH from a single IP"
  ingress {
    description = "SSH"
    from_port   = 22
    to_port     = 22
    protocol    = "tcp"
    cidr_blocks = [var.ssh_cidr]
  }

  # Album API —— 容器里的 gin 服务
  ingress {
    description = "Album API"
    from_port   = 8080
    to_port     = 8080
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

# latest Amazon Linux 2023 AMI
data "aws_ami" "al2023" {
  most_recent = true
  owners      = ["amazon"]
  filter {
    name   = "name"
    values = ["al2023-ami-*-x86_64-ebs"]
  }
}

output "ec2_public_dns" {
  value = aws_instance.demo-instance[*].public_dns # ✅
}

output "ec2_public_ips" {
  value = aws_instance.demo-instance[*].public_ip
}
