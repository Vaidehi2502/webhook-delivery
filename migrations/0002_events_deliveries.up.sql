-- M2: events and their per-endpoint deliveries.

CREATE TABLE events (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id       UUID NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    idempotency_key TEXT,
    event_type      TEXT NOT NULL,
    payload         JSONB NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Idempotent publish: a (tenant, key) pair maps to exactly one event. NULL keys
-- are distinct under a standard unique index, so key-less publishes always
-- create a new event.
CREATE UNIQUE INDEX events_tenant_idem_key ON events (tenant_id, idempotency_key);
CREATE INDEX events_tenant_idx ON events (tenant_id, created_at DESC);

-- A delivery is one attempt stream for (event, endpoint). The worker (M3)
-- drives it through pending -> in_flight -> succeeded|dead.
CREATE TABLE deliveries (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    event_id         UUID NOT NULL REFERENCES events (id) ON DELETE CASCADE,
    endpoint_id      UUID NOT NULL REFERENCES endpoints (id) ON DELETE CASCADE,
    status           TEXT NOT NULL DEFAULT 'pending'
                         CHECK (status IN ('pending', 'in_flight', 'succeeded', 'dead')),
    attempt_count    INT NOT NULL DEFAULT 0,
    next_attempt_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_status_code INT,
    last_error       TEXT,
    delivered_at     TIMESTAMPTZ,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Fan-out is idempotent: at most one delivery per (event, endpoint).
    UNIQUE (event_id, endpoint_id)
);

CREATE INDEX deliveries_event_idx ON deliveries (event_id);
CREATE INDEX deliveries_endpoint_idx ON deliveries (endpoint_id);

-- The worker's hot path: due, not-yet-terminal deliveries, oldest first.
CREATE INDEX deliveries_due_idx ON deliveries (next_attempt_at)
    WHERE status = 'pending';
