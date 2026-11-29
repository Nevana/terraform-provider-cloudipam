.PHONY: help test testacc docs lint-docs lint vuln check

help: ## Show this list
	@grep -E '^[a-z]+:.*##' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "%-8s %s\n", $$1, $$2}'

test: ## Unit tests against the fake server (no cloud-ipam needed; Terraform is downloaded if missing; TF_ACC_TERRAFORM_PATH selects tofu or terraform)
	go test ./... -count=1 -coverprofile=cover.out

testacc: ## Acceptance tests; needs TF_ACC=1, CLOUD_IPAM_URL and CLOUD_IPAM_TOKEN of a running cloud-ipam
	TF_ACC=1 go test ./... -count=1 -timeout 20m

sweep: ## Delete acceptance-test orgs (name prefix tfacc-) left by aborted runs; needs CLOUD_IPAM_URL and CLOUD_IPAM_TOKEN
	go test ./internal/provider -run '^$$' -sweep=all -timeout 10m

docs: ## Regenerate docs/ from the schemas, examples/ and templates/
	go generate ./...

lint-docs: ## Format of the examples and style of the hand-written Markdown
	tofu fmt -check -recursive examples
	markdownlint-cli2 README.md CONTRIBUTING.md CHANGELOG.md SECURITY.md

lint: ## golangci-lint
	golangci-lint run ./...

vuln: ## Known vulnerabilities in the dependencies
	go tool govulncheck ./...

check: lint lint-docs vuln test ## Everything that does not need a server
	go vet ./...
	go generate ./... && git diff --exit-code -- docs
