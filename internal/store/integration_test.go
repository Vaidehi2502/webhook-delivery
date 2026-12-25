//go:build integration

// Integration tests exercise the real Postgres queries — SKIP LOCKED leasing,
// ON CONFLICT idempotency, the fan-out and replay CTEs, and secret encryption
// at rest — against a live database. They are gated behind the `integration`
// build tag so the default `go test ./...` stays hermetic.
//
// Run them with a database whose migrations are already applied:
//
//	WDS_TEST_DATABASE_URL=postgres://webhook:webhook@localhost:5432/webhook?sslmode=disable \
//	  go test -tags integration ./internal/store/...
//
// Or simply `make test-integration`, which starts Postgres, applies migrations,
// and sets the URL for you. When no database is reachable the tests skip.
package store

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/Vaidehi2502/webhook-delivery/internal/model"
	"github.com/Vaidehi2502/webhook-delivery/internal/secretbox"
)

const defaultTestDB = "postgres://webhook:webhook@localhost:5432/webhook?sslmode=disable"

// newTestStore connects to the test database and truncates all tables so each
// test starts from a clean slate. It skips the test when no database is
// reachable, so the suite is safe to run anywhere.
func newTestStore(t *testing.T) *Store {
	t.Helper()
	url := os.Getenv("WDS_TEST_DATABASE_URL")
	if url == "" {
		url = defaultTestDB
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	s, err := Connect(ctx, url)
	if err != nil {
		t.Skipf("integration: no database at %s: %v", url, err)
	}
	t.Cleanup(s.Close)

	// CASCADE clears deliveries/events/endpoints/api_keys via their FKs too, but
	// list them explicitly so a missing migration fails loudly.
	if _, err := s.pool.Exec(ctx,
		`TRUNCATE deliveries, events, endpoints, api_keys, tenants RESTART IDENTITY CASCADE`); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	return s
}

func ctxT(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// seedEndpoint creates a tenant-owned endpoint with a random signing secret.
func seedEndpoint(t *testing.T, ctx context.Context, s *Store, tenantID string, disabled bool) model.Endpoint {
	t.Helper()
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		t.Fatal(err)
	}
	ep, err := s.CreateEndpoint(ctx, tenantID, "https://example.com/hook", "seed", secret)
	if err != nil {
		t.Fatalf("create endpoint: %v", err)
	}
	if disabled {
		yes := true
		if _, err := s.UpdateEndpoint(ctx, tenantID, ep.ID, EndpointUpdate{Disabled: &yes}); err != nil {
			t.Fatalf("disable endpoint: %v", err)
		}
	}
	return ep
}

func seedTenant(t *testing.T, ctx context.Context, s *Store, name string) model.Tenant {
	t.Helper()
	tn, err := s.CreateTenant(ctx, name)
	if err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	return tn
}

func TestIntegration_PublishFanOutAndIdempotency(t *testing.T) {
	s := newTestStore(t)
	ctx := ctxT(t)

	tn := seedTenant(t, ctx, s, "acme")
	seedEndpoint(t, ctx, s, tn.ID, false)
	seedEndpoint(t, ctx, s, tn.ID, false)
	seedEndpoint(t, ctx, s, tn.ID, true) // disabled: must not receive a delivery

	payload := json.RawMessage(`{"hello":"world"}`)

	key := "idem-1"
	first, err := s.PublishEvent(ctx, tn.ID, &key, "user.created", payload)
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if !first.Created {
		t.Fatal("first publish should report Created=true")
	}
	if len(first.Deliveries) != 2 {
		t.Fatalf("fan-out: want 2 deliveries (enabled only), got %d", len(first.Deliveries))
	}

	// Replay with the same key: same event, no new deliveries.
	replay, err := s.PublishEvent(ctx, tn.ID, &key, "user.created", payload)
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if replay.Created {
		t.Fatal("idempotent replay should report Created=false")
	}
	if replay.Event.ID != first.Event.ID {
		t.Fatalf("replay returned a different event: %s vs %s", replay.Event.ID, first.Event.ID)
	}
	if len(replay.Deliveries) != 2 {
		t.Fatalf("replay should return the original 2 deliveries, got %d", len(replay.Deliveries))
	}

	// Key-less publishes always create distinct events.
	a, err := s.PublishEvent(ctx, tn.ID, nil, "ping", payload)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.PublishEvent(ctx, tn.ID, nil, "ping", payload)
	if err != nil {
		t.Fatal(err)
	}
	if a.Event.ID == b.Event.ID {
		t.Fatal("key-less publishes must create distinct events")
	}
}

func TestIntegration_LeaseAndTransitions(t *testing.T) {
	s := newTestStore(t)
	ctx := ctxT(t)

	tn := seedTenant(t, ctx, s, "acme")
	ep := seedEndpoint(t, ctx, s, tn.ID, false)
	if _, err := s.PublishEvent(ctx, tn.ID, nil, "e1", json.RawMessage(`{"n":1}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PublishEvent(ctx, tn.ID, nil, "e2", json.RawMessage(`{"n":2}`)); err != nil {
		t.Fatal(err)
	}

	// Two single-item leases must claim two *distinct* deliveries; a leased row
	// is in_flight and is never handed out twice.
	l1, err := s.LeaseDue(ctx, 1)
	if err != nil || len(l1) != 1 {
		t.Fatalf("lease 1: %v, n=%d", err, len(l1))
	}
	l2, err := s.LeaseDue(ctx, 1)
	if err != nil || len(l2) != 1 {
		t.Fatalf("lease 2: %v, n=%d", err, len(l2))
	}
	if l1[0].DeliveryID == l2[0].DeliveryID {
		t.Fatal("the same delivery was leased twice")
	}
	// Nothing left to lease.
	if l3, err := s.LeaseDue(ctx, 10); err != nil || len(l3) != 0 {
		t.Fatalf("expected no due deliveries, got %d (err %v)", len(l3), err)
	}
	// Leased rows carry the joined event + endpoint data.
	if l1[0].URL != ep.URL || len(l1[0].Payload) == 0 || l1[0].EventType == "" {
		t.Fatalf("leased delivery missing joined data: %+v", l1[0])
	}

	// Succeed one, dead-letter the other.
	code := 200
	if err := s.MarkSucceeded(ctx, l1[0].DeliveryID, 1, code); err != nil {
		t.Fatal(err)
	}
	dead := 500
	if err := s.MarkDead(ctx, l2[0].DeliveryID, 8, &dead, "giving up"); err != nil {
		t.Fatal(err)
	}

	got1, err := s.GetDelivery(ctx, tn.ID, l1[0].DeliveryID)
	if err != nil {
		t.Fatal(err)
	}
	if got1.Status != model.DeliverySucceeded || got1.DeliveredAt == nil {
		t.Fatalf("expected succeeded with delivered_at, got %+v", got1)
	}
	got2, err := s.GetDelivery(ctx, tn.ID, l2[0].DeliveryID)
	if err != nil {
		t.Fatal(err)
	}
	if got2.Status != model.DeliveryDead || got2.LastError == nil {
		t.Fatalf("expected dead with last_error, got %+v", got2)
	}
}

func TestIntegration_ReclaimExpired(t *testing.T) {
	s := newTestStore(t)
	ctx := ctxT(t)

	tn := seedTenant(t, ctx, s, "acme")
	seedEndpoint(t, ctx, s, tn.ID, false)
	if _, err := s.PublishEvent(ctx, tn.ID, nil, "e", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	leased, err := s.LeaseDue(ctx, 10)
	if err != nil || len(leased) != 1 {
		t.Fatalf("lease: %v n=%d", err, len(leased))
	}
	// Age the in_flight row past the lease timeout.
	if _, err := s.pool.Exec(ctx,
		`UPDATE deliveries SET updated_at = now() - interval '10 minutes' WHERE id = $1`,
		leased[0].DeliveryID); err != nil {
		t.Fatal(err)
	}

	n, err := s.ReclaimExpired(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("expected to reclaim 1, got %d", n)
	}
	got, err := s.GetDelivery(ctx, tn.ID, leased[0].DeliveryID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != model.DeliveryPending {
		t.Fatalf("reclaimed delivery should be pending, got %s", got.Status)
	}
	// A fresh in_flight lease must not be reclaimed.
	if _, err := s.LeaseDue(ctx, 10); err != nil {
		t.Fatal(err)
	}
	if n, err := s.ReclaimExpired(ctx, time.Minute); err != nil || n != 0 {
		t.Fatalf("fresh lease should not be reclaimed: n=%d err=%v", n, err)
	}
}

func TestIntegration_Replay(t *testing.T) {
	s := newTestStore(t)
	ctx := ctxT(t)

	tn := seedTenant(t, ctx, s, "acme")
	ep := seedEndpoint(t, ctx, s, tn.ID, false)
	if _, err := s.PublishEvent(ctx, tn.ID, nil, "e", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	leased, _ := s.LeaseDue(ctx, 10)
	dead := 500
	if err := s.MarkDead(ctx, leased[0].DeliveryID, 8, &dead, "boom"); err != nil {
		t.Fatal(err)
	}

	// Single replay resets a dead delivery.
	replayed, err := s.ReplayDelivery(ctx, tn.ID, leased[0].DeliveryID)
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if replayed.Status != model.DeliveryPending || replayed.AttemptCount != 0 || replayed.LastError != nil {
		t.Fatalf("replay should reset the delivery, got %+v", replayed)
	}

	// Replaying a pending delivery conflicts.
	if _, err := s.ReplayDelivery(ctx, tn.ID, leased[0].DeliveryID); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict replaying a pending delivery, got %v", err)
	}

	// Bulk replay of the dead-letter queue, scoped to an endpoint.
	again, _ := s.LeaseDue(ctx, 10)
	if err := s.MarkDead(ctx, again[0].DeliveryID, 8, &dead, "boom"); err != nil {
		t.Fatal(err)
	}
	n, err := s.ReplayDeadDeliveries(ctx, tn.ID, ep.ID)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("expected to replay 1 dead delivery, got %d", n)
	}
}

func TestIntegration_TenantIsolationAndFilters(t *testing.T) {
	s := newTestStore(t)
	ctx := ctxT(t)

	a := seedTenant(t, ctx, s, "a")
	b := seedTenant(t, ctx, s, "b")
	seedEndpoint(t, ctx, s, a.ID, false)
	seedEndpoint(t, ctx, s, b.ID, false)

	if _, err := s.PublishEvent(ctx, a.ID, nil, "ea", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PublishEvent(ctx, b.ID, nil, "eb", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}

	aList, err := s.ListDeliveries(ctx, a.ID, DeliveryFilter{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(aList) != 1 {
		t.Fatalf("tenant a should see only its 1 delivery, got %d", len(aList))
	}
	// Tenant a cannot fetch tenant b's delivery.
	bList, _ := s.ListDeliveries(ctx, b.ID, DeliveryFilter{Limit: 50})
	if _, err := s.GetDelivery(ctx, a.ID, bList[0].ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-tenant GetDelivery should be ErrNotFound, got %v", err)
	}

	// Status filter.
	pending, err := s.ListDeliveries(ctx, a.ID, DeliveryFilter{Status: "pending", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 {
		t.Fatalf("status=pending: want 1, got %d", len(pending))
	}
	deadOnly, err := s.ListDeliveries(ctx, a.ID, DeliveryFilter{Status: "dead", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(deadOnly) != 0 {
		t.Fatalf("status=dead: want 0, got %d", len(deadOnly))
	}
}

func TestIntegration_SigningSecretEncryptedAtRest(t *testing.T) {
	s := newTestStore(t)
	ctx := ctxT(t)

	// Install a real AES-256-GCM cipher, as production startup does.
	keyBytes := make([]byte, 32)
	if _, err := rand.Read(keyBytes); err != nil {
		t.Fatal(err)
	}
	cipher, err := secretbox.New(base64.StdEncoding.EncodeToString(keyBytes))
	if err != nil {
		t.Fatal(err)
	}
	s.UseSecretCipher(cipher)

	tn := seedTenant(t, ctx, s, "acme")
	plaintext := []byte("super-secret-signing-key-0123456")
	ep, err := s.CreateEndpoint(ctx, tn.ID, "https://example.com/hook", "", plaintext)
	if err != nil {
		t.Fatal(err)
	}

	// The raw column must not contain the plaintext.
	var stored []byte
	if err := s.pool.QueryRow(ctx,
		`SELECT signing_secret FROM endpoints WHERE id = $1`, ep.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if string(stored) == string(plaintext) {
		t.Fatal("signing secret is stored in plaintext")
	}
	if len(stored) <= len(plaintext) {
		t.Fatalf("ciphertext should be longer than plaintext (nonce+tag), got %d", len(stored))
	}

	// LeaseDue decrypts transparently for the worker.
	if _, err := s.PublishEvent(ctx, tn.ID, nil, "e", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	leased, err := s.LeaseDue(ctx, 1)
	if err != nil || len(leased) != 1 {
		t.Fatalf("lease: %v n=%d", err, len(leased))
	}
	if string(leased[0].SigningSecret) != string(plaintext) {
		t.Fatal("LeaseDue did not return the decrypted signing secret")
	}
}

func TestIntegration_APIKeyLifecycle(t *testing.T) {
	s := newTestStore(t)
	ctx := ctxT(t)

	tn := seedTenant(t, ctx, s, "acme")
	key, err := s.CreateAPIKey(ctx, tn.ID, "prod", "wds_abc123", []byte("hash-bytes"))
	if err != nil {
		t.Fatal(err)
	}

	got, err := s.GetAPIKeyByPrefix(ctx, "wds_abc123")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != key.ID || got.TenantID != tn.ID {
		t.Fatalf("prefix lookup returned the wrong key: %+v", got)
	}
	if got.Revoked() {
		t.Fatal("new key should not be revoked")
	}

	if err := s.TouchAPIKey(ctx, key.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeAPIKey(ctx, tn.ID, key.ID); err != nil {
		t.Fatal(err)
	}
	after, err := s.GetAPIKeyByPrefix(ctx, "wds_abc123")
	if err != nil {
		t.Fatal(err)
	}
	if !after.Revoked() {
		t.Fatal("key should be revoked")
	}
	if after.LastUsedAt == nil {
		t.Fatal("TouchAPIKey should set last_used_at")
	}

	// Revoking a key under the wrong tenant is a not-found.
	other := seedTenant(t, ctx, s, "other")
	if err := s.RevokeAPIKey(ctx, other.ID, key.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-tenant revoke should be ErrNotFound, got %v", err)
	}
}
