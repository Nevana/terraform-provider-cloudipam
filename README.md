# terraform-provider-cloud-ipam

[![ci](https://github.com/Nevana/terraform-provider-cloud-ipam/actions/workflows/ci.yml/badge.svg)](https://github.com/Nevana/terraform-provider-cloud-ipam/actions/workflows/ci.yml)
[![license](https://img.shields.io/github/license/Nevana/terraform-provider-cloud-ipam)](LICENSE)

Terraform and OpenTofu provider for [cloud-ipam](https://github.com/Nevana/cloudIPAM).

```hcl
provider "cloudipam" {
  url   = "https://ipam.example.com" # or CLOUD_IPAM_URL
  token = var.ipam_token             # or CLOUD_IPAM_TOKEN, an ipam_t_… API token
}
```

## Resources

| Resource | API |
| --- | --- |
| `cloudipam_org` | `/v1/orgs` |
| `cloudipam_block` | `/v1/orgs/{id}/blocks` |
| `cloudipam_stage` | `/v1/blocks/{id}/stages` |
| `cloudipam_subnetwork` | `/v1/stages/{id}/subnetworks` |
| `cloudipam_secondary_range` | `/v1/subnetworks/{id}/secondary-ranges` |
| `cloudipam_hyperscaler` | `/v1/hyperscalers` (imported by slug) |
| `cloudipam_stage_type` | `/v1/stage-types` (imported by slug) |
| `cloudipam_subnet_type` | `/v1/subnet-types` (imported by slug) |
| `cloudipam_role` | `/v1/iam/roles` (custom roles; super admin) |
| `cloudipam_group` | `/v1/iam/groups` (manual members; super admin) |
| `cloudipam_service_account` | `/v1/iam/service-accounts` (super admin) |
| `cloudipam_service_account_token` | `/v1/iam/service-accounts/{id}/tokens` (secret in the sensitive `token`; super admin) |

Data sources: `cloudipam_org`, `cloudipam_block`, `cloudipam_stage`, `cloudipam_subnetwork`, `cloudipam_hyperscaler`,
`cloudipam_stage_type` and `cloudipam_subnet_type` read an existing object by `id` (or by `name` and its parent id; by `slug` for
catalog entries) and fail when none or several match. `cloudipam_next_available` (`block_id` or `stage_id`, `prefix_length`,
optional `candidate_count`; preview only, see below) and `cloudipam_lookup` (`q`; `matches` holds the deepest node of each match).

- Stages and subnetworks take `cidr` or `prefix_length` (not both). With `prefix_length` the server picks a
  free prefix and `cidr` holds it. `prefix_length` is a number; state written with the old string type is upgraded. Changing `cidr` updates the resource in place (the server refuses a change that would orphan a child); changing `prefix_length` to a different length replaces it, switching to the equal `cidr` does not.
- `cloudipam_next_available` is read on every plan. Once a resource takes the prefix it returns the next free one,
  so `cidr = data.cloudipam_next_available.x.cidr` changes on every run. Allocate with `prefix_length` instead.
- Every update and delete sends `If-Match` with the stored `revision`. A `412` fails with
  "changed outside Terraform, run a refresh".
- Every resource accepts `timeouts { create, update, delete }` (default 20 minutes each).
- Orgs, blocks and stages offer `recursive_delete` (off by default).
- Blocks follow the server's `protect_new_blocks` setting: set `deletion_protection = false` to destroy one.
- Import by id (`terraform import cloudipam_subnetwork.app <uuid>`), by name path (`acme/main/prod/app`; orgs by name) or, with
  Terraform 1.12+, by resource identity. `prefix_length` and `recursive_delete`
  are not stored by the server and stay empty after an import; a configured `prefix_length` that matches the imported
  `cidr` plans an in-place update, not a replacement.

Provider settings: `url`, `token`, `skip_validation` (by default the provider checks the url, the token and the server version when it is configured), `request_timeout` (seconds, default 30), `max_retries` (default 3; failed requests are retried with backoff and `Retry-After`), and for a server behind a private CA `ca_cert_file` / `ca_cert_pem`
(or `CLOUD_IPAM_CA_CERT`). `insecure = true` (or `CLOUD_IPAM_INSECURE=true`) turns certificate verification off,
which exposes the token to anyone on the path; it cannot be combined with a CA.
Requests send `User-Agent: terraform-provider-cloud-ipam/<version>` and retry network errors, `429`, `502`, `503`
and `504` (up to 4 attempts, backoff, `Retry-After` honoured). A `POST` is never repeated after `502`, `504` or a
dropped connection, because the server may have processed it.

See `examples/subnet` (it allocates with `prefix_length`, the safe pattern).

## Development

```sh
go test ./...                                   # unit tests
TF_ACC=1 CLOUD_IPAM_URL=… CLOUD_IPAM_TOKEN=… go test ./...   # against a running cloud-ipam
```

The registry pages in `docs/` are generated: run `go generate ./...` after changing a schema or an example under
`examples/` (CI fails when `docs/` is out of date).

Acceptance tests run in CI against a live cloud-ipam for every pull request, plus a nightly run against the newest release.

## Guides

Getting started and token creation, IAM permissions per resource, allocating with `prefix_length`, importing an existing
hierarchy, conflicts and deletion protection, and upgrading are in `templates/guides/` and published as registry guides
(generated into `docs/guides/`).

## Debugging

`TF_LOG_PROVIDER=debug` logs one line per HTTP request (method, path, status, duration, attempt). The token is never
logged and is masked if it would be.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) (`make check`, `make testacc`, `make docs`), the
[Code of Conduct](CODE_OF_CONDUCT.md), the [security policy](SECURITY.md) and the [changelog](CHANGELOG.md).

## Supported versions

| Component | Version | Status |
| --- | --- | --- |
| cloud-ipam server | 0.1.0 or newer (checked when the provider is configured) | acceptance tests run against 0.1.0-rc.1 |
| Terraform | 1.8.1 | unit and acceptance tests pass locally; the CI matrix is tracked in [#13](https://github.com/Nevana/terraform-provider-cloud-ipam/issues/13) |
| OpenTofu | 1.6.2 | unit tests pass locally (`TF_ACC_TERRAFORM_PATH=$(which tofu) TF_ACC_PROVIDER_NAMESPACE=hashicorp TF_ACC_PROVIDER_HOST=registry.opentofu.org go test ./...`) |

Other versions are untested until the matrix runs in CI.
