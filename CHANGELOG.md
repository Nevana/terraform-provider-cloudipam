# Changelog

Notable changes per release, in the [HashiCorp format](https://developer.hashicorp.com/terraform/plugin/best-practices/versioning#changelog-specification).
The project follows [Semantic Versioning](https://semver.org/); until 1.0 a minor release may contain breaking changes,
which are listed under **BREAKING CHANGES** and described in the [upgrade guide](templates/guides/upgrading.md.tmpl).

## 0.1.0-alpha.1 (2026-12-22)

First public release, an alpha: anything may still change before 0.1.0.

BREAKING CHANGES:

* `prefix_length` is a number; states written with the string type upgrade automatically.

FEATURES:

* **New Resources:** `cloudipam_hyperscaler`, `cloudipam_stage_type`, `cloudipam_subnet_type`,
  `cloudipam_identity_provider` and `cloudipam_settings`.
* **New Data Sources:** `cloudipam_org`, `cloudipam_block`, `cloudipam_stage`, `cloudipam_subnetwork`,
  `cloudipam_hyperscaler`, `cloudipam_stage_type` and `cloudipam_subnet_type`.
* Releases are also published to `ghcr.io/nevana/terraform-provider-cloudipam` for OpenTofu's `oci_mirror`.
* Registry documentation, grouped by subcategory, and guides are generated into `docs/`.

ENHANCEMENTS:

* Plan-time validation of `cidr`, `prefix_length`, names, types and labels.
* Provider settings `request_timeout`, `max_retries` and `skip_validation`; the provider checks the server when it is
  configured.
* Resources accept `timeouts` blocks.
* Requests are logged with `tflog`; the token is masked.
* Release archives carry the license texts of the third-party code compiled into the provider.

BUG FIXES:

* `cidr` changes in place instead of replacing the resource and its subtree.
* Removing `description`, `display_name`, `labels`, `region` or `cloud_ref` clears the value on the server.
