# Webhook Delivery Service

A multi-tenant backend service for reliable, signed, and SSRF-protected webhook
delivery.

It accepts events from tenants and delivers them to their registered HTTP
endpoints, handling the failure modes that make webhooks hard in production:
endpoints that time out, return errors, or go offline, and clients that retry
publish requests.

> **Status:** under active construction. Through milestone **M2** — tenant,
> API-key, and endpoint management plus idempotent publish with fan-out to a
> Postgres-backed delivery queue. See the [roadmap](#roadmap) for what's next.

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
curl -s localhost:8080/readyz    # readiness incl. postgres + redis checks
curl -s localhost:8080/version
```

For host runs (`make run-api`), apply migrations first: `make deps && make migrate`.

## API (M1)

Two auth tiers:

- **Admin** — a static bearer token (`WDS_ADMIN_TOKEN`) for bootstrap:
  creating tenants and their API keys.
- **Tenant** — a per-tenant API key (`whsk_…`, shown once at creation) for
  managing that tenant's endpoints.

```sh
ADMIN=your-admin-token

# Create a tenant (admin).
curl -sX POST localhost:8080/v1/tenants \
  -H "Authorization: Bearer $ADMIN" -d '{"name":"acme"}'

# Mint an API key for it (admin). The "key" field is returned ONCE.
curl -sX POST localhost:8080/v1/tenants/<TENANT_ID>/api-keys \
  -H "Authorization: Bearer $ADMIN" -d '{"name":"default"}'

# Register an endpoint (tenant). "signing_secret" is returned ONCE.
curl -sX POST localhost:8080/v1/endpoints \
  -H "Authorization: Bearer whsk_..." \
  -d '{"url":"https://example.com/hook","description":"primary"}'

curl -s localhost:8080/v1/endpoints -H "Authorization: Bearer whsk_..."
```

| Method & path | Auth | Purpose |
|---|---|---|
| `POST /v1/tenants` | admin | create tenant |
| `POST /v1/tenants/{id}/api-keys` | admin | mint key (plaintext once) |
| `GET /v1/tenants/{id}/api-keys` | admin | list keys (no secrets) |
| `DELETE /v1/tenants/{id}/api-keys/{keyID}` | admin | revoke key |
| `POST /v1/endpoints` | tenant | register endpoint (secret once) |
| `GET /v1/endpoints` | tenant | list own endpoints |
| `GET /v1/endpoints/{id}` | tenant | fetch one |
| `PATCH /v1/endpoints/{id}` | tenant | update url/description/disabled |
| `DELETE /v1/endpoints/{id}` | tenant | delete |
| `POST /v1/events` | tenant | publish an event (fans out to endpoints) |
| `GET /v1/events/{id}` | tenant | fetch an event and its deliveries |

### Publishing (M2)

```sh
# Publish an event. It fans out to one delivery per enabled endpoint.
curl -sX POST localhost:8080/v1/events \
  -H "Authorization: Bearer whsk_..." \
  -H "Idempotency-Key: order-4821" \
  -d '{"type":"order.paid","payload":{"order_id":4821,"amount":"29.99"}}'
```

A new publish returns `201` with the event and its freshly-created `pending`
deliveries. Re-sending with the **same `Idempotency-Key`** returns `200` with
`"idempotent_replay": true` and the original event — no duplicate event, no
duplicate deliveries. Without the header every publish is a distinct event.
Delivery of these pending rows (retries, backoff, DLQ) arrives in M3.

API keys are stored only as SHA-256 hashes with a non-secret prefix index;
authentication is an indexed prefix lookup plus a constant-time hash compare.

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
cmd/api/         HTTP server entrypoint
cmd/worker/      delivery worker entrypoint
internal/api/    router, middleware, auth, handlers
internal/auth/   API-key generation, hashing, verification
internal/store/  Postgres repositories (tenants, keys, endpoints)
internal/redisx/ Redis client
internal/model/  shared domain types
internal/config  config loading from env
internal/logging structured logger
migrations/      SQL migrations (golang-migrate format)
deploy/          Dockerfile + docker-compose stack
load/            k6 load tests
```

## Roadmap

- **M0 — scaffold** ✅ local stack, config, health endpoints, CI
- **M1 — management API** ✅ schema + migrations; tenant / API-key / endpoint CRUD; hashed-key auth
- **M2 — publish** ✅ idempotent publish API; transactional fan-out to the delivery queue
- **M3** worker: SKIP LOCKED leasing, delivery, backoff + jitter, DLQ
- **M4** HMAC signing + replay protection; SSRF dialer + rebinding recheck
- **M5** replay / DLQ APIs; Prometheus metrics
- **M6** OpenAPI spec; integration tests on real Postgres; k6 load tests
- **M7** docs, lint/vet/race in CI, polish
