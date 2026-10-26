# Let Application Auto Scaling own the ECS service's desired task count
resource "aws_appautoscaling_target" "this" {
  service_namespace  = "ecs"
  resource_id        = "service/${var.cluster_name}/${var.service_name}"
  scalable_dimension = "ecs:service:DesiredCount"
  min_capacity       = var.min_capacity
  max_capacity       = var.max_capacity
}

# Target tracking: add or remove tasks to hold the chosen metric near its target.
# Under the hood it creates two CloudWatch alarms: scale out after 3 one-minute
# datapoints above the target, scale in after 15 datapoints below ~90% of it.
#
#   cpu       ECSServiceAverageCPUUtilization, target in percent (assignment default)
#   requests  ALBRequestCountPerTarget, target in requests per target per minute
#   latency   ALB TargetResponseTime (Average), target in seconds
resource "aws_appautoscaling_policy" "this" {
  name               = "${var.service_name}-${var.scaling_metric}-target-tracking"
  policy_type        = "TargetTrackingScaling"
  service_namespace  = aws_appautoscaling_target.this.service_namespace
  resource_id        = aws_appautoscaling_target.this.resource_id
  scalable_dimension = aws_appautoscaling_target.this.scalable_dimension

  target_tracking_scaling_policy_configuration {
    target_value       = var.target_value
    scale_out_cooldown = var.scale_out_cooldown
    scale_in_cooldown  = var.scale_in_cooldown

    dynamic "predefined_metric_specification" {
      for_each = var.scaling_metric == "cpu" ? [1] : []
      content {
        predefined_metric_type = "ECSServiceAverageCPUUtilization"
      }
    }

    dynamic "predefined_metric_specification" {
      for_each = var.scaling_metric == "requests" ? [1] : []
      content {
        predefined_metric_type = "ALBRequestCountPerTarget"
        resource_label         = "${var.alb_arn_suffix}/${var.target_group_arn_suffix}"
      }
    }

    dynamic "customized_metric_specification" {
      for_each = var.scaling_metric == "latency" ? [1] : []
      content {
        namespace   = "AWS/ApplicationELB"
        metric_name = "TargetResponseTime"
        statistic   = "Average"
        dimensions {
          name  = "LoadBalancer"
          value = var.alb_arn_suffix
        }
        dimensions {
          name  = "TargetGroup"
          value = var.target_group_arn_suffix
        }
      }
    }
  }
}
