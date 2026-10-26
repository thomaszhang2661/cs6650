# Create (or ensure) an ECR repo exists
resource "aws_ecr_repository" "this" {
  name = var.repository_name

  # Let `terraform destroy` remove the repository even though it holds images
  force_delete = true
}
