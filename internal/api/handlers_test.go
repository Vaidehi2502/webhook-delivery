package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

const testAdminToken = "admin-secret-token"

type testEnv struct {
	store   *fakeStore
	handler http.Handler
}

func newTestEnv(adminToken string) *testEnv {
	fs := newFakeStore()
	h := New(Deps{
		Log:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		Tenants:    fs,
		Keys:       fs,
		Endpoints:  fs,
		Events:     fs,
		Deliveries: fs,
		AdminToken: adminToken,
	}).Handler()
	return &testEnv{store: fs, handler: h}
}

func (e *testEnv) do(t *testing.T, method, path, bearer string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		r = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, r)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rr := httptest.NewRecorder()
	e.handler.ServeHTTP(rr, req)
	return rr
}

func decode[T any](t *testing.T, rr *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rr.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode response: %v (body=%s)", err, rr.Body.String())
	}
	return v
}

// bootstrap creates a tenant and an API key, returning the tenant id and the
// plaintext key.
func (e *testEnv) bootstrap(t *testing.T) (tenantID, key string) {
	t.Helper()
	rr := e.do(t, http.MethodPost, "/v1/tenants", testAdminToken, map[string]string{"name": "acme"})
	if rr.Code != http.StatusCreated {
		t.Fatalf("create tenant: status %d body %s", rr.Code, rr.Body.String())
	}
	tenant := decode[struct {
		ID string `json:"id"`
	}](t, rr)

	rr = e.do(t, http.MethodPost, "/v1/tenants/"+tenant.ID+"/api-keys", testAdminToken, map[string]string{"name": "default"})
	if rr.Code != http.StatusCreated {
		t.Fatalf("create key: status %d body %s", rr.Code, rr.Body.String())
	}
	keyResp := decode[struct {
		Key string `json:"key"`
	}](t, rr)
	if keyResp.Key == "" {
		t.Fatal("expected plaintext key in creation response")
	}
	return tenant.ID, keyResp.Key
}

func TestAdminDisabledWithoutToken(t *testing.T) {
	env := newTestEnv("") // no admin token configured
	rr := env.do(t, http.MethodPost, "/v1/tenants", "anything", map[string]string{"name": "x"})
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rr.Code)
	}
}

func TestCreateTenantRequiresAdminToken(t *testing.T) {
	env := newTestEnv(testAdminToken)

	rr := env.do(t, http.MethodPost, "/v1/tenants", "wrong-token", map[string]string{"name": "x"})
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token: status = %d, want 401", rr.Code)
	}

	rr = env.do(t, http.MethodPost, "/v1/tenants", testAdminToken, map[string]string{"name": "x"})
	if rr.Code != http.StatusCreated {
		t.Fatalf("valid token: status = %d, want 201", rr.Code)
	}
}

func TestCreateTenantValidation(t *testing.T) {
	env := newTestEnv(testAdminToken)
	rr := env.do(t, http.MethodPost, "/v1/tenants", testAdminToken, map[string]string{"name": "   "})
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("blank name: status = %d, want 400", rr.Code)
	}
}

func TestAPIKeyForMissingTenant(t *testing.T) {
	env := newTestEnv(testAdminToken)
	rr := env.do(t, http.MethodPost, "/v1/tenants/does-not-exist/api-keys", testAdminToken, nil)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rr.Code)
	}
}

func TestTenantAuth(t *testing.T) {
	env := newTestEnv(testAdminToken)
	_, key := env.bootstrap(t)

	// No key.
	if rr := env.do(t, http.MethodGet, "/v1/endpoints", "", nil); rr.Code != http.StatusUnauthorized {
		t.Fatalf("no key: status = %d, want 401", rr.Code)
	}
	// Malformed key.
	if rr := env.do(t, http.MethodGet, "/v1/endpoints", "not-a-whsk-key", nil); rr.Code != http.StatusUnauthorized {
		t.Fatalf("malformed key: status = %d, want 401", rr.Code)
	}
	// Valid key.
	if rr := env.do(t, http.MethodGet, "/v1/endpoints", key, nil); rr.Code != http.StatusOK {
		t.Fatalf("valid key: status = %d, want 200", rr.Code)
	}
}

func TestRevokedKeyRejected(t *testing.T) {
	env := newTestEnv(testAdminToken)
	tenantID, key := env.bootstrap(t)

	// Find the key id and revoke it.
	keys, _ := env.store.ListAPIKeys(t.Context(), tenantID)
	if len(keys) != 1 {
		t.Fatalf("expected 1 key, got %d", len(keys))
	}
	rr := env.do(t, http.MethodDelete, "/v1/tenants/"+tenantID+"/api-keys/"+keys[0].ID, testAdminToken, nil)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("revoke: status = %d, want 204", rr.Code)
	}

	if rr := env.do(t, http.MethodGet, "/v1/endpoints", key, nil); rr.Code != http.StatusUnauthorized {
		t.Fatalf("revoked key: status = %d, want 401", rr.Code)
	}
}

func TestEndpointLifecycle(t *testing.T) {
	env := newTestEnv(testAdminToken)
	_, key := env.bootstrap(t)

	// Invalid URL.
	if rr := env.do(t, http.MethodPost, "/v1/endpoints", key, map[string]string{"url": "ftp://bad"}); rr.Code != http.StatusBadRequest {
		t.Fatalf("bad url: status = %d, want 400", rr.Code)
	}

	// Create.
	rr := env.do(t, http.MethodPost, "/v1/endpoints", key, map[string]string{
		"url":         "https://example.com/hook",
		"description": "primary",
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("create: status = %d body %s", rr.Code, rr.Body.String())
	}
	created := decode[struct {
		ID     string `json:"id"`
		URL    string `json:"url"`
		Secret string `json:"signing_secret"`
	}](t, rr)
	if created.Secret == "" {
		t.Fatal("expected signing secret in creation response")
	}

	// Get.
	if rr := env.do(t, http.MethodGet, "/v1/endpoints/"+created.ID, key, nil); rr.Code != http.StatusOK {
		t.Fatalf("get: status = %d, want 200", rr.Code)
	}
	// The secret must not leak on reads.
	got := decode[map[string]any](t, env.do(t, http.MethodGet, "/v1/endpoints/"+created.ID, key, nil))
	if _, leaked := got["signing_secret"]; leaked {
		t.Fatal("signing_secret leaked on GET")
	}

	// Update (disable).
	rr = env.do(t, http.MethodPatch, "/v1/endpoints/"+created.ID, key, map[string]any{"disabled": true})
	if rr.Code != http.StatusOK {
		t.Fatalf("update: status = %d, want 200", rr.Code)
	}
	upd := decode[struct {
		Disabled bool `json:"disabled"`
	}](t, rr)
	if !upd.Disabled {
		t.Fatal("expected endpoint to be disabled after update")
	}

	// Delete.
	if rr := env.do(t, http.MethodDelete, "/v1/endpoints/"+created.ID, key, nil); rr.Code != http.StatusNoContent {
		t.Fatalf("delete: status = %d, want 204", rr.Code)
	}
	if rr := env.do(t, http.MethodGet, "/v1/endpoints/"+created.ID, key, nil); rr.Code != http.StatusNotFound {
		t.Fatalf("get after delete: status = %d, want 404", rr.Code)
	}
}

func TestEndpointTenantIsolation(t *testing.T) {
	env := newTestEnv(testAdminToken)
	_, keyA := env.bootstrap(t)
	_, keyB := env.bootstrap(t)

	rr := env.do(t, http.MethodPost, "/v1/endpoints", keyA, map[string]string{"url": "https://a.example.com"})
	created := decode[struct {
		ID string `json:"id"`
	}](t, rr)

	// Tenant B must not see tenant A's endpoint.
	if rr := env.do(t, http.MethodGet, "/v1/endpoints/"+created.ID, keyB, nil); rr.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant get: status = %d, want 404", rr.Code)
	}
}
