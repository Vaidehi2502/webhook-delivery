package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// doWithHeaders is like testEnv.do but allows extra headers (e.g. Idempotency-Key).
func (e *testEnv) doWithHeaders(t *testing.T, method, path, bearer string, body any, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var r *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		r = bytes.NewReader(b)
	} else {
		r = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, r)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rr := httptest.NewRecorder()
	e.handler.ServeHTTP(rr, req)
	return rr
}

func (e *testEnv) createEndpoint(t *testing.T, key, url string) string {
	t.Helper()
	rr := e.do(t, http.MethodPost, "/v1/endpoints", key, map[string]string{"url": url})
	if rr.Code != http.StatusCreated {
		t.Fatalf("create endpoint: status %d body %s", rr.Code, rr.Body.String())
	}
	return decode[struct {
		ID string `json:"id"`
	}](t, rr).ID
}

func TestPublishFanOut(t *testing.T) {
	env := newTestEnv(testAdminToken)
	_, key := env.bootstrap(t)
	env.createEndpoint(t, key, "https://a.example.com")
	env.createEndpoint(t, key, "https://b.example.com")

	rr := env.do(t, http.MethodPost, "/v1/events", key, map[string]any{
		"type":    "user.created",
		"payload": map[string]any{"id": 42},
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("publish: status %d body %s", rr.Code, rr.Body.String())
	}
	resp := decode[publishResponse](t, rr)
	if len(resp.Deliveries) != 2 {
		t.Fatalf("deliveries = %d, want 2", len(resp.Deliveries))
	}
	if resp.IdempotentReplay {
		t.Fatal("new publish should not be an idempotent replay")
	}
	for _, d := range resp.Deliveries {
		if d.Status != "pending" {
			t.Fatalf("delivery status = %q, want pending", d.Status)
		}
	}
}

func TestPublishNoEndpoints(t *testing.T) {
	env := newTestEnv(testAdminToken)
	_, key := env.bootstrap(t)

	rr := env.do(t, http.MethodPost, "/v1/events", key, map[string]any{
		"type":    "noop",
		"payload": map[string]any{"ok": true},
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("status %d body %s", rr.Code, rr.Body.String())
	}
	resp := decode[publishResponse](t, rr)
	if len(resp.Deliveries) != 0 {
		t.Fatalf("deliveries = %d, want 0", len(resp.Deliveries))
	}
}

func TestPublishDisabledEndpointExcluded(t *testing.T) {
	env := newTestEnv(testAdminToken)
	_, key := env.bootstrap(t)
	id := env.createEndpoint(t, key, "https://a.example.com")
	env.createEndpoint(t, key, "https://b.example.com")

	// Disable the first endpoint.
	rr := env.do(t, http.MethodPatch, "/v1/endpoints/"+id, key, map[string]any{"disabled": true})
	if rr.Code != http.StatusOK {
		t.Fatalf("disable: status %d", rr.Code)
	}

	rr = env.do(t, http.MethodPost, "/v1/events", key, map[string]any{
		"type":    "x",
		"payload": map[string]any{"a": 1},
	})
	resp := decode[publishResponse](t, rr)
	if len(resp.Deliveries) != 1 {
		t.Fatalf("deliveries = %d, want 1 (disabled endpoint excluded)", len(resp.Deliveries))
	}
}

func TestPublishIdempotency(t *testing.T) {
	env := newTestEnv(testAdminToken)
	_, key := env.bootstrap(t)
	env.createEndpoint(t, key, "https://a.example.com")

	body := map[string]any{"type": "order.paid", "payload": map[string]any{"n": 1}}
	hdr := map[string]string{"Idempotency-Key": "abc-123"}

	first := env.doWithHeaders(t, http.MethodPost, "/v1/events", key, body, hdr)
	if first.Code != http.StatusCreated {
		t.Fatalf("first publish: status %d", first.Code)
	}
	firstResp := decode[publishResponse](t, first)

	second := env.doWithHeaders(t, http.MethodPost, "/v1/events", key, body, hdr)
	if second.Code != http.StatusOK {
		t.Fatalf("replay: status %d, want 200", second.Code)
	}
	secondResp := decode[publishResponse](t, second)

	if !secondResp.IdempotentReplay {
		t.Fatal("replay should be flagged idempotent_replay")
	}
	if secondResp.Event.ID != firstResp.Event.ID {
		t.Fatalf("replay event id %q != original %q", secondResp.Event.ID, firstResp.Event.ID)
	}
	if len(secondResp.Deliveries) != len(firstResp.Deliveries) {
		t.Fatal("replay must not create additional deliveries")
	}
}

func TestPublishDifferentKeysDistinct(t *testing.T) {
	env := newTestEnv(testAdminToken)
	_, key := env.bootstrap(t)
	env.createEndpoint(t, key, "https://a.example.com")

	body := map[string]any{"type": "t", "payload": map[string]any{"x": 1}}
	r1 := decode[publishResponse](t, env.doWithHeaders(t, http.MethodPost, "/v1/events", key, body, map[string]string{"Idempotency-Key": "k1"}))
	r2 := decode[publishResponse](t, env.doWithHeaders(t, http.MethodPost, "/v1/events", key, body, map[string]string{"Idempotency-Key": "k2"}))
	if r1.Event.ID == r2.Event.ID {
		t.Fatal("different idempotency keys must produce distinct events")
	}
}

func TestPublishValidation(t *testing.T) {
	env := newTestEnv(testAdminToken)
	_, key := env.bootstrap(t)

	cases := []struct {
		name string
		body map[string]any
	}{
		{"missing type", map[string]any{"payload": map[string]any{"a": 1}}},
		{"blank type", map[string]any{"type": "  ", "payload": map[string]any{"a": 1}}},
		{"missing payload", map[string]any{"type": "t"}},
		{"null payload", map[string]any{"type": "t", "payload": nil}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rr := env.do(t, http.MethodPost, "/v1/events", key, c.body)
			if rr.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", rr.Code)
			}
		})
	}
}

func TestGetEventWithDeliveries(t *testing.T) {
	env := newTestEnv(testAdminToken)
	_, key := env.bootstrap(t)
	env.createEndpoint(t, key, "https://a.example.com")

	pub := decode[publishResponse](t, env.do(t, http.MethodPost, "/v1/events", key, map[string]any{
		"type": "t", "payload": map[string]any{"a": 1},
	}))

	rr := env.do(t, http.MethodGet, "/v1/events/"+pub.Event.ID, key, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("get event: status %d", rr.Code)
	}
	got := decode[struct {
		Event      struct{ ID string } `json:"event"`
		Deliveries []struct{}          `json:"deliveries"`
	}](t, rr)
	if got.Event.ID != pub.Event.ID {
		t.Fatalf("event id = %q, want %q", got.Event.ID, pub.Event.ID)
	}
	if len(got.Deliveries) != 1 {
		t.Fatalf("deliveries = %d, want 1", len(got.Deliveries))
	}
}

func TestGetEventTenantIsolation(t *testing.T) {
	env := newTestEnv(testAdminToken)
	_, keyA := env.bootstrap(t)
	_, keyB := env.bootstrap(t)

	pub := decode[publishResponse](t, env.do(t, http.MethodPost, "/v1/events", keyA, map[string]any{
		"type": "t", "payload": map[string]any{"a": 1},
	}))
	if rr := env.do(t, http.MethodGet, "/v1/events/"+pub.Event.ID, keyB, nil); rr.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant get event: status %d, want 404", rr.Code)
	}
}
