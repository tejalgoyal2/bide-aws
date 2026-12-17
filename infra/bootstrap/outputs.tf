# These become GitHub environment secrets (they carry the account ID, so they
# are kept out of the repository and masked in logs).
output "state_bucket" {
  value = aws_s3_bucket.state.bucket
}

output "deploy_role_arns" {
  value = { for e, r in aws_iam_role.deploy : e => r.arn }
}

output "plan_role_arn" {
  value = aws_iam_role.plan.arn
}
