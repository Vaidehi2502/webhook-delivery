# Webhook Delivery Service — developer tasks.
#
# Prefer `make help` to discover targets. The toolchain lives in ~/go-sdk on
# this machine; add it to PATH or set GO=~/go-sdk/bin/go.

GO ?= go
COMPOSE ?= docker compose -f deploy/docker-compose.yml

VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  := $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE    := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w \
  -X github.com/Vaidehi2502/webhook-delivery/internal/version.Version=$(VERSION) \
  -X github.com/Vaidehi2502/webhook-delivery/internal/version.Commit=$(COMMIT) \
  -X github.com/Vaidehi2502/webhook-delivery/internal/version.Date=$(DATE)

.DEFAULT_GOAL := help

.PHONY: help
help: ## Show this help
	@grep -hE '^[a-zA-Z0-9_-]+:.*?## ' $(MAKEFILE_LIST) | \
	  awk 'BEGIN{FS=":.*?## "}{printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2}'

.PHONY: tidy
tidy: ## Sync go.mod/go.sum
	$(GO) mod tidy

.PHONY: build
build: ## Build api and worker binaries into ./bin
	$(GO) build -ldflags "$(LDFLAGS)" -o bin/api ./cmd/api
	$(GO) build -ldflags "$(LDFLAGS)" -o bin/worker ./cmd/worker

.PHONY: run-api
run-api: ## Run the api server locally
	$(GO) run ./cmd/api

.PHONY: run-worker
run-worker: ## Run the delivery worker locally
	$(GO) run ./cmd/worker

.PHONY: test
test: ## Run unit tests with the race detector
	$(GO) test -race ./...

.PHONY: vet
vet: ## Run go vet
	$(GO) vet ./...

.PHONY: fmt
fmt: ## Format all Go files
	$(GO) fmt ./...

.PHONY: check
check: vet test ## Vet then test (the CI gate)

.PHONY: up
up: ## Start the full local stack (postgres, redis, api, worker)
	$(COMPOSE) up --build

.PHONY: down
down: ## Stop the local stack and remove volumes
	$(COMPOSE) down -v

.PHONY: deps
deps: ## Start only postgres + redis (for local `make run-*`)
	$(COMPOSE) up -d postgres redis
