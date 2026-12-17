# GitHub Actions deploys with short-lived credentials from OIDC: no AWS access
# key exists anywhere. Each GitHub environment gets its own role, and each
# role's trust policy accepts only tokens minted for that environment, so a
# staging job cannot become the prod role. Each role can also touch only
# resources named for its environment (bide-staging-* or bide-prod-*), so the
# boundary holds in IAM, not only in the workflow file.

resource "aws_iam_openid_connect_provider" "github" {
  url            = "https://token.actions.githubusercontent.com"
  client_id_list = ["sts.amazonaws.com"]
}

locals {
  envs = toset(["staging", "prod"])
}

data "aws_iam_policy_document" "trust" {
  for_each = merge(
    { for e in local.envs : e => "${var.github_sub_prefix}:environment:${e}" },
    { plan = "${var.github_sub_prefix}:pull_request" },
  )
  statement {
    actions = ["sts:AssumeRoleWithWebIdentity"]
    principals {
      type        = "Federated"
      identifiers = [aws_iam_openid_connect_provider.github.arn]
    }
    condition {
      test     = "StringEquals"
      variable = "token.actions.githubusercontent.com:aud"
      values   = ["sts.amazonaws.com"]
    }
    condition {
      test     = "StringEquals"
      variable = "token.actions.githubusercontent.com:sub"
      values   = [each.value]
    }
  }
}

resource "aws_iam_role" "deploy" {
  for_each             = local.envs
  name                 = "bide-deploy-${each.key}"
  assume_role_policy   = data.aws_iam_policy_document.trust[each.key].json
  max_session_duration = 3600
}

data "aws_iam_policy_document" "deploy" {
  for_each = local.envs

  statement {
    sid       = "Table"
    actions   = ["dynamodb:*"]
    resources = ["arn:${local.arn}:dynamodb:${var.region}:${local.account}:table/bide-${each.key}"]
  }
  statement {
    sid       = "Functions"
    actions   = ["lambda:*"]
    resources = ["arn:${local.arn}:lambda:${var.region}:${local.account}:function:bide-${each.key}-*"]
  }
  statement {
    sid = "FunctionRoles"
    actions = [
      "iam:CreateRole", "iam:DeleteRole", "iam:GetRole", "iam:UpdateRole", "iam:UpdateAssumeRolePolicy",
      "iam:TagRole", "iam:UntagRole", "iam:ListRoleTags",
      "iam:PutRolePolicy", "iam:GetRolePolicy", "iam:DeleteRolePolicy", "iam:ListRolePolicies",
      "iam:ListAttachedRolePolicies", "iam:ListInstanceProfilesForRole",
    ]
    resources = ["arn:${local.arn}:iam::${local.account}:role/bide-${each.key}-*"]
  }
  statement {
    sid       = "PassFunctionRoles"
    actions   = ["iam:PassRole"]
    resources = ["arn:${local.arn}:iam::${local.account}:role/bide-${each.key}-*"]
    condition {
      test     = "StringEquals"
      variable = "iam:PassedToService"
      values   = ["lambda.amazonaws.com", "scheduler.amazonaws.com"]
    }
  }
  statement {
    sid       = "Logs"
    actions   = ["logs:*"]
    resources = ["arn:${local.arn}:logs:${var.region}:${local.account}:log-group:/aws/lambda/bide-${each.key}-*"]
  }
  statement {
    sid       = "Schedules"
    actions   = ["scheduler:*"]
    resources = ["arn:${local.arn}:scheduler:${var.region}:${local.account}:schedule/default/bide-${each.key}-*"]
  }
  statement {
    sid       = "Alerts"
    actions   = ["sns:*"]
    resources = ["arn:${local.arn}:sns:${var.region}:${local.account}:bide-${each.key}-*"]
  }
  statement {
    sid = "Alarms"
    actions = [
      "cloudwatch:PutMetricAlarm", "cloudwatch:DeleteAlarms", "cloudwatch:DescribeAlarms",
      "cloudwatch:TagResource", "cloudwatch:UntagResource", "cloudwatch:ListTagsForResource",
    ]
    resources = ["arn:${local.arn}:cloudwatch:${var.region}:${local.account}:alarm:bide-${each.key}-*"]
  }
  statement {
    sid       = "Dashboard"
    actions   = ["cloudwatch:PutDashboard", "cloudwatch:GetDashboard", "cloudwatch:DeleteDashboards"]
    resources = ["arn:${local.arn}:cloudwatch::${local.account}:dashboard/bide-${each.key}"]
  }
  statement {
    sid       = "ReadOnlyLookups"
    actions   = ["logs:DescribeLogGroups", "cloudwatch:DescribeAlarms", "lambda:GetAccountSettings"]
    resources = ["*"]
  }
  statement {
    sid       = "StateList"
    actions   = ["s3:ListBucket"]
    resources = [aws_s3_bucket.state.arn]
    condition {
      test     = "StringLike"
      variable = "s3:prefix"
      values   = ["${each.key}/*"]
    }
  }
  statement {
    sid       = "StateObjects"
    actions   = ["s3:GetObject", "s3:PutObject", "s3:DeleteObject"]
    resources = ["${aws_s3_bucket.state.arn}/${each.key}/*"]
  }
}

resource "aws_iam_role_policy" "deploy" {
  for_each = local.envs
  name     = "deploy"
  role     = aws_iam_role.deploy[each.key].id
  policy   = data.aws_iam_policy_document.deploy[each.key].json
}

# Pull requests get a read-only role, for `terraform plan` only. Workflows from
# forks never receive an OIDC token, so only branches of this repo can use it.
resource "aws_iam_role" "plan" {
  name                 = "bide-plan"
  assume_role_policy   = data.aws_iam_policy_document.trust["plan"].json
  max_session_duration = 3600
}

resource "aws_iam_role_policy_attachment" "plan_readonly" {
  role       = aws_iam_role.plan.name
  policy_arn = "arn:${local.arn}:iam::aws:policy/ReadOnlyAccess"
}
