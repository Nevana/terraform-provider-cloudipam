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

## Stricter checks in 0.1.0-alpha.2

- `cidr` must be written in canonical form, for example `fd00:10::/48` instead of `FD00:0010::/48`, and
  `allowed_domains` in lower case. Other spellings used to fail during the apply; now the plan names the right one.
- Parent ids must be UUIDs. Import with an id or a name path; anything else is refused.
- The provider no longer follows redirects. Set `url` to the address that answers, usually the one with `https://`.
- `cloudipam_settings` needs a super admin token for reading too. With other tokens it used to report hidden settings
  as `0`.
- `max_retries` no longer limits how often a request is repeated after a `429`. The provider waits until the server
  accepts it, for at most 20 minutes or the time in the `timeouts` block.

## New attributes in 0.1.0-alpha.2

- `cloudipam_group` shows the mappings to groups of identity providers in `mappings`. Existing states load without
  changes, and mappings you made elsewhere stay until you add `mappings` to the configuration.
- `cloudipam_service_account_token` takes `renew_before_days`. Adding it does not replace the token.
- `cloudipam_iam_member` replaces grants made with `curl` or in the web UI. Import them, or declare them: a grant that
  exists already is adopted.

## New attributes after 0.1.0-alpha.2

- `cloudipam_webhook` takes `digest`. If you turned the digest of an email target on in the web UI, add `digest = true`;
  otherwise the next plan turns it off.
