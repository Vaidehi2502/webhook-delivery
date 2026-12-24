-- M1: tenants, API keys, and endpoints.
-- gen_random_uuid() is built in since Postgres 13.

CREATE TABLE tenants (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name       TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- API keys authenticate a tenant. The plaintext key is shown once at creation;
-- only its SHA-256 hash is stored. `prefix` is a non-secret lookup handle so
-- authentication is a single indexed row fetch followed by a constant-time
-- hash comparison. SHA-256 (not bcrypt) is deliberate: keys are high-entropy
-- random tokens, so a slow password hash buys nothing.
CREATE TABLE api_keys (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id    UUID NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    name         TEXT NOT NULL DEFAULT '',
    prefix       TEXT NOT NULL,
    key_hash     BYTEA NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_used_at TIMESTAMPTZ,
    revoked_at   TIMESTAMPTZ
);

CREATE UNIQUE INDEX api_keys_prefix_key ON api_keys (prefix);
CREATE UNIQUE INDEX api_keys_hash_key ON api_keys (key_hash);
CREATE INDEX api_keys_tenant_idx ON api_keys (tenant_id);

-- Endpoints are tenant-registered HTTP targets. `signing_secret` is used to
-- HMAC outgoing requests (M4); it is returned once at creation. At-rest
-- encryption of the secret is added in M4.
CREATE TABLE endpoints (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id      UUID NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    url            TEXT NOT NULL,
    description    TEXT NOT NULL DEFAULT '',
    signing_secret BYTEA NOT NULL,
    disabled       BOOLEAN NOT NULL DEFAULT FALSE,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX endpoints_tenant_idx ON endpoints (tenant_id);
