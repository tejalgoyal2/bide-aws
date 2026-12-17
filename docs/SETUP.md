# One-time setup

Everything after this deploys from GitHub Actions.

## 1. Sign in without creating access keys

```bash
aws login --region ca-central-1      # opens the browser; short-lived credentials only
aws sts get-caller-identity
```

## 2. Budgets before anything else

```bash
cd infra/bootstrap
cp terraform.example.tfvars terraform.tfvars    # gitignored: put the alert email in it
terraform init
terraform apply -target=aws_budgets_budget.zero_spend -target=aws_budgets_budget.credits
```

## 3. State bucket, GitHub OIDC provider, deploy roles

```bash
terraform apply
terraform output
```

The local `terraform.tfstate` holds the account ID and ARNs, so it is gitignored. Keep it off GitHub.

## 4. GitHub environments and secrets

There are two environments, `staging` and `prod`. `prod` requires a reviewer.

| Where | Secret | Value |
|---|---|---|
| staging | `AWS_ROLE_ARN` | `deploy_role_arns.staging` |
| prod | `AWS_ROLE_ARN` | `deploy_role_arns.prod` |
| prod | `ALERT_EMAIL` | where alarms go |
| repository | `TF_STATE_BUCKET` | `state_bucket` |
| repository | `PLAN_ROLE_ARN` | `plan_role_arn` |

The ARNs are stored as secrets, not variables, because they contain the account ID. Secrets are masked in public Actions logs.

After the first prod deploy, confirm the SNS email subscription from the link AWS sends.

## 5. Secret scanning

```bash
git config core.hooksPath .githooks   # gitleaks on every commit
```

CI also scans the full history on every push.
