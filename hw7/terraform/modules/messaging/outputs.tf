output "topic_arn" {
  description = "ARN of the SNS topic the receiver publishes to"
  value       = aws_sns_topic.orders.arn
}

output "queue_url" {
  description = "URL of the SQS queue the processor polls"
  value       = aws_sqs_queue.orders.url
}

output "queue_name" {
  description = "Name of the SQS queue, the dimension of its CloudWatch metrics"
  value       = aws_sqs_queue.orders.name
}
