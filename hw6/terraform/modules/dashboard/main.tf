# One CloudWatch dashboard with the infrastructure view of the service:
# ECS CPU/memory and task counts always, plus ALB traffic, latency, and target
# health when the service runs behind the load balancer (Part III).

locals {
  ecs_dims = ["ClusterName", var.cluster_name, "ServiceName", var.service_name]
  alb_dims = ["LoadBalancer", var.alb_arn_suffix]
  tg_dims  = ["TargetGroup", var.target_group_arn_suffix, "LoadBalancer", var.alb_arn_suffix]
  has_alb  = var.alb_arn_suffix != null

  # Fields every metric widget shares
  common = { region = var.region, view = "timeSeries", stacked = false, period = 60 }

  ecs_widgets = [
    {
      type = "metric", x = 0, y = 0, width = 12, height = 6
      properties = merge(local.common, {
        title = "ECS CPU utilization (% of task CPU): avg / max / min across tasks"
        metrics = [
          concat(["AWS/ECS", "CPUUtilization"], local.ecs_dims, [{ stat = "Average", label = "Average" }]),
          concat(["AWS/ECS", "CPUUtilization"], local.ecs_dims, [{ stat = "Maximum", label = "Maximum" }]),
          concat(["AWS/ECS", "CPUUtilization"], local.ecs_dims, [{ stat = "Minimum", label = "Minimum" }]),
        ]
        yAxis = { left = { min = 0, max = 100 } }
        annotations = {
          horizontal = [
            for v in(var.cpu_target == null ? [] : [var.cpu_target]) : { label = "Scaling target", value = v }
          ]
        }
      })
    },
    {
      type = "metric", x = 12, y = 0, width = 12, height = 6
      properties = merge(local.common, {
        title = "ECS memory utilization (% of task memory)"
        metrics = [
          concat(["AWS/ECS", "MemoryUtilization"], local.ecs_dims, [{ stat = "Average", label = "Average" }]),
          concat(["AWS/ECS", "MemoryUtilization"], local.ecs_dims, [{ stat = "Maximum", label = "Maximum" }]),
        ]
        yAxis = { left = { min = 0, max = 100 } }
      })
    },
    {
      type = "metric", x = 0, y = 6, width = 12, height = 6
      properties = merge(local.common, {
        title = "Tasks: desired vs running vs pending (Container Insights)"
        metrics = [
          concat(["ECS/ContainerInsights", "DesiredTaskCount"], local.ecs_dims, [{ stat = "Maximum", label = "Desired" }]),
          concat(["ECS/ContainerInsights", "RunningTaskCount"], local.ecs_dims, [{ stat = "Maximum", label = "Running" }]),
          concat(["ECS/ContainerInsights", "PendingTaskCount"], local.ecs_dims, [{ stat = "Maximum", label = "Pending" }]),
        ]
        yAxis = { left = { min = 0 } }
      })
    },
  ]

  # Per-task CPU needs Container Insights with enhanced observability.
  # (A `for ... if` filter, because a conditional's two branches must share a type.)
  per_task_widgets = [for w in [
    {
      type = "metric", x = 12, y = 6, width = 12, height = 6
      properties = merge(local.common, {
        title = "CPU used per task (CPU units, out of ${var.task_cpu})"
        metrics = [[{
          expression = "SEARCH('{ECS/ContainerInsights,ClusterName,TaskDefinitionFamily,TaskId} MetricName=\"CpuUtilized\" ClusterName=\"${var.cluster_name}\"', 'Average', 60)"
          id         = "pertask"
        }]]
        yAxis = { left = { min = 0 } }
      })
    },
  ] : w if var.container_insights == "enhanced"]

  alb_widgets = [for w in [
    {
      type = "metric", x = 0, y = 12, width = 12, height = 6
      properties = merge(local.common, {
        title = "ALB requests per minute: total and per target"
        metrics = [
          concat(["AWS/ApplicationELB", "RequestCount"], local.alb_dims, [{ stat = "Sum", label = "Total" }]),
          concat(["AWS/ApplicationELB", "RequestCountPerTarget"], ["TargetGroup", var.target_group_arn_suffix], [{ stat = "Sum", label = "Per target", yAxis = "right" }]),
        ]
        yAxis = { left = { min = 0 }, right = { min = 0 } }
      })
    },
    {
      type = "metric", x = 12, y = 12, width = 12, height = 6
      properties = merge(local.common, {
        title = "ALB target response time (seconds): avg / p95 / p99"
        metrics = [
          concat(["AWS/ApplicationELB", "TargetResponseTime"], local.alb_dims, [{ stat = "Average", label = "Average" }]),
          concat(["AWS/ApplicationELB", "TargetResponseTime"], local.alb_dims, [{ stat = "p95", label = "p95" }]),
          concat(["AWS/ApplicationELB", "TargetResponseTime"], local.alb_dims, [{ stat = "p99", label = "p99" }]),
        ]
        yAxis = { left = { min = 0 } }
      })
    },
    {
      type = "metric", x = 0, y = 18, width = 12, height = 6
      properties = merge(local.common, {
        title = "Target group: healthy vs unhealthy targets"
        metrics = [
          concat(["AWS/ApplicationELB", "HealthyHostCount"], local.tg_dims, [{ stat = "Minimum", label = "Healthy (min)" }]),
          concat(["AWS/ApplicationELB", "UnHealthyHostCount"], local.tg_dims, [{ stat = "Maximum", label = "Unhealthy (max)" }]),
        ]
        yAxis = { left = { min = 0 } }
      })
    },
    {
      type = "metric", x = 12, y = 18, width = 12, height = 6
      properties = merge(local.common, {
        title = "5xx per minute: from the ALB itself vs from targets"
        metrics = [
          concat(["AWS/ApplicationELB", "HTTPCode_ELB_5XX_Count"], local.alb_dims, [{ stat = "Sum", label = "ELB 5xx (no healthy target, timeouts, resets)" }]),
          concat(["AWS/ApplicationELB", "HTTPCode_Target_5XX_Count"], local.alb_dims, [{ stat = "Sum", label = "Target 5xx (returned by the app)" }]),
        ]
        yAxis = { left = { min = 0 } }
      })
    },
  ] : w if local.has_alb]
}

resource "aws_cloudwatch_dashboard" "this" {
  dashboard_name = var.service_name
  dashboard_body = jsonencode({
    start          = "-PT30M"
    periodOverride = "inherit"
    widgets        = concat(local.ecs_widgets, local.per_task_widgets, local.alb_widgets)
  })
}
