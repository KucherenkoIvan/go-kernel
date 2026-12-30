# go-kernel development targets. `make help` lists them.

GOBIN := $(shell go env GOPATH)/bin

# Pinned dev tool that needs a pinned version (govulncheck). Installed per
# checkout into bin/tools via a stamp file; bumping the version reinstalls it.
# govulncheck needs Go 1.26+ to build; an older local Go must leave
# GOTOOLCHAIN at auto, or the install fails.
GOVULNCHECK_VERSION := v1.9.0

TOOLS := $(CURDIR)/bin/tools
GOVULNCHECK_STAMP := $(TOOLS)/.govulncheck-$(GOVULNCHECK_VERSION)

.PHONY: help test lint fmt vulncheck vulncheck-tools proto tools integration

help: ## list targets
	@grep -E '^[a-z-]+:.*##' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-14s %s\n", $$1, $$2}'

test: ## unit tests (integration tests self-skip)
	go test ./...
	cd archcheck && go test ./...

# internal/docpages checks that the page of each package can be read alone.
#
# archcheck is a module of its own, which ./... doesn't enter. It is held to its
# own rules.
lint: ## gofmt check + the packages' pages + go vet + golangci-lint + archcheck on itself + govulncheck
	@fmtout=$$(gofmt -l .); if [ -n "$$fmtout" ]; then echo "gofmt needed:"; echo "$$fmtout"; exit 1; fi
	go test ./internal/docpages
	go vet ./...
	$(GOBIN)/golangci-lint run ./...
	cd archcheck && go vet ./... && $(GOBIN)/golangci-lint run ./... && go run ./cmd/archcheck
	@$(MAKE) --no-print-directory vulncheck

fmt: ## format everything
	gofmt -w .

# govulncheck fetches the Go vulnerability database (vuln.go.dev) on every
# run, so lint needs the network; a scan takes seconds. It reports only
# vulnerabilities our code can reach, and fails on any reachable one.
vulncheck: $(GOVULNCHECK_STAMP) ## govulncheck: fail on a known vulnerability in reachable code (needs the network)
	@$(TOOLS)/govulncheck ./...
	@cd archcheck && $(TOOLS)/govulncheck ./...

# protoc-gen-go leaves an empty line between a .proto's comment on its package
# and the package clause, so that Go doesn't take it for the package's
# documentation. The last step removes the line.
proto: ## lint + regenerate contracts (buf)
	cd contracts && $(GOBIN)/buf lint && PATH="$(GOBIN):$$PATH" $(GOBIN)/buf generate
	find contracts/gen -name '*.pb.go' ! -name '*_grpc.pb.go' -exec perl -0pi -e 's|(\n// source: \S+\n\n(?://[^\n]*\n)+)\n(package )|$$1$$2|' {} +

tools: ## install dev tools into GOPATH/bin (buf, protoc plugins, golangci-lint); govulncheck is pinned per checkout
	go install github.com/bufbuild/buf/cmd/buf@latest
	go install google.golang.org/protobuf/cmd/protoc-gen-go@latest
	go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest
	go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest
	@$(MAKE) --no-print-directory vulncheck-tools

vulncheck-tools: $(GOVULNCHECK_STAMP) ## install the pinned govulncheck into bin/tools

$(GOVULNCHECK_STAMP):
	@mkdir -p $(TOOLS)
	GOBIN=$(TOOLS) go install golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION)
	touch $@

integration: ## full suite against real postgres/redpanda/redis (testcontainers; needs docker)
	INTEGRATION=1 go test ./... -count=1

# To iterate against your own long-running containers instead (faster than
# per-run testcontainers), set the env explicitly — it takes precedence:
#   TEST_POSTGRES_URL=... TEST_KAFKA_BROKERS=... TEST_REDIS_URL=... go test ./...
