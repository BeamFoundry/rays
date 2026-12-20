SHELL := /usr/bin/env bash
.SHELLFLAGS := -eu -o pipefail -c
.DEFAULT_GOAL := help
.NOTPARALLEL:

GO            ?= go
GOLANGCI_LINT ?= golangci-lint
GINKGO        ?= ginkgo
COVERPROFILE  ?= coverprofile.out

##@ General

.PHONY: help
help: ## Display this categorized help message
	@awk 'BEGIN {FS = ":.*## "; printf "\nUsage:\n  make \033[36m<target>\033[0m\n"} \
		/^[a-zA-Z0-9_-]+:.*## / { printf "  \033[36m%-15s\033[0m %s\n", $$1, $$2 } \
		/^##@/ { printf "\n\033[1m%s\033[0m\n", substr($$0, 5) }' $(MAKEFILE_LIST)

.PHONY: all
all: check ## Run the full read-only verification suite (alias for check)

.PHONY: validate
validate: pre-commit vet lint ## Apply pre-commit fixes/formatting, then run all quality gates (silent tests on pass)
	@out=$$(mktemp); trap 'rm -f -- "$$out"' EXIT; \
	status=0; \
	$(MAKE) --no-print-directory test >"$$out" 2>&1 || status=$$?; \
	if [ "$$status" -ne 0 ]; then \
		cat -- "$$out"; \
		exit "$$status"; \
	fi

.PHONY: clean
clean: ## Remove generated test and coverage artifacts
	rm -f -- "$(COVERPROFILE)" coverage.txt

##@ Pre-commit (Mutating)

.PHONY: fix
fix: ## Apply Go automated fixes and modernizers (go fix)
	$(GO) fix ./...

.PHONY: fmt
fmt: ## Format Go files using .golangci.yml formatters (gofmt, gofumpt, goimports)
	$(GOLANGCI_LINT) fmt ./...

.PHONY: tidy
tidy: ## Tidy Go module dependencies (go.mod / go.sum)
	$(GO) mod tidy

.PHONY: pre-commit
pre-commit: fix fmt ## Run source-mutating pre-commit tasks in order (fix, then fmt)

##@ Quality Gates (Read-Only)

.PHONY: vet
vet: ## Run Go static analysis (go vet)
	$(GO) vet ./...

.PHONY: fmt-check
fmt-check: ## Verify formatting matches .golangci.yml without modifying files
	$(GOLANGCI_LINT) fmt --diff ./...

.PHONY: fix-check
fix-check: ## Verify no pending go fix rewrites exist without modifying files
	$(GO) fix -diff ./...

.PHONY: lint
lint: ## Run golangci-lint linters configured in .golangci.yml
	$(GOLANGCI_LINT) run ./...

.PHONY: test
test: ## Run Ginkgo test suites with coverage (requires 100% composite coverage)
	@out=$$(mktemp); trap 'rm -f -- "$$out"' EXIT; \
	status=0; \
	$(GINKGO) run --coverprofile="$(COVERPROFILE)" ./... 2>&1 | tee -- "$$out" || status=$$?; \
	if [ "$$status" -ne 0 ]; then \
		exit "$$status"; \
	fi; \
	cov=$$(awk '{ gsub(/\033\[[0-9;]*m/, "") } /^composite coverage: [0-9]+(\.[0-9]+)?% of statements$$/ { sub(/^composite coverage: /, ""); sub(/% of statements$$/, ""); cov = $$0 } END { print cov }' "$$out"); \
	case "$$cov" in \
		100|100.0) ;; \
		"") echo "Error: composite coverage line not found (required: 100.0%)" >&2; exit 1 ;; \
		*) echo "Error: composite coverage is $${cov}% (required: 100.0%)" >&2; exit 1 ;; \
	esac

.PHONY: check
check: vet fmt-check fix-check lint test ## Run all read-only quality gates (CI / code-rejection suite)

##@ Informative (Non-Gating)

.PHONY: benchmark
benchmark: ## Run opt-in Ginkgo/gmeasure benchmarks
	$(GINKGO) run -v --tags=benchmark --label-filter=benchmark ./...

.PHONY: coverage
coverage: ## Display per-function and total test coverage report
	@if [ ! -f "$(COVERPROFILE)" ]; then $(GINKGO) run --coverprofile="$(COVERPROFILE)" ./...; fi
	$(GO) tool cover -func="$(COVERPROFILE)"
