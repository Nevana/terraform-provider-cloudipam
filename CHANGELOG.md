# Changelog

Notable changes per release. The project follows [Semantic Versioning](https://semver.org/); until 1.0 a minor release
may contain breaking changes, which are marked **breaking** and described in the
[upgrade guide](templates/guides/upgrading.md.tmpl).

## Unreleased

- **breaking:** `prefix_length` is a number; states written with the string type upgrade automatically.
- `cidr` changes in place instead of replacing the resource and its subtree.
- Removing `description`, `display_name`, `labels`, `region` or `cloud_ref` clears the value on the server.
- Plan-time validation of `cidr`, `prefix_length`, names, types and labels.
- New resources `cloudipam_hyperscaler`, `cloudipam_stage_type`, `cloudipam_subnet_type` and data sources for orgs,
  blocks, stages, subnetworks and the catalog entries.
- Provider settings `request_timeout`, `max_retries` and `skip_validation`; the provider checks the server when it is
  configured. Resources accept `timeouts` blocks. Requests are logged with `tflog` (the token is masked).
- Registry documentation and guides are generated into `docs/`.
