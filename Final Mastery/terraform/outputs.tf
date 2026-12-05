output "base_url" {
  value = "http://${aws_lb.alb.dns_name}"
}

output "instance_ips" {
  value = aws_instance.app[*].public_ip
}
