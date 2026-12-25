# Load tests (k6)

[k6](https://k6.io) scripts that exercise the service's hot paths. They
bootstrap their own tenant, API key, and endpoints through the admin API, so all
you need is a running stack and an admin token.

| Script        | Path under test                                   | Measures                          |
| ------------- | ------------------------------------------------- | --------------------------------- |
| `publish.js`  | `POST /v1/events` (insert + fan-out, one txn)     | ingest throughput & tail latency  |
| `read.js`     | `GET /v1/deliveries`, `GET /v1/events/{id}`       | read throughput & tail latency    |
| `lib/bootstrap.js` | shared setup helper                          | tenant/key/endpoint provisioning  |

## Running

Start the stack with an admin token, then point k6 at it.

```bash
# 1. stack + migrations
make deps && make migrate
WDS_ADMIN_TOKEN=secret ./bin/api &      # or `make up` with the token in the env

# 2a. with k6 installed locally
k6 run -e ADMIN_TOKEN=secret loadtest/publish.js

# 2b. or via Docker (no local install; --network host reaches localhost)
docker run --rm --network host -v "$PWD/loadtest:/lt" \
  -e ADMIN_TOKEN=secret grafana/k6:latest run /lt/publish.js
```

`make load` / `make load-read` wrap the Docker form.

### Tunables (env)

| Var         | Default                  | Applies to   |
| ----------- | ------------------------ | ------------ |
| `BASE_URL`  | `http://localhost:8080`  | both         |
| `PEAK_RPS`  | `500`                    | `publish.js` |
| `DURATION`  | `30s`                    | both         |
| `ENDPOINTS` | `1` (publish), `3` used in runs below | bootstrap |
| `VUS`       | `50`                     | `read.js`    |
| `SEED`      | `200`                    | `read.js`    |
| `API_KEY`   | — (skip bootstrap)       | both         |

## Baseline results

Single-node dev box: one `api` process against Postgres 17 + Redis 7 in Docker,
default pool of 10 connections, 3 endpoints per event (so each publish writes one
event row plus three delivery rows in a single transaction). Numbers are
indicative of a laptop-class machine, not tuned production hardware.

| Target rate | Achieved     | p95        | p99        | Errors | Notes                                   |
| ----------- | ------------ | ---------- | ---------- | ------ | --------------------------------------- |
| 800 rps     | 800 rps      | ~4 ms      | ~8 ms      | 0%     | comfortable; lots of headroom           |
| 1,200 rps   | ~950 rps     | ~52 ms     | ~171 ms    | 0%     | approaching the knee                    |
| 4,000 rps   | ~1,440 rps   | ~5.3 s     | ~5.4 s     | 0%     | saturated: pool-bound, requests queue   |

**Takeaways.** A single node sustains roughly **1,000 events/sec** with a p99
in the low hundreds of milliseconds. The ceiling is the Postgres connection pool
(`MaxConns = 10`), not CPU: past saturation the service sheds no requests — they
queue and latency rises, but the error rate stays at 0%. Horizontal headroom
comes from raising the pool size and running more `api` replicas behind the same
database.
