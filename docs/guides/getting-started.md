---
page_title: "Getting started"
description: |-
  Create an API token, configure the provider and allocate your first subnetwork.
---

# Getting started

This guide creates an org, a block, a stage and a subnetwork, and shows how to get an API token that can do just that.

## Create a token with the least access

Tokens act as the principal that created them. For automation use a **service account** (it cannot sign in and has no
access until you grant it a role). A super admin creates it, grants a role on the part of the tree it manages, and
creates a token:

```sh
# 1. the service account
curl -sS -X POST "$IPAM_URL/v1/iam/service-accounts" -H "Authorization: Bearer $ADMIN_TOKEN" \
  -H 'Content-Type: application/json' -d '{"name": "sa-opentofu"}'

# 2. a role on the org it manages (see "IAM permissions"); send the etag of the current policy
curl -sSi "$IPAM_URL/v1/iam/policy?resource_kind=org&resource_id=<org id>" -H "Authorization: Bearer $ADMIN_TOKEN"   # the ETag header
curl -sS -X PUT "$IPAM_URL/v1/iam/policy" -H "Authorization: Bearer $ADMIN_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"resource": {"kind": "org", "id": "<org id>"}, "etag": "<etag>", "bindings": [{"role": "roles/ipam.editor", "members": [{"type": "serviceAccount", "id": "<service account id>"}]}]}'

# 3. the token (shown once; it expires after 90 days by default)
curl -sS -X POST "$IPAM_URL/v1/iam/service-accounts/<service account id>/tokens" -H "Authorization: Bearer $ADMIN_TOKEN"
```

The request shapes are in the [cloudipam API reference](https://github.com/Nevana/cloudipam/blob/main/docs/reference/api.md). Store the `ipam_t_…` token
in your CI secret store and pass it as `CLOUDIPAM_TOKEN`. Rotate it before it expires.

## Configure the provider and create the tree

```terraform
terraform {
  required_providers {
    cloudipam = { source = "nevana/cloudipam", version = "0.1.0-alpha.1" }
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
