# terraform-provider-cloud-ipam

[![ci](https://github.com/Nevana/terraform-provider-cloud-ipam/actions/workflows/ci.yml/badge.svg)](https://github.com/Nevana/terraform-provider-cloud-ipam/actions/workflows/ci.yml)
[![license](https://img.shields.io/github/license/Nevana/terraform-provider-cloud-ipam)](LICENSE)

OpenTofu and Terraform provider for [cloud-ipam](https://github.com/Nevana/cloudIPAM). It manages the address hierarchy
(orgs, blocks, stages, subnetworks), the catalog and IAM objects as code, and lets the server pick free ranges.

```hcl
provider "cloudipam" {
  url   = "https://ipam.example.com" # or CLOUD_IPAM_URL
  token = var.ipam_token             # or CLOUD_IPAM_TOKEN
}

resource "cloudipam_subnetwork" "app" {
  stage_id      = cloudipam_stage.prod.id
  name          = "app"
  subnet_type   = "internal"
  prefix_length = 24
}
```

It needs OpenTofu 1.6 or Terraform 1.8 or newer; CI tests the oldest and the newest version of both.

Resources, data sources, guides and supported versions are in [`docs/`](docs/index.md); the OpenTofu
and Terraform registries show them too once the first release is published. A complete working configuration is in [`examples/subnet`](examples/subnet/main.tf).

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md), the [Code of Conduct](CODE_OF_CONDUCT.md), the
[security policy](SECURITY.md) and the [changelog](CHANGELOG.md).
