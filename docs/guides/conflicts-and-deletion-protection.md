---
page_title: "Conflicts and deletion protection"
description: |-
  What happens when someone else changed an object, and why a destroy can be refused.
---

# Conflicts and deletion protection

## 412 conflicts

Every update and delete sends the object's `revision` as `If-Match`. If someone changed the object between OpenTofu's
read and the apply, the server answers `412` and the provider reports *changed outside OpenTofu/Terraform, run a refresh*. It
never overwrites the other change. Run `tofu apply -refresh-only`, look at the plan and apply again.

## Deletion protection

Blocks follow the server's `protect_new_blocks` setting: with protection on, `tofu destroy` is refused until you set
`deletion_protection = false` and apply. Orgs, blocks and stages that still have children are not deleted either, unless
you opt in with `recursive_delete = true` (it is off by default, and also needs the permissions to delete the children).
A catalog entry that is still in use cannot be deleted (`409 IN_USE`).

```terraform
resource "cloudipam_org" "acme" {
  name             = "acme"
  hyperscaler      = "aws"
  recursive_delete = false # the default: destroy fails while the org still has blocks
}

resource "cloudipam_block" "main" {
  org_id              = cloudipam_org.acme.id
  name                = "main"
  cidr                = "10.0.0.0/8"
  deletion_protection = true # destroy is refused until this is false and applied
}
```
