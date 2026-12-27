<!-- markdownlint-disable MD013 MD033 MD041 -->
<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/hero-dark.png">
    <img src="assets/hero-light.png" width="400" alt="An AWS block managed by cloudipam. In the stage dev the new subnetwork checkout got the free range 10.20.10.0/24.">
  </picture>
</p>

<h1 align="center">OpenTofu provider for cloudipam</h1>

<p align="center">
  Allocate IP ranges in the same plan that creates your cloud network.
</p>

<p align="center">
  <a href="https://github.com/Nevana/terraform-provider-cloudipam/actions/workflows/ci.yml"><img src="https://github.com/Nevana/terraform-provider-cloudipam/actions/workflows/ci.yml/badge.svg" alt="CI status"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache--2.0-blue" alt="License: Apache 2.0"></a>
</p>

<p align="center">
  <a href="https://cloudipam.dev">Website</a> ·
  <a href="https://demo.cloudipam.dev">Live demo</a> ·
  <a href="docs/index.md">Documentation</a> ·
  <a href="examples">Examples</a> ·
  <a href="https://github.com/Nevana/cloudipam">cloudipam</a> ·
  <a href="https://github.com/Nevana/terraform-provider-cloudipam/issues/new/choose">Issues</a>
</p>
<!-- markdownlint-enable MD013 MD033 MD041 -->

This provider manages [cloudipam](https://github.com/Nevana/cloudipam), a self-hosted IP address manager, as code:
the address hierarchy (orgs, blocks, stages, subnetworks and secondary ranges), the catalog and the IAM objects. Give a
prefix length and the server picks a free range.

> [!NOTE]
> The current release, `0.1.0-alpha.1`, is an alpha: anything may still change before 0.1.0. OpenTofu only installs a
> pre-release when `version` names it exactly, as in the example below.

## Requirements

- [OpenTofu](https://opentofu.org/docs/intro/install/) 1.10 or newer; the provider itself also runs on 1.6, if you
  [build it from source](#build-from-source)
- A running cloudipam 0.1.0-alpha.1 or newer, and an API token for it
- [Go](https://go.dev/doc/install), only to build the provider (the version is in [`go.mod`](go.mod))

## Install

The provider is an OCI package on `ghcr.io`. Tell OpenTofu where to find it in the CLI configuration (`~/.tofurc`, on
Windows `%APPDATA%\tofu.rc`):

```hcl
provider_installation {
  oci_mirror {
    repository_template = "ghcr.io/nevana/terraform-provider-cloudipam"
    include             = ["registry.opentofu.org/nevana/cloudipam"]
  }
  direct {
    exclude = ["registry.opentofu.org/nevana/cloudipam"]
  }
}
```

`tofu init` then downloads it like any other provider. The [provider page](docs/index.md#installation) covers lock files
and your own registry.

## Using the provider

```hcl
terraform {
  required_providers {
    cloudipam = { source = "nevana/cloudipam", version = "0.1.0-alpha.1" }
  }
}

provider "cloudipam" {
  url = "https://ipam.example.com" # or CLOUDIPAM_URL; the token comes from CLOUDIPAM_TOKEN
}

data "cloudipam_org" "acme" {
  name = "acme"
}

data "cloudipam_block" "main" {
  org_id = data.cloudipam_org.acme.id
  name   = "main"
}

data "cloudipam_stage" "prod" {
  block_id = data.cloudipam_block.main.id
  name     = "prod"
}

# The server picks the lowest free /24 in the stage.
resource "cloudipam_subnetwork" "app" {
  stage_id      = data.cloudipam_stage.prod.id
  name          = "app"
  subnet_type   = "internal"
  prefix_length = 24
}

output "app_cidr" {
  value = cloudipam_subnetwork.app.cidr
}
```

Pass `cloudipam_subnetwork.app.cidr` to your cloud subnet, for example to `cidr_block` of an `aws_subnet`.
[`examples/subnet`](examples/subnet/main.tf) is a complete configuration that does this.

## Documentation

| Page | What you find |
| --- | --- |
| [Provider](docs/index.md) | Configuration, authentication, supported versions |
| [Getting started](docs/guides/getting-started.md) | A token with the least access and your first subnetwork |
| [Allocating with prefix_length](docs/guides/allocating-with-prefix-length.md) | How the server picks a range and when it changes |
| [Importing an existing hierarchy](docs/guides/importing-an-existing-hierarchy.md) | Adopt what is already in cloudipam |
| [IAM permissions](docs/guides/iam-permissions.md) | The role each resource needs |
| [Verify a release](docs/guides/verify-a-release.md) | Check that a download comes from this repository |
| [Resources](docs/resources) and [data sources](docs/data-sources) | Every argument and attribute, with examples |

## Build from source

1. Clone the repository and install the binary into `$(go env GOPATH)/bin`:

   ```sh
   git clone https://github.com/Nevana/terraform-provider-cloudipam.git
   cd terraform-provider-cloudipam
   go install
   ```

2. Point OpenTofu at it in the CLI configuration (`~/.tofurc`, on Windows `%APPDATA%\tofu.rc`). Use the absolute path
   that `go env GOPATH` prints, followed by `/bin`:

   ```hcl
   provider_installation {
     dev_overrides {
       "nevana/cloudipam" = "/home/you/go/bin"
     }
     direct {}
   }
   ```

3. Run `tofu plan` in your configuration. OpenTofu warns that the override is active. Skip `tofu init` when cloudipam
   is the only provider you use: it looks for a release.

## Developing the provider

```sh
make test   # unit tests against a fake server
make docs   # regenerate docs/ after changing a schema, an example or a template
make check  # everything that does not need a server
```

`make testacc` runs the acceptance tests against a real cloudipam. [CONTRIBUTING.md](CONTRIBUTING.md) has the details.

## Feedback

Found a bug, missing a feature or stuck?
[Open an issue](https://github.com/Nevana/terraform-provider-cloudipam/issues/new/choose). The project does not take
pull requests from outside; [CONTRIBUTING.md](CONTRIBUTING.md) explains how you can help. Please report vulnerabilities
privately, as described in [SECURITY.md](SECURITY.md). Changes per version are in the [changelog](CHANGELOG.md).

## License

[Apache License 2.0](LICENSE)
