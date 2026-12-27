---
page_title: "Getting started"
description: |-
  Create an API token, configure the provider and allocate your first subnetwork.
---

# Getting started

This guide creates an org, a block, a stage and a subnetwork, and shows how to get an API token that can do just that.

## Create a token with the least access

Tokens act as the principal that created them. For automation, use a **service account**: it cannot sign in and has no
access until you grant it a role. Create one with a configuration of its own, which a super admin applies:

```terraform
terraform {
  required_providers {
    cloudipam = { source = "nevana/cloudipam", version = "0.1.0-alpha.2" }
  }
}

provider "cloudipam" {} # CLOUDIPAM_URL, and the token of a super admin in CLOUDIPAM_TOKEN

resource "cloudipam_service_account" "opentofu" {
  name = "sa-opentofu"
}

# It may create orgs and everything in them. Grant less where you can, for example roles/ipam.editor on one org.
resource "cloudipam_iam_member" "opentofu" {
  resource_kind = "root"
  role          = "roles/ipam.owner"
  member_type   = "serviceAccount"
  member_id     = cloudipam_service_account.opentofu.id
}

resource "cloudipam_service_account_token" "opentofu" {
  service_account_id = cloudipam_service_account.opentofu.id
  name               = "pipeline"
  expires_in_days    = 90
  renew_before_days  = 30

  lifecycle {
    create_before_destroy = true # the old token works until the new one exists
  }
}

output "token" {
  value     = cloudipam_service_account_token.opentofu.token
  sensitive = true
}
```

Read the token with `tofu output -raw token`, store it in your CI secret store and pass it to the pipeline as
`CLOUDIPAM_TOKEN`. The state of this configuration holds the token, so protect it.

An apply in the last 30 days before the token expires creates a new one. See
[Managing access with OpenTofu](iam-permissions#managing-access-with-opentofu) for a pipeline that does this on a
schedule.

## Configure the provider and create the tree

```terraform
terraform {
  required_providers {
    cloudipam = { source = "nevana/cloudipam", version = "0.1.0-alpha.2" }
  }
}

provider "cloudipam" {
  url   = "https://ipam.example.com" # or CLOUDIPAM_URL
  token = var.ipam_token             # or CLOUDIPAM_TOKEN
}

variable "ipam_token" {
  type      = string
  sensitive = true
}

resource "cloudipam_org" "acme" {
  name        = "acme"
  hyperscaler = "aws"
}

resource "cloudipam_block" "main" {
  org_id = cloudipam_org.acme.id
  name   = "main"
  cidr   = "10.0.0.0/8"
}

resource "cloudipam_stage" "prod" {
  block_id      = cloudipam_block.main.id
  stage_type    = "prod"
  prefix_length = 16
}

resource "cloudipam_subnetwork" "app" {
  stage_id      = cloudipam_stage.prod.id
  name          = "app"
  subnet_type   = "internal"
  prefix_length = 24
  region        = "eu-central-1"
}

output "app_cidr" {
  value = cloudipam_subnetwork.app.cidr
}
```

`prefix_length` asks the server for a free range; `cidr` then holds the result, so `cloudipam_subnetwork.app.cidr` can
feed the cloud resource (for example `cidr_block` of an `aws_subnet`) in the same plan.

## Next

- [IAM permissions](iam-permissions) per resource
- [Allocating with prefix_length](allocating-with-prefix-length)
- [Importing an existing hierarchy](importing-an-existing-hierarchy)
