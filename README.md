# Webhook Delivery Service

A multi-tenant backend service for reliable, signed, and SSRF-protected webhook
delivery.

It accepts events from tenants and delivers them to their registered HTTP
endpoints, handling the failure modes that make webhooks hard in production:
endpoints that time out, return errors, or go offline, and clients that retry
publish requests.

> **Status:** under active construction. This is milestone **M0** — project
> scaffold, local stack, and operational endpoints. See the
> [roadmap](#roadmap) for what lands next.

## Design at a glance

- **Durable queue in Postgres.** Delivery state is a table; workers lease due
  rows with `SELECT … FOR UPDATE SKIP LOCKED`, giving at-least-once semantics
  and safe horizontal scaling.
- **Two binaries.** `cmd/api` serves the REST API; `cmd/worker` delivers.
- **Redis** backs idempotency-key caching and per-tenant rate limiting — not the
  source of truth for delivery.
- **Retries** use exponential backoff with full jitter; exhausted deliveries
  move to a dead-letter queue for inspection and replay.
- **Signing**: every outgoing request carries an HMAC-SHA256 signature over a
  timestamp and the payload, so receivers can verify origin and reject replays.
- **SSRF defenses**: endpoint URLs are validated on registration and the
  resolved IP is re-checked at connect time, closing DNS-rebinding.

## Requirements

- Go 1.27+
- Docker + Docker Compose (for the local Postgres/Redis stack)

The Go toolchain on this machine lives in `~/go-sdk`. Either add it to `PATH`:

```sh
export PATH="$HOME/go-sdk/bin:$PATH"
```

or pass it per-command: `make build GO=~/go-sdk/bin/go`.

## Quick start

```sh
# Full stack (postgres, redis, api, worker) in Docker:
make up

# …or run the datastores in Docker and the binaries on the host:
make deps
make run-api        # serves on :8080
make run-worker     # in another shell
```

Check it's alive:

```sh
curl -s localhost:8080/healthz   # {"status":"ok"}
curl -s localhost:8080/readyz    # readiness incl. dependency checks
curl -s localhost:8080/version
```

## Development

```sh
make check   # go vet + go test -race (the CI gate)
make build   # build ./bin/api and ./bin/worker
make help    # list all targets
```

CI runs on every push and pull request (`.github/workflows/ci.yml`): gofmt
check, `go vet`, build, race tests, and golangci-lint.

## Layout

```
cmd/api/        HTTP server entrypoint
cmd/worker/     delivery worker entrypoint
internal/api/   router, middleware, handlers
internal/config config loading from env
internal/logging structured logger
migrations/     SQL migrations (golang-migrate format)
deploy/         Dockerfile + docker-compose stack
load/           k6 load tests
```

## Roadmap

- **M0 — scaffold** ✅ local stack, config, health endpoints, CI
- **M1** schema + migrations; tenant / API-key / endpoint CRUD; hashed-key auth
- **M2** publish API with idempotency; fan-out to deliveries
- **M3** worker: SKIP LOCKED leasing, delivery, backoff + jitter, DLQ
- **M4** HMAC signing + replay protection; SSRF dialer + rebinding recheck
- **M5** replay / DLQ APIs; Prometheus metrics
- **M6** OpenAPI spec; integration tests on real Postgres; k6 load tests
- **M7** docs, lint/vet/race in CI, polish
