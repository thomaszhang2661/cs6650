output "alb_url" {
  description = "Base URL for Locust (--host)"
  value       = "http://${module.alb.dns_name}"
}

output "sns_topic_arn" {
  value = module.messaging.topic_arn
}

output "sqs_queue_url" {
  value = module.messaging.queue_url
}

output "sqs_queue_name" {
  description = "QueueName dimension for the SQS metrics in CloudWatch"
  value       = module.messaging.queue_name
}

output "cluster_name" {
  value = aws_ecs_cluster.this.name
}

output "processor_workers" {
  value = var.processor_workers
}

output "lambda_log_group" {
  value = aws_cloudwatch_log_group.lambda.name
}

output "lambda_subscribed" {
  value = var.enable_lambda
}
