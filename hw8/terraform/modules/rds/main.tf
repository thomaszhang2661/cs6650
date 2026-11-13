# RDS MySQL on db.t3.micro in the private subnets, reachable only from the
# cart service tasks' security group. Assignment settings: no final snapshot,
# no deletion protection.
#
# Engine 8.4, not 8.0: RDS for MySQL 8.0 left standard support on 2026-07-31
# and now runs only under paid Extended Support (billed per vCPU-hour, about
# ten times the db.t3.micro price). The schema and queries are the same on both.

resource "aws_db_subnet_group" "this" {
  name       = "${var.name}-db"
  subnet_ids = var.subnet_ids
}

resource "random_password" "master" {
  length  = 24
  special = false # avoid characters that need escaping in the DSN
}

resource "aws_db_instance" "this" {
  identifier     = "${var.name}-mysql"
  engine         = "mysql"
  engine_version = var.engine_version
  instance_class = var.instance_class

  allocated_storage = 20
  storage_type      = "gp3"

  db_name  = var.db_name
  username = var.username
  password = random_password.master.result

  db_subnet_group_name   = aws_db_subnet_group.this.name
  vpc_security_group_ids = [var.security_group_id]
  publicly_accessible    = false
  multi_az               = false

  skip_final_snapshot     = true
  deletion_protection     = false
  backup_retention_period = 0 # no automated backups: faster to create and delete
  apply_immediately       = true
}
