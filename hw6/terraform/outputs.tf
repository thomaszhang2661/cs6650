output "ecs_cluster_name" {
  description = "Name of the created ECS cluster"
  value       = module.ecs.cluster_name
}

output "ecs_service_name" {
  description = "Name of the running ECS service"
  value       = module.ecs.service_name
}

output "alb_url" {
  description = "Load balancer URL to point Locust at (Part III only)"
  value       = var.enable_scaling ? "http://${module.alb[0].dns_name}" : null
}

output "dashboard_url" {
  description = "CloudWatch dashboard with the infrastructure metrics"
  value       = module.dashboard.url
}

output "image" {
  description = "Image the tasks run"
  value       = local.image
}
