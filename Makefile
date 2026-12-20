SHELL := /usr/bin/env bash
.SHELLFLAGS := -eu -o pipefail -c
.DEFAULT_GOAL := help
.NOTPARALLEL:

GO            ?= go
GOLANGCI_LINT ?= golangci-lint
GINKGO        ?= $(GO) run github.com/onsi/ginkgo/v2/ginkgo
GINKGO_FLAGS  ?= --race --covermode=atomic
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
validate: pre-commit vet lint ## Apply pre-commit fixes/formatting, then run vet, lint, and silent test (skips redundant fmt-check/fix-check)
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
test: ## Run Ginkgo test suites with race detector and exact 100% statement coverage
	@rm -f -- "$(COVERPROFILE)"
	$(GINKGO) run $(GINKGO_FLAGS) --coverprofile="$(COVERPROFILE)" ./...
	@test -f "$(COVERPROFILE)" || { echo "Error: $(COVERPROFILE) was not generated" >&2; exit 1; }
	@awk '\
		/^mode:/ || NF == 0 { next } \
		NF != 3 || $$2 !~ /^[0-9]+$$/ || $$3 !~ /^[0-9]+$$/ { \
			print "Error: malformed coverprofile line: " $$0; \
			bad = 1; exit 1 \
		} \
		{ stmts[$$1] = $$2 + 0; hits[$$1] += $$3 + 0 } \
		END { \
			if (bad) { exit 1 } \
			total = 0; covered = 0; uncovered = 0; \
			for (b in stmts) { \
				total += stmts[b]; \
				if (hits[b] > 0) { covered += stmts[b] } \
				else { uncovered += stmts[b]; miss[b] = stmts[b] } \
			} \
			if (total == 0) { \
				print "Error: coverprofile contains no statements (required: 100%)"; \
				exit 1 \
			} \
			if (uncovered > 0) { \
				printf "Error: statement coverage is %d/%d (%.4f%%) - %d uncovered statement(s) (required: 100%%):\n", \
					covered, total, (100.0 * covered / total), uncovered; \
				for (b in miss) { printf "  %s (%d stmts)\n", b, miss[b] } \
				exit 1 \
			} \
		}' "$(COVERPROFILE)" >&2

.PHONY: check
check: vet fmt-check fix-check lint test ## Run all read-only quality gates (CI / code-rejection suite)

##@ Informative (Non-Gating)

.PHONY: benchmark
benchmark: ## Run opt-in Ginkgo/gmeasure benchmarks
	$(GINKGO) run -v --tags=benchmark --label-filter=benchmark ./...

.PHONY: coverage
coverage: ## Display per-function and total coverage report (regenerates if stale)
	@if [ ! -f "$(COVERPROFILE)" ] || [ -n "$$(find . -path './.git' -prune -o -path './docs' -prune -o -type f \( -name '*.go' -o -name 'go.mod' -o -name 'go.sum' \) -newer "$(COVERPROFILE)" -print -quit)" ]; then \
		echo "Generating fresh $(COVERPROFILE)..." >&2; \
		rm -f -- "$(COVERPROFILE)"; \
		$(GINKGO) run --coverprofile="$(COVERPROFILE)" ./...; \
	fi
	$(GO) tool cover -func="$(COVERPROFILE)"
