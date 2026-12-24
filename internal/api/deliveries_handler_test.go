package api

import (
	"net/http"
	"testing"

	"github.com/Vaidehi2502/webhook-delivery/internal/model"
)

// seedDelivery bootstraps a tenant+key, creates an endpoint, publishes an event
// and returns the tenant key plus the id of the single resulting delivery.
func seedDelivery(t *testing.T, env *testEnv) (key, deliveryID string) {
	t.Helper()
	_, key = env.bootstrap(t)

	rr := env.do(t, http.MethodPost, "/v1/endpoints", key, map[string]string{"url": "https://example.com/hook"})
	if rr.Code != http.StatusCreated {
		t.Fatalf("create endpoint: %d %s", rr.Code, rr.Body.String())
	}

	rr = env.do(t, http.MethodPost, "/v1/events", key, map[string]any{"type": "t", "payload": map[string]int{"x": 1}})
	if rr.Code != http.StatusCreated {
		t.Fatalf("publish: %d %s", rr.Code, rr.Body.String())
	}
	resp := decode[struct {
		Deliveries []model.Delivery `json:"deliveries"`
	}](t, rr)
	if len(resp.Deliveries) != 1 {
		t.Fatalf("want 1 delivery, got %d", len(resp.Deliveries))
	}
	return key, resp.Deliveries[0].ID
}

func TestListDeliveriesAndStatusFilter(t *testing.T) {
	env := newTestEnv(testAdminToken)
	key, delID := seedDelivery(t, env)

	// Default listing returns the pending delivery.
	rr := env.do(t, http.MethodGet, "/v1/deliveries", key, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("list: %d %s", rr.Code, rr.Body.String())
	}
	got := decode[struct {
		Deliveries []model.Delivery `json:"deliveries"`
		Limit      int              `json:"limit"`
	}](t, rr)
	if len(got.Deliveries) != 1 || got.Limit != defaultDeliveryLimit {
		t.Fatalf("unexpected listing: %+v", got)
	}

	// Filtering by a status with no rows returns an empty (non-null) array.
	rr = env.do(t, http.MethodGet, "/v1/deliveries?status=dead", key, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("list dead: %d", rr.Code)
	}
	if n := len(decode[struct {
		Deliveries []model.Delivery `json:"deliveries"`
	}](t, rr).Deliveries); n != 0 {
		t.Fatalf("want 0 dead, got %d", n)
	}

	// Move it to the DLQ; now status=dead returns it.
	env.store.setDeliveryStatus(delID, model.DeliveryDead)
	rr = env.do(t, http.MethodGet, "/v1/deliveries?status=dead", key, nil)
	if n := len(decode[struct {
		Deliveries []model.Delivery `json:"deliveries"`
	}](t, rr).Deliveries); n != 1 {
		t.Fatalf("want 1 dead, got %d", n)
	}
}

func TestListDeliveriesInvalidStatus(t *testing.T) {
	env := newTestEnv(testAdminToken)
	_, key := env.bootstrap(t)
	rr := env.do(t, http.MethodGet, "/v1/deliveries?status=bogus", key, nil)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rr.Code)
	}
}

func TestGetDeliveryTenantIsolation(t *testing.T) {
	env := newTestEnv(testAdminToken)
	key, delID := seedDelivery(t, env)

	if rr := env.do(t, http.MethodGet, "/v1/deliveries/"+delID, key, nil); rr.Code != http.StatusOK {
		t.Fatalf("own delivery: %d", rr.Code)
	}

	// A second tenant must not see it.
	env2 := &testEnv{store: env.store, handler: env.handler}
	_, otherKey := env2.bootstrap(t)
	if rr := env.do(t, http.MethodGet, "/v1/deliveries/"+delID, otherKey, nil); rr.Code != http.StatusNotFound {
		t.Fatalf("other tenant: status = %d, want 404", rr.Code)
	}
}

func TestReplayDelivery(t *testing.T) {
	env := newTestEnv(testAdminToken)
	key, delID := seedDelivery(t, env)

	// Pending delivery cannot be replayed.
	if rr := env.do(t, http.MethodPost, "/v1/deliveries/"+delID+"/replay", key, nil); rr.Code != http.StatusConflict {
		t.Fatalf("replay pending: status = %d, want 409", rr.Code)
	}

	// Dead-letter it, then replay succeeds and resets it to pending.
	env.store.setDeliveryStatus(delID, model.DeliveryDead)
	rr := env.do(t, http.MethodPost, "/v1/deliveries/"+delID+"/replay", key, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("replay dead: %d %s", rr.Code, rr.Body.String())
	}
	d := decode[model.Delivery](t, rr)
	if d.Status != model.DeliveryPending || d.AttemptCount != 0 {
		t.Fatalf("after replay: status=%s attempts=%d", d.Status, d.AttemptCount)
	}

	// Unknown delivery -> 404.
	if rr := env.do(t, http.MethodPost, "/v1/deliveries/nope/replay", key, nil); rr.Code != http.StatusNotFound {
		t.Fatalf("replay missing: status = %d, want 404", rr.Code)
	}
}

func TestReplayDeadDeliveriesBulk(t *testing.T) {
	env := newTestEnv(testAdminToken)
	key, delID := seedDelivery(t, env)
	env.store.setDeliveryStatus(delID, model.DeliveryDead)

	rr := env.do(t, http.MethodPost, "/v1/deliveries/replay-dead", key, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("replay-dead: %d %s", rr.Code, rr.Body.String())
	}
	got := decode[struct {
		Replayed int64 `json:"replayed"`
	}](t, rr)
	if got.Replayed != 1 {
		t.Fatalf("replayed = %d, want 1", got.Replayed)
	}
}
