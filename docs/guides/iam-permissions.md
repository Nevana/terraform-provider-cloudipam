---
page_title: "IAM permissions"
description: |-
  The cloudipam permissions and built-in roles each resource needs.
---

# IAM permissions

Every operation the provider performs is checked against cloudipam IAM. Permissions are named
`ipam.<level>.<get|create|update|delete>` for the levels `orgs`, `blocks`, `stages`, `subnetworks` and `secondaryRanges`.
Creating an object needs `create` on its parent, changing or deleting it needs `update` or `delete` on the object, and
reading it needs `get`. Roles are inherited down the tree.

| Resource | Needs | Built-in role that covers it |
| --- | --- | --- |
| `cloudipam_org` | `ipam.orgs.create` at the root; `update`/`delete` on the org | `roles/ipam.owner` (delete orgs) |
| `cloudipam_block` | `ipam.blocks.*` | `roles/ipam.editor` on the org |
| `cloudipam_stage` | `ipam.stages.*` | `roles/ipam.editor` on the block |
| `cloudipam_subnetwork` | `ipam.subnetworks.*` | `roles/ipam.allocator` on the stage |
| `cloudipam_secondary_range` | `ipam.secondaryRanges.*` | `roles/ipam.allocator` on the subnetwork |
| `cloudipam_hyperscaler`, `cloudipam_stage_type`, `cloudipam_subnet_type` | catalog administration | super admin only |
| `cloudipam_role`, `cloudipam_group`, `cloudipam_service_account`, `cloudipam_service_account_token`, `cloudipam_identity_provider` | IAM administration | super admin only |
| `cloudipam_settings` | settings administration | super admin only |
| data sources | `get` on the object (`cloudipam_lookup`: `get` on what it finds) | `roles/ipam.viewer` |

A team that only allocates subnetworks in an existing stage needs `roles/ipam.allocator` on that stage and nothing else;
it reads the stage with the `cloudipam_stage` data source. For objects the token may not see, the server answers `403`
(a missing and a forbidden object look the same).

Built-in roles and custom roles (`roles/custom.<name>`, built from single permissions) are described in
[permissions and roles](https://github.com/Nevana/cloudipam/blob/main/docs/reference/permissions-and-roles.md).

## Managing access with OpenTofu

`cloudipam_role`, `cloudipam_group`, `cloudipam_service_account` and `cloudipam_service_account_token` manage the access
objects themselves and need a super admin token. The token secret is stored in the OpenTofu state (sensitive), so protect
the state and rotate the token before it expires; a token that expired or was revoked is removed from the state
and created again by the next apply. Role bindings are not managed by the provider yet: grant roles
in the web UI or with `PUT /v1/iam/policy`.
