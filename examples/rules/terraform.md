---
description: Structure of Terraform code and how to run Terraform
paths:
  - "**/*.tf"
  - "**/*.tfvars"
tools:
  - terraform
  - tofu
---

# Terraform

- Put variables into `variables.tf` and outputs into `outputs.tf`.
- Run `terraform fmt` and `terraform validate` before committing.
- Always run `terraform plan` and show the plan before `terraform apply`.
