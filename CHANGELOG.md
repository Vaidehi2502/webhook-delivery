# Changelog

All notable changes to this project are documented here. The project was built
milestone by milestone (M0–M7); each milestone is a single, self-contained
increment of the delivery pipeline.

## M7 — docs & polish

- Receiver-side [signature verification guide](docs/verifying-signatures.md)
  with validated Go, Node.js, and Python examples.
- `LICENSE` (MIT); `make lint` convenience target; `CHANGELOG`.
- README: signature-verification, API-spec, testing, and load-test sections.

## M6 — quality

- OpenAPI 3.0 specification covering every route, both bearer-auth schemes,
  schemas, and the error envelope (`api/openapi.yaml`).
- Integration tests against a real Postgres (build tag `integration`): SKIP
  LOCKED leasing, `ON CONFLICT` idempotency, fan-out, crash reclaim, single and
  bulk replay, tenant isolation, and signing-secret encryption at rest.
- k6 load tests for the publish and read hot paths (`loadtest/`).
- CI integration job on a Postgres + Redis service container; `make
  test-integration`, `make load`, `make load-read`.

## M5 — operations

- Tenant-scoped delivery inspection APIs: list (with `status`/`endpoint_id`
  filters and paging), get, replay a terminal delivery, bulk-replay the
  dead-letter queue.
- Prometheus metrics: attempt counter by outcome, per-attempt latency
  histogram, and queue-depth / DLQ gauges sampled from Postgres at scrape time.

## M4 — security

- HMAC-SHA256 request signing (Standard Webhooks `v1`) with a reference verifier
  that enforces a timestamp tolerance window (replay protection).
- SSRF-safe dialer that re-checks the resolved IP at connect time (closes DNS
  rebinding); registration-time rejection of literal internal-IP URLs.
- Endpoint signing secrets encrypted at rest with AES-256-GCM.

## M3 — delivery

- Worker binary: `SELECT … FOR UPDATE SKIP LOCKED` leasing, concurrent
  delivery, exponential backoff with full jitter, dead-letter queue at the
  attempt cap, and a reaper that reclaims deliveries stranded by a crashed
  worker (at-least-once).

## M2 — publish

- Idempotent publish API: event insert plus transactional fan-out to one
  pending delivery per enabled endpoint, in a single transaction; repeat
  publishes with the same `Idempotency-Key` return the original with no
  duplicate deliveries.

## M1 — management API

- Schema and migrations (tenants, API keys, endpoints); two-tier auth (static
  admin token and per-tenant API keys); SHA-256 hashed keys with a prefix
  lookup and constant-time compare; endpoint CRUD.

## M0 — scaffold

- Project layout, Docker Compose stack (Postgres + Redis), environment-based
  config, health/readiness/version endpoints, Makefile, and CI.
