package api

import (
	"context"

	"github.com/Vaidehi2502/webhook-delivery/internal/model"
	"github.com/Vaidehi2502/webhook-delivery/internal/store"
)

// TenantRepo is the tenant persistence the API depends on.
type TenantRepo interface {
	CreateTenant(ctx context.Context, name string) (model.Tenant, error)
	GetTenant(ctx context.Context, id string) (model.Tenant, error)
}

// APIKeyRepo is the API-key persistence the API depends on.
type APIKeyRepo interface {
	CreateAPIKey(ctx context.Context, tenantID, name, prefix string, hash []byte) (model.APIKey, error)
	GetAPIKeyByPrefix(ctx context.Context, prefix string) (model.APIKey, error)
	ListAPIKeys(ctx context.Context, tenantID string) ([]model.APIKey, error)
	RevokeAPIKey(ctx context.Context, tenantID, keyID string) error
	TouchAPIKey(ctx context.Context, keyID string) error
}

// EventRepo is the event/delivery persistence the API depends on.
type EventRepo interface {
	PublishEvent(ctx context.Context, tenantID string, idempotencyKey *string, eventType string, payload []byte) (store.PublishResult, error)
	GetEvent(ctx context.Context, tenantID, id string) (model.Event, []model.Delivery, error)
}

// DeliveryRepo is the delivery inspection and replay persistence the API
// depends on.
type DeliveryRepo interface {
	ListDeliveries(ctx context.Context, tenantID string, f store.DeliveryFilter) ([]model.Delivery, error)
	GetDelivery(ctx context.Context, tenantID, id string) (model.Delivery, error)
	ReplayDelivery(ctx context.Context, tenantID, id string) (model.Delivery, error)
	ReplayDeadDeliveries(ctx context.Context, tenantID, endpointID string) (int64, error)
}

// EndpointRepo is the endpoint persistence the API depends on.
type EndpointRepo interface {
	CreateEndpoint(ctx context.Context, tenantID, url, description string, secret []byte) (model.Endpoint, error)
	GetEndpoint(ctx context.Context, tenantID, id string) (model.Endpoint, error)
	ListEndpoints(ctx context.Context, tenantID string) ([]model.Endpoint, error)
	UpdateEndpoint(ctx context.Context, tenantID, id string, upd store.EndpointUpdate) (model.Endpoint, error)
	DeleteEndpoint(ctx context.Context, tenantID, id string) error
}
