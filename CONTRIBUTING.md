# Contributing

Planned work lives in [GitHub issues](https://github.com/Nevana/terraform-provider-cloud-ipam/issues); pick one or open
a new one first for anything bigger than a fix.

## Set up

You need Go (see `go.mod`), a Terraform or OpenTofu binary (the test framework downloads one if none is installed) and
`golangci-lint`.

```sh
make check     # lint, govulncheck, unit tests, docs up to date
make testacc   # acceptance tests against a running cloud-ipam (TF_ACC=1, CLOUD_IPAM_URL, CLOUD_IPAM_TOKEN)
make docs      # regenerate docs/ after changing a schema, an example or a guide in templates/
```

Unit tests run against an in-memory fake server (`internal/provider/fake_test.go`). Anything that depends on how the
real server behaves also needs an acceptance test.

## Pull requests

- One logical change per pull request and per commit; use
  [Conventional Commits](https://www.conventionalcommits.org/) for commits and for the pull request title (`feat:`,
  `fix:`, `docs:`, `test:`, `ci:`; a `!` marks a breaking change, for example a schema change that needs a state upgrade).
- A schema change needs a state upgrader when existing states would no longer load, and a note in
  `templates/guides/upgrading.md.tmpl`.
- Run `make check` before pushing. CI runs the same checks.
- Open issues carry exactly one `priority:` label and their type; follow `AGENTS.md` when labelling.

By contributing you agree to follow the [Code of Conduct](CODE_OF_CONDUCT.md).
