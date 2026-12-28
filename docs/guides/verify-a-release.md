---
page_title: "Verify a release"
description: |-
  Check that the provider you install was built by this repository.
---

# Verify a release

The provider handles API tokens, so check that what you install was built by the release workflow of
[this repository](https://github.com/Nevana/terraform-provider-cloudipam). Signatures and attestations exist since
0.1.0-alpha.2. In all commands, replace `<version>` with the version you install.

## The package on ghcr.io

This is the one that OpenTofu installs through `oci_mirror`. It is signed with
[cosign](https://docs.sigstore.dev/cosign/system_config/installation/), without a long-lived key:

```sh
cosign verify ghcr.io/nevana/terraform-provider-cloudipam:<version> \
  --certificate-identity-regexp '^https://github.com/Nevana/terraform-provider-cloudipam/.github/workflows/oci.yml@refs/(tags/[0-9]|heads/main$)' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

`tofu init` then writes the checksum of the package to `.terraform.lock.hcl`. Commit that file: later runs refuse a package
that differs.

## The archives on GitHub

Each archive of a [release](https://github.com/Nevana/terraform-provider-cloudipam/releases) has an attestation, which the
[GitHub CLI](https://cli.github.com) checks:

```sh
gh attestation verify terraform-provider-cloudipam_<version>_linux_amd64.zip \
  --repo Nevana/terraform-provider-cloudipam \
  --signer-workflow Nevana/terraform-provider-cloudipam/.github/workflows/release.yml
```

## The checksums

`SHA256SUMS` is signed with a GPG key. The public key is part of the release. Check the key itself first, then the
signature and the archives next to it:

```sh
gh attestation verify terraform-provider-cloudipam_<version>_release-key.asc \
  --repo Nevana/terraform-provider-cloudipam \
  --signer-workflow Nevana/terraform-provider-cloudipam/.github/workflows/release.yml
gpg --import terraform-provider-cloudipam_<version>_release-key.asc
gpg --verify terraform-provider-cloudipam_<version>_SHA256SUMS.sig terraform-provider-cloudipam_<version>_SHA256SUMS
sha256sum --check --ignore-missing terraform-provider-cloudipam_<version>_SHA256SUMS
```

The same key is [in the repository](https://github.com/Nevana/terraform-provider-cloudipam/blob/main/.github/release-key.asc).
Its fingerprint is `A508 B57F 4A39 0CB6 EA6E A41A 63BE C2F7 DBE3 CAE9`.

GPG warns that the key is not certified with a trusted signature. That is expected: the attestation and the fingerprint
show where the key comes from.

## If a check fails

Do not install the version. Report it through
[Security → Report a vulnerability](https://github.com/Nevana/terraform-provider-cloudipam/security/advisories/new).
