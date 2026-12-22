---
page_title: "Upgrading"
description: |-
  Changes between versions of the provider that need your attention.
---

# Upgrading

## prefix_length is a number

`prefix_length` on `cloudipam_stage` and `cloudipam_subnetwork` was a string and is now a number. Write
`prefix_length = 24` (a quoted `"24"` still converts). State written by an older version is upgraded automatically on
the next run (schema version 1); no `tofu state` commands are needed.

## Behaviour changes

- `cidr` changes are applied in place instead of replacing the resource (and, through the parent ids, its whole
  subtree).
- Removing `description`, `display_name`, `labels`, `region` or `cloud_ref` from the configuration now clears the value on
  the server; before, the old value stayed and the plan was empty. Check plans after upgrading: an object that has
  labels set outside OpenTofu will plan to clear them unless you add them to the configuration.
- `cidr` together with `prefix_length` is reported by `tofu validate` instead of during apply.
- A configured `prefix_length` on an imported object that matches its `cidr` no longer causes a replacement.
- The provider now contacts the server when it is configured (`/healthz` and `/v1/auth/me`) and fails with a clear
  message for a wrong `url`, a rejected token or a server older than 0.1.0. For plans without network access set
  `skip_validation = true` in the provider block.
