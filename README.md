# Webhook Delivery Service

A multi-tenant backend service for reliable, signed, and SSRF-protected webhook
delivery.

It accepts events from tenants and delivers them to their registered HTTP
endpoints, handling the failure modes that make webhooks hard in production:
endpoints that time out, return errors, or go offline, and clients that retry
publish requests.

> **Status:** under active construction. Through milestone **M6** — the full
> delivery path (idempotent publish, a Postgres-backed queue, a concurrent
> worker with exponential backoff and a dead-letter queue), the security layer
> (HMAC-SHA256 signing with replay protection, an SSRF-safe dialer, signing
> secrets encrypted at rest), operations (delivery inspection + replay APIs and
> Prometheus metrics), and quality: an [OpenAPI spec](api/openapi.yaml),
> integration tests on real Postgres, and [k6 load tests](loadtest/). See the
> [roadmap](#roadmap) for what's next.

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
### Delivery (M3)

The `worker` binary drives delivery:

- **Leasing** — each poll claims a batch of due `pending` deliveries with a
  single `SELECT … FOR UPDATE SKIP LOCKED` CTE that flips them to `in_flight`
  and joins back the event payload and endpoint. Many workers can run at once
  without stepping on each other.
- **Attempts** — a `2xx` marks the delivery `succeeded`; anything else (or a
  transport error) increments the attempt count and either reschedules it with
  exponential backoff + full jitter, or moves it to `dead` at the attempt cap.
- **Crash safety** — a reaper returns `in_flight` deliveries that outlived the
  lease timeout to `pending`, so a worker that dies mid-attempt doesn't strand
  them. This is the at-least-once edge: receivers should dedupe on `Webhook-Id`.

Each request carries `Webhook-Id` (the event id), `Webhook-Timestamp`,
`X-Webhook-Event-Type`, `X-Webhook-Delivery-Id`, and the signature described
below. Consumers should verify the signature and dedupe on `Webhook-Id` — see
the **[signature verification guide](docs/verifying-signatures.md)** for
copy-paste receiver code in Go, Node.js, and Python.

Tunables (env): `WDS_WORKER_CONCURRENCY`, `WDS_WORKER_BATCH_SIZE`,
`WDS_WORKER_POLL_INTERVAL`, `WDS_MAX_ATTEMPTS`, `WDS_BACKOFF_BASE`,
`WDS_BACKOFF_CAP`, `WDS_DELIVERY_TIMEOUT`, `WDS_LEASE_TIMEOUT`.

### Security (M4)

- **Signed requests.** Every delivery carries a `Webhook-Signature: v1,<base64>`
  header — an HMAC-SHA256 over `{id}.{timestamp}.{body}`, following the
  [Standard Webhooks](https://www.standardwebhooks.com) scheme. Receivers
  recompute the MAC with their per-endpoint secret and compare in constant time.
  `delivery.Verify` is the reference verifier; it rejects a request whose
  `Webhook-Timestamp` is outside a tolerance window, so a captured delivery
  cannot be **replayed** later.
- **SSRF-safe dialing.** The worker dials through a transport whose `Control`
  hook inspects the *resolved* IP of every connection and refuses private,
  loopback, link-local (including the `169.254.169.254` metadata address),
  multicast, unspecified and other reserved ranges. Because the check runs at
  connect time on the actual IP, a hostname that resolved to a public address
  at registration but later resolves to `127.0.0.1` is still blocked — closing
  **DNS rebinding**. Registration also rejects endpoint URLs given as literal
  internal IPs for fast feedback. `WDS_ALLOW_PRIVATE_TARGETS=true` disables the
  dialer for local testing only and is refused as a practice in production.
- **Secrets encrypted at rest.** Endpoint signing secrets are sealed with
  AES-256-GCM (random nonce per value, authentication tag) before they touch
  Postgres, keyed by `WDS_SECRET_ENCRYPTION_KEY` (base64 32 bytes). The key is
  required in production; without it, development falls back to plaintext with a
  startup warning. The plaintext secret is returned only once, in the
  endpoint-creation response.
- **Hashed API keys.** Keys are stored only as SHA-256 hashes with a non-secret
  prefix index; authentication is an indexed prefix lookup plus a constant-time
  hash compare.

### Operations (M5)

Inspect and recover deliveries (tenant-scoped, API-key auth):

| Method & path | Purpose |
| --- | --- |
| `GET /v1/deliveries?status=&endpoint_id=&limit=&offset=` | List deliveries; `status=dead` inspects the dead-letter queue |
| `GET /v1/deliveries/{id}` | Fetch one delivery |
| `POST /v1/deliveries/{id}/replay` | Requeue a terminal (dead or succeeded) delivery for a fresh set of attempts |
| `POST /v1/deliveries/replay-dead?endpoint_id=` | Bulk-requeue all dead deliveries, optionally for one endpoint |

Replay resets the attempt count and clears the recorded error, so a delivery
that exhausted its retries (or one you want to re-send) re-enters the queue as
`pending`.

**Metrics.** Both binaries expose Prometheus metrics — the api at `GET /metrics`
on its HTTP port, the worker on `WDS_WORKER_METRICS_ADDR` (default `:9091`):

- `wds_delivery_attempts_total{outcome}` — counter of attempts by outcome
  (`succeeded`, `retry`, `dead`); populated by the worker.
- `wds_delivery_duration_seconds` — histogram of per-attempt latency.
- `wds_deliveries{status}` — gauge sampled from Postgres at scrape time;
  `status="pending"` is queue depth and `status="dead"` is the DLQ size.

### API specification (M6)

The complete REST API is described in [`api/openapi.yaml`](api/openapi.yaml)
(OpenAPI 3.0) — every route, the two bearer-auth schemes, request/response
schemas, and error envelopes. Render it with any OpenAPI viewer, e.g.:

```sh
docker run --rm -p 8088:8080 -e SWAGGER_JSON=/spec/openapi.yaml \
  -v "$PWD/api:/spec" swaggerapi/swagger-ui   # open http://localhost:8088
```

### Testing (M6)

Two tiers:

- **Unit tests** run everywhere with no dependencies (`make test` / `make check`),
  using in-memory fakes for the store.
- **Integration tests** (build tag `integration`) run the real SQL — `SKIP
  LOCKED` leasing, `ON CONFLICT` idempotency, the fan-out and replay CTEs, crash
  reclaim, tenant isolation, and secret encryption at rest — against a live
  Postgres. They skip cleanly when no database is reachable.

```sh
make test-integration    # starts Postgres, applies migrations, runs tagged tests
```

### Load tests (M6)

k6 scripts under [`loadtest/`](loadtest/) exercise the publish and read hot
paths and self-bootstrap a tenant through the admin API. On a single-node dev
box one `api` process sustains **~1,000 events/sec** (event insert + fan-out to
3 endpoints in one transaction) with a sub-10 ms p99 at 800 rps; past the
connection-pool ceiling (~1,400 rps) latency rises but the error rate stays at
0%. See [`loadtest/README.md`](loadtest/README.md) for the full numbers.

```sh
WDS_ADMIN_TOKEN=secret ./bin/api &
make load ADMIN_TOKEN=secret        # k6 publish test via Docker
```

## Development

```sh
make check   # go vet + go test -race (the CI gate)
make build   # build ./bin/api and ./bin/worker
make help    # list all targets
```

CI runs on every push and pull request (`.github/workflows/ci.yml`): gofmt
check, `go vet`, build, race tests, integration tests against a Postgres service
container, and golangci-lint.

## Layout

```
cmd/api/         HTTP server entrypoint
cmd/worker/      delivery worker entrypoint
internal/api/    router, middleware, auth, handlers
internal/auth/   API-key generation, hashing, verification
internal/store/  Postgres repositories (tenants, keys, endpoints, events, deliveries)
internal/delivery/ worker: leasing, dispatch, backoff, DLQ, HMAC signing
internal/safedial/ SSRF-safe HTTP transport (resolved-IP checks)
internal/secretbox/ AES-256-GCM encryption for secrets at rest
internal/metrics/ Prometheus metrics (counters, latency, queue-depth gauges)
internal/redisx/ Redis client
internal/model/  shared domain types
internal/config  config loading from env
internal/logging structured logger
migrations/      SQL migrations (golang-migrate format)
api/             OpenAPI 3.0 specification
deploy/          Dockerfile + docker-compose stack
loadtest/        k6 load tests (publish + read hot paths)
```

## Roadmap

- **M0 — scaffold** ✅ local stack, config, health endpoints, CI
- **M1 — management API** ✅ schema + migrations; tenant / API-key / endpoint CRUD; hashed-key auth
- **M2 — publish** ✅ idempotent publish API; transactional fan-out to the delivery queue
- **M3 — delivery** ✅ worker: SKIP LOCKED leasing, concurrent delivery, backoff + jitter, DLQ, crash reaper
- **M4 — security** ✅ HMAC-SHA256 signing + replay protection; SSRF-safe dialer with DNS-rebinding recheck; signing secrets AES-256-GCM encrypted at rest
- **M5 — operations** ✅ delivery inspection + dead-letter replay APIs; Prometheus metrics (attempt counters, latency histogram, queue-depth / DLQ gauges)
- **M6 — quality** ✅ OpenAPI 3.0 spec; integration tests on real Postgres (SKIP LOCKED, idempotency, replay, secrets at rest); k6 load tests with a CI Postgres service container
- **M7 — docs & polish** ✅ receiver signature-verification guide (Go/Node/Python); MIT license; CHANGELOG; `make lint`; README polish. Lint/vet/race run in CI across all jobs.

See [`CHANGELOG.md`](CHANGELOG.md) for a per-milestone summary.

## License

[MIT](LICENSE).
