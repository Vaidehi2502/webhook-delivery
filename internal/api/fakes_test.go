package api

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/Vaidehi2502/webhook-delivery/internal/model"
	"github.com/Vaidehi2502/webhook-delivery/internal/store"
)

// fakeStore is an in-memory implementation of the API's repositories. It
// mirrors the real store's tenant scoping and sentinel errors so handler
// tests exercise the same control flow.
type fakeStore struct {
	mu        sync.Mutex
	seq       int
	tenants   map[string]model.Tenant
	keys      map[string]model.APIKey // by id
	endpoints map[string]model.Endpoint
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		tenants:   map[string]model.Tenant{},
		keys:      map[string]model.APIKey{},
		endpoints: map[string]model.Endpoint{},
	}
}

func (f *fakeStore) nextID(prefix string) string {
	f.seq++
	return prefix + "-" + strconv.Itoa(f.seq)
}

// --- TenantRepo ---

func (f *fakeStore) CreateTenant(_ context.Context, name string) (model.Tenant, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := model.Tenant{ID: f.nextID("tenant"), Name: name, CreatedAt: time.Now()}
	f.tenants[t.ID] = t
	return t, nil
}

func (f *fakeStore) GetTenant(_ context.Context, id string) (model.Tenant, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.tenants[id]
	if !ok {
		return model.Tenant{}, store.ErrNotFound
	}
	return t, nil
}

// --- APIKeyRepo ---

func (f *fakeStore) CreateAPIKey(_ context.Context, tenantID, name, prefix string, hash []byte) (model.APIKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, k := range f.keys {
		if k.Prefix == prefix {
			return model.APIKey{}, store.ErrConflict
		}
	}
	k := model.APIKey{
		ID:        f.nextID("key"),
		TenantID:  tenantID,
		Name:      name,
		Prefix:    prefix,
		Hash:      hash,
		CreatedAt: time.Now(),
	}
	f.keys[k.ID] = k
	return k, nil
}

func (f *fakeStore) GetAPIKeyByPrefix(_ context.Context, prefix string) (model.APIKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, k := range f.keys {
		if k.Prefix == prefix {
			return k, nil
		}
	}
	return model.APIKey{}, store.ErrNotFound
}

func (f *fakeStore) ListAPIKeys(_ context.Context, tenantID string) ([]model.APIKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []model.APIKey
	for _, k := range f.keys {
		if k.TenantID == tenantID {
			out = append(out, k)
		}
	}
	return out, nil
}

func (f *fakeStore) RevokeAPIKey(_ context.Context, tenantID, keyID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	k, ok := f.keys[keyID]
	if !ok || k.TenantID != tenantID {
		return store.ErrNotFound
	}
	if k.RevokedAt == nil {
		now := time.Now()
		k.RevokedAt = &now
		f.keys[keyID] = k
	}
	return nil
}

func (f *fakeStore) TouchAPIKey(_ context.Context, keyID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if k, ok := f.keys[keyID]; ok {
		now := time.Now()
		k.LastUsedAt = &now
		f.keys[keyID] = k
	}
	return nil
}

// --- EndpointRepo ---

func (f *fakeStore) CreateEndpoint(_ context.Context, tenantID, url, description string, secret []byte) (model.Endpoint, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	e := model.Endpoint{
		ID:            f.nextID("ep"),
		TenantID:      tenantID,
		URL:           url,
		Description:   description,
		SigningSecret: secret,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	f.endpoints[e.ID] = e
	return e, nil
}

func (f *fakeStore) GetEndpoint(_ context.Context, tenantID, id string) (model.Endpoint, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.endpoints[id]
	if !ok || e.TenantID != tenantID {
		return model.Endpoint{}, store.ErrNotFound
	}
	return e, nil
}

func (f *fakeStore) ListEndpoints(_ context.Context, tenantID string) ([]model.Endpoint, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []model.Endpoint
	for _, e := range f.endpoints {
		if e.TenantID == tenantID {
			out = append(out, e)
		}
	}
	return out, nil
}

func (f *fakeStore) UpdateEndpoint(_ context.Context, tenantID, id string, upd store.EndpointUpdate) (model.Endpoint, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.endpoints[id]
	if !ok || e.TenantID != tenantID {
		return model.Endpoint{}, store.ErrNotFound
	}
	if upd.URL != nil {
		e.URL = *upd.URL
	}
	if upd.Description != nil {
		e.Description = *upd.Description
	}
	if upd.Disabled != nil {
		e.Disabled = *upd.Disabled
	}
	e.UpdatedAt = time.Now()
	f.endpoints[id] = e
	return e, nil
}

func (f *fakeStore) DeleteEndpoint(_ context.Context, tenantID, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.endpoints[id]
	if !ok || e.TenantID != tenantID {
		return store.ErrNotFound
	}
	delete(f.endpoints, id)
	return nil
}
