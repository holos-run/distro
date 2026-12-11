# Makefile of the Holos distro, in the form of holos-run/holos. Run `make help`
# to list the targets.
#
# Go tools, such as docsite, are tool lines in go.mod: `go tool <name>` runs
# one at the version go.mod pins, with nothing to install.

.PHONY: default
default: test

.PHONY: tidy
tidy: ## Tidy go module.
	go mod tidy

.PHONY: fmt
fmt: ## Format Go code.
	go fmt ./...

.PHONY: vet
vet: ## Vet Go code.
	go vet ./...

.PHONY: test
test: ## Run Go tests.
	go test ./...

.PHONY: generate
generate: ## Generate the vendored Substrate tree and the capability pages.
	go generate ./...

.PHONY: docs
docs: ## Check the docs against the holos.run docsite contract.
	go tool docsite check docs

.PHONY: help
help:  ## Display this help menu.
	@awk 'BEGIN {FS = ":.*##"; printf "\nUsage:\n  make \033[36m<target>\033[0m\n"} /^[a-zA-Z_0-9-]+:.*?##/ { printf "  \033[36m%-20s\033[0m %s\n", $$1, $$2 } /^##@/ { printf "\n\033[1m%s\033[0m\n", substr($$0, 5) } ' $(MAKEFILE_LIST)
