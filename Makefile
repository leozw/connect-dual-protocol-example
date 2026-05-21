# Makefile — single source of truth for local dev and CI tasks.
#
# Pinned tool versions: keep these in sync with go.mod, buf.gen.yaml plugins,
# and .github/workflows/ci.yaml.
PROTOC_GEN_GO_VERSION         := v1.36.11
PROTOC_GEN_CONNECT_GO_VERSION := v1.19.2
GOLANGCI_LINT_VERSION         := v2.12.2

# `go install` drops binaries into $GOPATH/bin. We prepend it to PATH so
# `buf generate` (and golangci-lint) finds them even if the user's shell
# PATH doesn't include $GOPATH/bin.
GOBIN := $(shell go env GOPATH)/bin
export PATH := $(GOBIN):$(PATH)

.PHONY: help tools deps gen lint test run-server run-client demo tidy

help: ## Show this help.
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-12s\033[0m %s\n", $$1, $$2}'

tools: ## Install pinned code generators and the linter.
	go install google.golang.org/protobuf/cmd/protoc-gen-go@$(PROTOC_GEN_GO_VERSION)
	go install connectrpc.com/connect/cmd/protoc-gen-connect-go@$(PROTOC_GEN_CONNECT_GO_VERSION)
	go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)

deps: ## Refresh BSR dependency digests in buf.lock.
	buf dep update

gen: tools ## Regenerate Go code from .proto files.
	buf generate

lint: ## Lint Go (golangci-lint), proto (buf lint), and check API compatibility.
	golangci-lint run ./...
	buf lint
	buf breaking --against '.git#branch=main'

test: ## Run all tests with race detector and aggregate cross-package coverage.
	# -coverpkg lets the integration tests in cmd/server count toward the
	# coverage of internal/greeter (which they exercise via streaming).
	# We exclude ./gen/... — generated code isn't ours to measure.
	go test -race -coverpkg=./cmd/...,./internal/... -coverprofile=coverage.out ./...
	@echo
	@echo "Aggregate coverage (hand-written packages only):"
	@go tool cover -func=coverage.out | tail -1

run-server: ## Start the example server on :8080.
	go run ./cmd/server

run-client: ## Run the client. Pass args via ARGS, e.g. ARGS='connect greet --name=Leo --lang=pt-BR'.
	go run ./cmd/client $(ARGS)

demo: ## End-to-end demo proving all three protocols against one binary.
	./scripts/demo.sh

tidy: ## Tidy and verify the go module.
	go mod tidy
	go mod verify
