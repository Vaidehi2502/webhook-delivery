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

# Built from source with the repo's Go toolchain (as CI does via goinstall):
# the published binaries lag the Go release and refuse to run against it.
GOLANGCI_VERSION ?= v2.16.0
.PHONY: lint
lint: ## Build & run golangci-lint from source (matches the CI lint job)
	$(GO) run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_VERSION) run ./...

.PHONY: check
check: vet test ## Vet then test (the CI gate)

# Integration tests run against a real Postgres (tag: integration). They start
# the stack, apply migrations, then run the tagged tests; they skip cleanly when
# no database is reachable.
WDS_TEST_DATABASE_URL ?= postgres://webhook:webhook@localhost:5432/webhook?sslmode=disable

.PHONY: test-integration
test-integration: deps migrate ## Run integration tests against a real Postgres
	WDS_TEST_DATABASE_URL="$(WDS_TEST_DATABASE_URL)" \
	  $(GO) test -tags integration -count=1 ./internal/store/...

.PHONY: up
up: ## Start the full local stack (postgres, redis, api, worker)
	$(COMPOSE) up --build

.PHONY: down
down: ## Stop the local stack and remove volumes
	$(COMPOSE) down -v

.PHONY: deps
deps: ## Start only postgres + redis (for local `make run-*`)
	$(COMPOSE) up -d postgres redis

# Migrations run via the golang-migrate Docker image against the compose network.
MIGRATE_DB ?= postgres://webhook:webhook@postgres:5432/webhook?sslmode=disable
MIGRATE = docker run --rm --network webhook-delivery_default \
  -v "$(CURDIR)/migrations:/migrations:ro" migrate/migrate:v4.17.1 \
  -path /migrations -database "$(MIGRATE_DB)"

.PHONY: migrate
migrate: ## Apply all up migrations (requires `make deps` running)
	$(MIGRATE) up

.PHONY: migrate-down
migrate-down: ## Roll back the last migration
	$(MIGRATE) down 1

.PHONY: migrate-create
migrate-create: ## Scaffold a migration: make migrate-create name=add_events
	$(MIGRATE) create -ext sql -dir /migrations -seq $(name)

# Load tests run k6 via Docker against a stack started with an admin token.
# Set ADMIN_TOKEN (and optionally BASE_URL, PEAK_RPS, DURATION, ...).
ADMIN_TOKEN ?=
K6 = docker run --rm --network host -v "$(CURDIR)/loadtest:/lt" \
  -e ADMIN_TOKEN="$(ADMIN_TOKEN)" -e BASE_URL -e PEAK_RPS -e DURATION \
  -e ENDPOINTS -e VUS -e SEED -e API_KEY grafana/k6:latest run

.PHONY: load
load: ## k6 publish load test (set ADMIN_TOKEN=...)
	$(K6) /lt/publish.js

.PHONY: load-read
load-read: ## k6 read load test (set ADMIN_TOKEN=...)
	$(K6) /lt/read.js
