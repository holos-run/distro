# Makefile of the Holos distro, in the form of holos-run/holos. Run `make help`
# to list the targets.
#
# Tools follow the Go tools pattern: tools/tools.go imports each tool behind
# the `tools` build tag, so go.mod pins its version, and `make tools` installs
# it with `go install` into the directory `go env GOBIN` names, or
# `$(go env GOPATH)/bin` when GOBIN is unset. Put that directory on PATH.

GOBIN := $(or $(shell go env GOBIN),$(shell go env GOPATH)/bin)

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

.PHONY: tools
tools: go-deps ## Install tool dependencies.

.PHONY: go-deps
go-deps: hugo ## Install the tools pinned in tools/tools.go.

.PHONY: hugo
hugo: ## Install Hugo extended, at the version go.mod pins, into GOBIN.
	CGO_ENABLED=1 go install -tags extended github.com/gohugoio/hugo
	@$(GOBIN)/hugo version

.PHONY: site
site: ## Build the website into site/public.
	hack/site.sh build

.PHONY: site-serve
site-serve: ## Serve the website at http://localhost:1313/.
	hack/site.sh serve

.PHONY: help
help:  ## Display this help menu.
	@awk 'BEGIN {FS = ":.*##"; printf "\nUsage:\n  make \033[36m<target>\033[0m\n"} /^[a-zA-Z_0-9-]+:.*?##/ { printf "  \033[36m%-20s\033[0m %s\n", $$1, $$2 } /^##@/ { printf "\n\033[1m%s\033[0m\n", substr($$0, 5) } ' $(MAKEFILE_LIST)
