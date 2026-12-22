# Changelog

Notable changes per release, in the [HashiCorp format](https://developer.hashicorp.com/terraform/plugin/best-practices/versioning#changelog-specification).
The project follows [Semantic Versioning](https://semver.org/); until 1.0 a minor release may contain breaking changes,
which are listed under **BREAKING CHANGES** and described in the [upgrade guide](templates/guides/upgrading.md.tmpl).

## 0.1.0-alpha.1 (2026-12-22)

First public release, an alpha: anything may still change before 0.1.0.

FEATURES:

* **Resources** for the hierarchy (`cloudipam_org`, `cloudipam_block`, `cloudipam_stage`, `cloudipam_subnetwork`,
  `cloudipam_secondary_range`), the catalog (`cloudipam_hyperscaler`, `cloudipam_stage_type`, `cloudipam_subnet_type`),
  IAM (`cloudipam_role`, `cloudipam_group`, `cloudipam_service_account`, `cloudipam_service_account_token`,
  `cloudipam_identity_provider`) and `cloudipam_settings`.
* **Data sources** for the hierarchy and the catalog, plus `cloudipam_lookup` and `cloudipam_next_available`.
* The server picks a free range for a given `prefix_length`; `cidr` changes in place.
* Plan-time validation of `cidr`, `prefix_length`, names, types and labels.
* Provider settings `request_timeout`, `max_retries` and `skip_validation`; the provider checks the server when it is
  configured. Resources accept `timeouts` blocks.
* Requests are logged with `tflog`; the token is masked.
* Releases are published to `ghcr.io/nevana/terraform-provider-cloudipam`, for OpenTofu's `oci_mirror`, and as archives
  on GitHub.
* Release archives carry the license texts of the third-party code compiled into the provider.
