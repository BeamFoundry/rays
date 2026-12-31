SHELL := /usr/bin/env bash
.SHELLFLAGS := -eu -o pipefail -c
.DEFAULT_GOAL := help
.NOTPARALLEL:
unexport CDPATH

GO                  ?= go
GOLANGCI_LINT       ?= golangci-lint
GINKGO              ?= $(GO) run github.com/onsi/ginkgo/v2/ginkgo
GINKGO_FLAGS        ?= --race --covermode=atomic
GOVULNCHECK_VERSION ?= v1.11.0
GOVULNCHECK         ?= $(GO) run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION)
COVERPROFILE        ?= coverprofile.out
MAKE_CMD            := $(MAKE)

##@ General

.PHONY: help
help: ## Display this categorized help message
	@awk 'BEGIN {FS = ":.*## "; printf "\nUsage:\n  make \033[36m<target>\033[0m\n"} \
		/^[a-zA-Z0-9_-]+:.*## / { printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2 } \
		/^##@/ { printf "\n\033[1m%s\033[0m\n", substr($$0, 5) }' $(MAKEFILE_LIST)

.PHONY: all
all: check ## Run the full read-only verification suite (alias for check)

.PHONY: validate
validate: pre-commit vet mod-check lint ## Apply pre-commit fixes/formatting, then run vet, mod-check, lint, and silent test (skips redundant fmt-check/fix-check)
	@out=$$(mktemp); trap 'rm -f -- "$$out"' EXIT; \
	status=0; \
	$(MAKE_CMD) --no-print-directory test >"$$out" 2>&1 || status=$$?; \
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

.PHONY: mod-check
mod-check: ## Verify module checksums and go.mod/go.sum tidiness without modifying files
	GOWORK=off $(GO) mod verify
	GOWORK=off $(GO) mod tidy -diff

.PHONY: lint
lint: ## Run golangci-lint linters configured in .golangci.yml
	$(GOLANGCI_LINT) run ./...

.PHONY: test
test: ## Run Ginkgo test suites with race detector and exact 100% statement coverage
	@cov_dir=$$(dirname -- "$(COVERPROFILE)"); \
	cov_file=$$(basename -- "$(COVERPROFILE)"); \
	mkdir -p -- "$$cov_dir"; \
	abs_cov_dir=$$(CDPATH= cd -- "$$cov_dir" && pwd); \
	rm -f -- "$(COVERPROFILE)"; \
	$(GINKGO) run $(GINKGO_FLAGS) --output-dir="$$abs_cov_dir" --coverprofile="$$cov_file" ./...; \
	test -f "$(COVERPROFILE)" || { echo "Error: $(COVERPROFILE) was not generated" >&2; exit 1; }; \
	awk -f scripts/check-coverage.awk "$(COVERPROFILE)" >&2

.PHONY: build-check
build-check: ## Cross-compile (linux/darwin/windows, CGO_ENABLED=0), run no-CGO container tests, and compile benchmarks
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOWORK=off $(GO) build ./...
	GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 GOWORK=off $(GO) build ./...
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 GOWORK=off $(GO) build ./...
	CGO_ENABLED=0 GOWORK=off $(GO) test ./internal/container/...
	GOWORK=off $(GO) test -tags=benchmark -run='^$$' ./...

.PHONY: vulncheck
vulncheck: ## Scan for reachable vulnerabilities with govulncheck (requires network)
	GOWORK=off $(GOVULNCHECK) ./...

.PHONY: check
check: vet fmt-check fix-check mod-check lint test ## Run all offline read-only quality gates (CI / code-rejection suite)

##@ Release Preflight (Read-Only)

.PHONY: prerelease
prerelease: ## Preflight checks before cutting an RC on next (branch sync, go.mod drift, gates, build, vulncheck)
	@MAKE_BIN="$(MAKE_CMD)" GO="$(GO)" ./scripts/release-preflight.sh prerelease

.PHONY: release
release: ## Preflight checks before cutting a stable release on main (branch state, go.mod dev-version check, gates, build, vulncheck)
	@MAKE_BIN="$(MAKE_CMD)" GO="$(GO)" ./scripts/release-preflight.sh release

##@ Release Promotion (Mutating)

.PHONY: prepare-release
prepare-release: ## Create a branch from next rebased linearly onto main (RELEASE_BRANCH, DROP_NEXT_RELEASES=1, RUN_CHECKS=1)
	@MAKE_BIN="$(MAKE_CMD)" GO="$(GO)" ./scripts/prepare-release.sh

##@ Informative (Non-Gating)

.PHONY: benchmark
benchmark: ## Run opt-in Ginkgo/gmeasure benchmarks
	$(GINKGO) run -v --tags=benchmark --label-filter=benchmark ./...

.PHONY: coverage
coverage: ## Display per-function and total coverage report (regenerates if stale)
	@if [ ! -f "$(COVERPROFILE)" ] || [ -n "$$(find . -path './.git' -prune -o -path './docs' -prune -o -type f \( -name '*.go' -o -name 'go.mod' -o -name 'go.sum' \) -newer "$(COVERPROFILE)" -print -quit)" ]; then \
		echo "Generating fresh $(COVERPROFILE)..." >&2; \
		cov_dir=$$(dirname -- "$(COVERPROFILE)"); \
		cov_file=$$(basename -- "$(COVERPROFILE)"); \
		mkdir -p -- "$$cov_dir"; \
		abs_cov_dir=$$(CDPATH= cd -- "$$cov_dir" && pwd); \
		rm -f -- "$(COVERPROFILE)"; \
		$(GINKGO) run --output-dir="$$abs_cov_dir" --coverprofile="$$cov_file" ./...; \
	fi
	$(GO) tool cover -func="$(COVERPROFILE)"

.PHONY: deps-outdated
deps-outdated: ## List direct go.mod dependencies with newer versions available
	@GOWORK=off $(GO) list -m -u -f '{{if and (not .Main) (not .Indirect) .Update}}{{.Path}}: {{.Version}} -> {{.Update.Version}}{{end}}' all
