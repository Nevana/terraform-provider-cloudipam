---
page_title: "Upgrading"
---

# Upgrading

## prefix_length is a number

`prefix_length` on `cloudipam_stage` and `cloudipam_subnetwork` was a string and is now a number. Write
`prefix_length = 24` (a quoted `"24"` still converts). State written by an older version is upgraded automatically on
the next run (schema version 1); no `terraform state` commands are needed.

## Behaviour changes

- `cidr` changes are applied in place instead of replacing the resource (and, through the parent ids, its whole
  subtree).
- Removing `description`, `display_name`, `labels`, `region` or `cloud_ref` from the configuration now clears the value on
  the server; before, the old value stayed and the plan was empty. Check plans after upgrading: an object that has
  labels set outside Terraform will plan to clear them unless you add them to the configuration.
- `cidr` together with `prefix_length` is reported by `terraform validate` instead of during apply.
- A configured `prefix_length` on an imported object that matches its `cidr` no longer causes a replacement.
