# Changelog

Notable changes per release, in the [HashiCorp format](https://developer.hashicorp.com/terraform/plugin/best-practices/versioning#changelog-specification).
The project follows [Semantic Versioning](https://semver.org/); until 1.0 a minor release may contain breaking changes,
which are listed under **BREAKING CHANGES** and described in the [upgrade guide](templates/guides/upgrading.md.tmpl).

## Unreleased

ENHANCEMENTS:

* resource/cloudipam_settings: Add `reuse_delay_days`, `secondary_range_overlap` and `accepted_overlap_ranges`. They need
  cloudipam 0.1.0-alpha.6 or newer ([#44](https://github.com/Nevana/terraform-provider-cloudipam/issues/44)).
* resource/cloudipam_webhook: Add `digest` to email targets, for cloudipam 0.1.0-alpha.6 or newer. A digest that was
  turned on in the web UI is turned off unless you set `digest = true`
  ([#44](https://github.com/Nevana/terraform-provider-cloudipam/issues/44)).

## 0.1.0-alpha.2 (2026-12-28)

Roles, users and webhooks can now be managed as code. Upgrade soon if your token is not a super admin: objects deleted
elsewhere made every plan fail.

BREAKING CHANGES:

* The provider no longer follows redirects. An `http://` address that redirects to `https://` is refused with the address
  to use; before, creates were lost ([#21](https://github.com/Nevana/terraform-provider-cloudipam/issues/21)).

FEATURES:

* **New resource** `cloudipam_iam_member` grants a role on a node
  ([#26](https://github.com/Nevana/terraform-provider-cloudipam/issues/26)).
* **New resource** `cloudipam_user` manages users of an identity provider and invites local ones
  ([#35](https://github.com/Nevana/terraform-provider-cloudipam/issues/35)).
* **New resource** `cloudipam_webhook` manages Slack, Teams, JSON and email targets
  ([#34](https://github.com/Nevana/terraform-provider-cloudipam/issues/34)).
* **New data sources** `cloudipam_user`, `cloudipam_group`, `cloudipam_service_account` and `cloudipam_role`
  ([#27](https://github.com/Nevana/terraform-provider-cloudipam/issues/27)).
* **New data sources** `cloudipam_orgs`, `cloudipam_blocks`, `cloudipam_stages`, `cloudipam_subnetworks` and
  `cloudipam_secondary_ranges` list the children of a node, and `cloudipam_secondary_range` reads one
  ([#33](https://github.com/Nevana/terraform-provider-cloudipam/issues/33)).
* **New ephemeral resource** `cloudipam_service_account_token` creates a token for one run and keeps it out of the state
  ([#32](https://github.com/Nevana/terraform-provider-cloudipam/issues/32)).

ENHANCEMENTS:

* resource/cloudipam_group: Add `mappings` to groups of identity providers
  ([#29](https://github.com/Nevana/terraform-provider-cloudipam/issues/29)).
* resource/cloudipam_service_account_token: Add `renew_before_days` to replace a token before it expires
  ([#30](https://github.com/Nevana/terraform-provider-cloudipam/issues/30)).
* resource/cloudipam_settings: Add `invite_valid_hours` and `dashboard_default_layout`
  ([#17](https://github.com/Nevana/terraform-provider-cloudipam/issues/17)). An empty string clears optional settings such
  as `alertmanager_url` ([#31](https://github.com/Nevana/terraform-provider-cloudipam/issues/31)).
* resource/cloudipam_identity_provider: Support the kinds `okta`, `auth0`, `keycloak` and `gitlab`, and check `issuer` and
  `tenant_id` while planning ([#28](https://github.com/Nevana/terraform-provider-cloudipam/issues/28)).
* provider: Errors name the refused field, the conflicting nodes and the request id
  ([#20](https://github.com/Nevana/terraform-provider-cloudipam/issues/20)).
* provider: Waiting for a rate limit no longer uses up `max_retries`
  ([#36](https://github.com/Nevana/terraform-provider-cloudipam/issues/36)).
* provider: Warn when the token is sent over `http://` to another machine
  ([#21](https://github.com/Nevana/terraform-provider-cloudipam/issues/21)).
* Releases are signed: the package on `ghcr.io` with cosign, the archives with GitHub attestations. A guide shows how to
  check them ([#38](https://github.com/Nevana/terraform-provider-cloudipam/issues/38)).

BUG FIXES:

* Objects deleted outside OpenTofu are created again when the token is not a super admin; before, every plan failed
  ([#18](https://github.com/Nevana/terraform-provider-cloudipam/issues/18)).
* Other spellings of an IPv6 range or a domain are refused while planning instead of leaving a tainted object
  ([#19](https://github.com/Nevana/terraform-provider-cloudipam/issues/19)).
* A `prefix_length` that is not known yet is planned as a replacement
  ([#22](https://github.com/Nevana/terraform-provider-cloudipam/issues/22)).
* resource/cloudipam_settings: Settings that the server hides or does not know are no longer read as `0` or `false`
  ([#23](https://github.com/Nevana/terraform-provider-cloudipam/issues/23)).
* resource/cloudipam_service_account: Keep the account in the state when disabling it fails. All resources: explain what
  to do when the answer to a create is lost ([#24](https://github.com/Nevana/terraform-provider-cloudipam/issues/24)).
* Ids are checked and escaped before they become part of a request
  ([#25](https://github.com/Nevana/terraform-provider-cloudipam/issues/25)).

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
