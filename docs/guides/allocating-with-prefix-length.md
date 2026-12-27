---
page_title: "Allocating with prefix_length"
description: |-
  Let the server pick a free range, and why the cloudipam_next_available data source is only a preview.
---

# Allocating with prefix_length

To get a free range, set `prefix_length` on a stage or subnetwork. The server picks the lowest free prefix of that length
when the object is created, and `cidr` holds the result from then on.

```terraform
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

# Safe: the server picks a free /24 once; cidr is stored and stays.
resource "cloudipam_subnetwork" "app" {
  stage_id      = cloudipam_stage.prod.id
  name          = "app"
  subnet_type   = "internal"
  prefix_length = 24
}

# Preview only: the answer changes as soon as a prefix is taken.
data "cloudipam_next_available" "preview" {
  stage_id      = cloudipam_stage.prod.id
  prefix_length = 24
}
```

## Why not `cloudipam_next_available`?

The `cloudipam_next_available` data source is read on **every plan** and answers with the next free prefix *at that
moment*. Once a resource has taken that prefix, the data source returns the next one, so
`cidr = data.cloudipam_next_available.x.cidr` changes on every run and the plan wants to move the resource. Use the data
source only to preview free space, for example in an `output`.

## Rules

- `cidr` and `prefix_length` are mutually exclusive; `tofu validate` reports both together.
- Changing `prefix_length` to a different length replaces the resource (a new range is allocated, so anything that uses
  the old `cidr` is replaced too). Switching from `prefix_length = 24` to the equal `cidr = "10.0.0.0/24"` is an
  in-place update.
- A `prefix_length` that comes from a resource which changes in the same run is not known while planning. The plan then
  shows a replacement, even if the length stays the same. Use a variable or a local value to avoid that.
- `prefix_length` is never returned by the server. After an import it stays empty, and a configured `prefix_length` that
  matches the imported `cidr` does not cause a replacement.
- Changing `cidr` updates the object in place; the server refuses a change that would orphan a child or overlap a
  sibling.
