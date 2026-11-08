# SNS topic fanned out to one SQS queue: the receiver publishes, the processor
# polls. Part III will subscribe a Lambda to the same topic; that subscription
# must stay off whenever Part II is load tested.

resource "aws_sns_topic" "orders" {
  name = var.topic_name
}

resource "aws_sqs_queue" "orders" {
  name                       = var.queue_name
  visibility_timeout_seconds = 30     # default
  message_retention_seconds  = 345600 # 4 days, the default
  receive_wait_time_seconds  = 20     # long polling
}

# Let the topic, and only this topic, deliver into the queue
data "aws_iam_policy_document" "sns_to_sqs" {
  statement {
    effect    = "Allow"
    actions   = ["sqs:SendMessage"]
    resources = [aws_sqs_queue.orders.arn]

    principals {
      type        = "Service"
      identifiers = ["sns.amazonaws.com"]
    }

    condition {
      test     = "ArnEquals"
      variable = "aws:SourceArn"
      values   = [aws_sns_topic.orders.arn]
    }
  }
}

resource "aws_sqs_queue_policy" "orders" {
  queue_url = aws_sqs_queue.orders.id
  policy    = data.aws_iam_policy_document.sns_to_sqs.json
}

resource "aws_sns_topic_subscription" "queue" {
  topic_arn = aws_sns_topic.orders.arn
  protocol  = "sqs"
  endpoint  = aws_sqs_queue.orders.arn

  # Deliver the order JSON as the message body, not wrapped in an SNS envelope
  raw_message_delivery = true

  depends_on = [aws_sqs_queue_policy.orders]
}
