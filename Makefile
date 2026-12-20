# lamplight-cli — local dev tasks. Mirrors the CI pipeline (.github/workflows/ci.yml)
# and the release ldflags (.github/workflows/release.yml).
#
# No cross-compile target on purpose: go-sqlite3 needs cgo, so a CGO_ENABLED=0
# Linux build compiles fine but cannot open the database. `make deploy` builds
# natively on the server instead.

BINARY  := lamplight
OUT_DIR := target
SERVER  ?= ben-admin
BIN     := $(OUT_DIR)/$(BINARY)

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.date=$(DATE)

.DEFAULT_GOAL := build

.PHONY: build deploy run install test cover vet lint check clean help

build: ## Build the binary into ./target/lamplight
	@mkdir -p $(OUT_DIR)
	go build -ldflags "$(LDFLAGS)" -o $(BIN) .
	@echo "built $(BIN) ($(VERSION))"

deploy: ## Build on $(SERVER) natively (cgo, needed by sqlite) and replace ~/.local/bin/lamplight there
	COPYFILE_DISABLE=1 tar czf - --exclude=./target --exclude=./.git --exclude='*.log' \
		--exclude='*.sqlite*' --exclude=coverage.out . | \
	ssh $(SERVER) "set -e; rm -rf ~/build/lamplight-cli; mkdir -p ~/build/lamplight-cli; \
		cd ~/build/lamplight-cli; tar xzf - 2>/dev/null; \
		CGO_ENABLED=1 go build -ldflags '$(LDFLAGS)' -o lamplight.new .; \
		mv lamplight.new ~/.local/bin/lamplight; ~/.local/bin/lamplight version"

run: build ## Build, then run with ARGS="..." (e.g. make run ARGS="lookup book dune --grab")
	./$(BIN) $(ARGS)

install: ## Install to $(GOBIN)/$$GOPATH/bin — opt-in, overwrites any existing 'lamplight' there
	go install -ldflags "$(LDFLAGS)" .

test: ## Run all tests with the race detector (same as CI)
	go test -race ./...

cover: ## Run tests and write coverage.out (gitignored)
	go test -race -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out | tail -1

vet: ## go vet
	go vet ./...

lint: ## golangci-lint (requires it installed locally)
	golangci-lint run ./...

check: build vet test lint ## Everything CI runs: build, vet, race tests, lint

clean: ## Remove build output and coverage
	rm -rf $(OUT_DIR) coverage.out

help: ## List targets
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  %-10s %s\n", $$1, $$2}'
