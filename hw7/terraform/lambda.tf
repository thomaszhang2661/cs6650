# Part III: a Lambda subscribed directly to the order topic (no SQS, no workers).
#
# The function always exists; only the SNS subscription is switched by
# enable_lambda (default false). Keep it off while load testing Part II with
# Locust: every published order would also invoke the Lambda.
#
# Build the binary first: ../lambda/build.sh

data "archive_file" "lambda" {
  type        = "zip"
  source_file = "${path.module}/../lambda/build/bootstrap"
  output_path = "${path.module}/../lambda/build/order-lambda.zip"
}

resource "aws_cloudwatch_log_group" "lambda" {
  name              = "/aws/lambda/${var.lambda_name}"
  retention_in_days = var.log_retention_days
}

resource "aws_lambda_function" "orders" {
  function_name    = var.lambda_name
  role             = data.aws_iam_role.lab_role.arn
  runtime          = var.lambda_runtime
  handler          = "bootstrap"
  architectures    = ["x86_64"]
  memory_size      = 512
  timeout          = 10 # the work takes 3 s
  filename         = data.archive_file.lambda.output_path
  source_code_hash = data.archive_file.lambda.output_base64sha256

  depends_on = [aws_cloudwatch_log_group.lambda]
}

resource "aws_lambda_permission" "sns" {
  statement_id  = "AllowOrderTopic"
  action        = "lambda:InvokeFunction"
  function_name = aws_lambda_function.orders.function_name
  principal     = "sns.amazonaws.com"
  source_arn    = module.messaging.topic_arn
}

resource "aws_sns_topic_subscription" "lambda" {
  count     = var.enable_lambda ? 1 : 0
  topic_arn = module.messaging.topic_arn
  protocol  = "lambda"
  endpoint  = aws_lambda_function.orders.arn

  depends_on = [aws_lambda_permission.sns]
}
