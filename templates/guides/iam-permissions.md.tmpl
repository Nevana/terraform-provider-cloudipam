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
| `cloudipam_iam_member` | `ipam.iam.getPolicy` and `ipam.iam.setPolicy` on the node | `roles/ipam.owner` on the node |
| `cloudipam_role`, `cloudipam_group`, `cloudipam_user`, `cloudipam_service_account`, `cloudipam_service_account_token`, `cloudipam_identity_provider` | IAM administration | super admin only |
| `cloudipam_settings`, `cloudipam_webhook` | settings administration | super admin only |
| data sources of the hierarchy and the catalog | `get` on the object (`cloudipam_lookup`: `get` on what it finds; lists: `get` on the parent) | `roles/ipam.viewer` |
| data sources `cloudipam_user`, `cloudipam_group` | `ipam.iam.setPolicy` on at least one node | `roles/ipam.owner` |
| data source `cloudipam_service_account` | IAM administration | super admin only |
| data source `cloudipam_role` | nothing | any |

A team that only allocates subnetworks in an existing stage needs `roles/ipam.allocator` on that stage and nothing else;
it reads the stage with the `cloudipam_stage` data source. For objects the token may not see, the server answers `403`
(a missing and a forbidden object look the same).

Built-in roles and custom roles (`roles/custom.<name>`, built from single permissions) are described in
[permissions and roles](https://github.com/Nevana/cloudipam/blob/main/docs/reference/permissions-and-roles.md).

## Managing access with OpenTofu

- `cloudipam_iam_member` grants a role on a node to a user, a group or a service account.
- `cloudipam_group` collects users. With `mappings`, the groups of your identity provider decide who belongs to it.
- `cloudipam_role`, `cloudipam_user` and `cloudipam_service_account` manage the other access objects.

`cloudipam_service_account_token` keeps the token secret in the OpenTofu state (sensitive), so protect the state. For a
token that is only needed during a run, use the ephemeral resource of the same name (OpenTofu 1.11), which stores
nothing.

### Renew tokens on a schedule

A token that expired or was revoked is removed from the state and created again by the next apply. Until then, whatever
uses it fails. To avoid the gap:

1. Set `renew_before_days` on the token, and `create_before_destroy` in its `lifecycle` block, as in
   [Getting started](getting-started).
1. Run `tofu apply` on a schedule that is shorter than `renew_before_days`, for example every week with
   `renew_before_days = 30`.
1. Write the token to the place its users read it from in the same configuration, for example with the resource for a
   secret of your secret store. Both then change in one apply.

With `create_before_destroy`, OpenTofu creates the new token, updates the secret and then revokes the old token.
