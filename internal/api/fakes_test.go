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
	mu         sync.Mutex
	seq        int
	tenants    map[string]model.Tenant
	keys       map[string]model.APIKey // by id
	endpoints  map[string]model.Endpoint
	events     map[string]model.Event      // by id
	deliveries map[string][]model.Delivery // by event id
	idem       map[string]string           // "tenant|key" -> event id
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		tenants:    map[string]model.Tenant{},
		keys:       map[string]model.APIKey{},
		endpoints:  map[string]model.Endpoint{},
		events:     map[string]model.Event{},
		deliveries: map[string][]model.Delivery{},
		idem:       map[string]string{},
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

// --- EventRepo ---

func (f *fakeStore) PublishEvent(_ context.Context, tenantID string, idempotencyKey *string, eventType string, payload []byte) (store.PublishResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	// Idempotent replay.
	if idempotencyKey != nil {
		if evID, ok := f.idem[tenantID+"|"+*idempotencyKey]; ok {
			return store.PublishResult{
				Event:      f.events[evID],
				Deliveries: f.deliveries[evID],
				Created:    false,
			}, nil
		}
	}

	ev := model.Event{
		ID:             f.nextID("event"),
		TenantID:       tenantID,
		IdempotencyKey: idempotencyKey,
		Type:           eventType,
		Payload:        append([]byte(nil), payload...),
		CreatedAt:      time.Now(),
	}
	f.events[ev.ID] = ev
	if idempotencyKey != nil {
		f.idem[tenantID+"|"+*idempotencyKey] = ev.ID
	}

	// Fan out to enabled endpoints only.
	var deliveries []model.Delivery
	for _, e := range f.endpoints {
		if e.TenantID != tenantID || e.Disabled {
			continue
		}
		deliveries = append(deliveries, model.Delivery{
			ID:            f.nextID("del"),
			EventID:       ev.ID,
			EndpointID:    e.ID,
			Status:        model.DeliveryPending,
			NextAttemptAt: time.Now(),
			CreatedAt:     time.Now(),
			UpdatedAt:     time.Now(),
		})
	}
	f.deliveries[ev.ID] = deliveries
	return store.PublishResult{Event: ev, Deliveries: deliveries, Created: true}, nil
}

func (f *fakeStore) GetEvent(_ context.Context, tenantID, id string) (model.Event, []model.Delivery, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ev, ok := f.events[id]
	if !ok || ev.TenantID != tenantID {
		return model.Event{}, nil, store.ErrNotFound
	}
	return ev, f.deliveries[id], nil
}

// --- DeliveryRepo ---

// tenantOwnsEvent reports whether eventID belongs to tenantID (caller holds mu).
func (f *fakeStore) tenantOwnsEvent(tenantID, eventID string) bool {
	ev, ok := f.events[eventID]
	return ok && ev.TenantID == tenantID
}

func (f *fakeStore) ListDeliveries(_ context.Context, tenantID string, flt store.DeliveryFilter) ([]model.Delivery, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []model.Delivery
	for _, ds := range f.deliveries {
		for _, d := range ds {
			if !f.tenantOwnsEvent(tenantID, d.EventID) {
				continue
			}
			if flt.Status != "" && string(d.Status) != flt.Status {
				continue
			}
			if flt.EndpointID != "" && d.EndpointID != flt.EndpointID {
				continue
			}
			out = append(out, d)
		}
	}
	// Apply offset/limit deterministically enough for tests.
	if flt.Offset >= len(out) {
		return nil, nil
	}
	out = out[flt.Offset:]
	if flt.Limit > 0 && flt.Limit < len(out) {
		out = out[:flt.Limit]
	}
	return out, nil
}

func (f *fakeStore) findDelivery(tenantID, id string) (string, int, bool) {
	for evID, ds := range f.deliveries {
		for i, d := range ds {
			if d.ID == id && f.tenantOwnsEvent(tenantID, d.EventID) {
				return evID, i, true
			}
		}
	}
	return "", 0, false
}

func (f *fakeStore) GetDelivery(_ context.Context, tenantID, id string) (model.Delivery, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	evID, i, ok := f.findDelivery(tenantID, id)
	if !ok {
		return model.Delivery{}, store.ErrNotFound
	}
	return f.deliveries[evID][i], nil
}

func (f *fakeStore) ReplayDelivery(_ context.Context, tenantID, id string) (model.Delivery, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	evID, i, ok := f.findDelivery(tenantID, id)
	if !ok {
		return model.Delivery{}, store.ErrNotFound
	}
	d := f.deliveries[evID][i]
	if d.Status != model.DeliveryDead && d.Status != model.DeliverySucceeded {
		return model.Delivery{}, store.ErrConflict
	}
	d.Status = model.DeliveryPending
	d.AttemptCount = 0
	d.LastStatusCode = nil
	d.LastError = nil
	d.DeliveredAt = nil
	d.NextAttemptAt = time.Now()
	d.UpdatedAt = time.Now()
	f.deliveries[evID][i] = d
	return d, nil
}

func (f *fakeStore) ReplayDeadDeliveries(_ context.Context, tenantID, endpointID string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var n int64
	for evID, ds := range f.deliveries {
		for i, d := range ds {
			if !f.tenantOwnsEvent(tenantID, d.EventID) || d.Status != model.DeliveryDead {
				continue
			}
			if endpointID != "" && d.EndpointID != endpointID {
				continue
			}
			d.Status = model.DeliveryPending
			d.AttemptCount = 0
			d.LastStatusCode = nil
			d.LastError = nil
			d.DeliveredAt = nil
			d.NextAttemptAt = time.Now()
			d.UpdatedAt = time.Now()
			f.deliveries[evID][i] = d
			n++
		}
	}
	return n, nil
}

// setDeliveryStatus is a test helper to put a delivery into a given state.
func (f *fakeStore) setDeliveryStatus(id string, status model.DeliveryStatus) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for evID, ds := range f.deliveries {
		for i := range ds {
			if ds[i].ID == id {
				ds[i].Status = status
				f.deliveries[evID] = ds
				return
			}
		}
	}
}
