.PHONY: tf-doctor tf-login tf-init tf-plan tf-apply tf-outputs tf-secrets tf-secret-get tf-secret-set tf-secrets-backup

# Terraform for infra/environments, run only through infra/bin/tf (state in GCS, secrets in Google Secret
# Manager, backed up to 1Password). Stacks are listed in infra/bin/tf-stacks.conf: staging, then production.
# Dave runs these; agents never do (infra/AGENTS.md).

## tf-doctor: Check this machine is ready to run Terraform here
tf-doctor:
	infra/bin/tf doctor

## tf-login: Sign in the Google profile Terraform uses (once per machine, or when Google expires it)
tf-login:
	infra/bin/tf login

## tf-init: Initialise every Terraform stack
tf-init:
	infra/bin/tf-stacks init

## tf-plan: Plan every Terraform stack and say which have changes (read-only)
tf-plan:
	infra/bin/tf-stacks plan

## tf-apply: Plan every stack, then apply each one with changes after you type yes
tf-apply:
	infra/bin/tf-stacks apply

## tf-plan-%: Plan one stack: make tf-plan-<stack>
tf-plan-%:
	infra/bin/tf-stacks plan $*

## tf-apply-%: Apply one stack: make tf-apply-<stack>
tf-apply-%:
	infra/bin/tf-stacks apply $*

## tf-outputs: Copy each stack's deploy values into Secret Manager (bossanova-<env>-tf-outputs) and 1Password
tf-outputs:
	infra/bin/tf workspace select bossanova-staging
	infra/bin/tf sync-outputs
	infra/bin/tf workspace select bossanova-production
	infra/bin/tf sync-outputs

## tf-secrets: List the Terraform secrets and their key names (never values)
tf-secrets:
	infra/bin/tf secret list

## tf-secret-get: Copy one secret value to the clipboard: make tf-secret-get SECRET=bossanova-tf-env KEY=VULTR_API_KEY
tf-secret-get:
	infra/bin/tf secret get "$(SECRET)" "$(KEY)"

## tf-secret-set: Change one secret value: make tf-secret-set SECRET=bossanova-tf-env KEY=VULTR_API_KEY
tf-secret-set:
	infra/bin/tf secret set "$(SECRET)" "$(KEY)"

## tf-secrets-backup: Copy every Terraform secret into the 1Password backup
tf-secrets-backup:
	infra/bin/tf secret backup
