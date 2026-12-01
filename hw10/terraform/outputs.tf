output "lf_nodes" {
  description = "Leader-follower nodes (public URLs, leader first): KV_LF_NODES / -nodes"
  value       = join(",", [for n in aws_instance.node : "http://${n.public_ip}:8080"])
}

output "ll_nodes" {
  description = "Leaderless nodes (public URLs): KV_LL_NODES / -nodes"
  value       = join(",", [for n in aws_instance.node : "http://${n.public_ip}:8081"])
}

output "results_bucket" {
  value = var.bucket
}

output "client_public_ip" {
  value = try(aws_instance.client[0].public_ip, null)
}
