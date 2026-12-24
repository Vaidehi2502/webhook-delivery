// Package model holds the domain types shared across the store and API layers.
package model

import (
	"encoding/json"
	"time"
)

// DeliveryStatus is the lifecycle state of a delivery.
type DeliveryStatus string

const (
	// DeliveryPending is queued and awaiting its next attempt (including the
	// wait between retries, with next_attempt_at in the future).
	DeliveryPending DeliveryStatus = "pending"
	// DeliveryInFlight is currently being attempted by a worker.
	DeliveryInFlight DeliveryStatus = "in_flight"
	// DeliverySucceeded received a 2xx response.
	DeliverySucceeded DeliveryStatus = "succeeded"
	// DeliveryDead exhausted its retries and moved to the dead-letter queue.
	DeliveryDead DeliveryStatus = "dead"
)

// Event is a published occurrence belonging to a tenant.
type Event struct {
	ID             string          `json:"id"`
	TenantID       string          `json:"tenant_id"`
	IdempotencyKey *string         `json:"idempotency_key,omitempty"`
	Type           string          `json:"type"`
	Payload        json.RawMessage `json:"payload"`
	CreatedAt      time.Time       `json:"created_at"`
}

// Delivery is one endpoint's attempt stream for an event.
type Delivery struct {
	ID             string         `json:"id"`
	EventID        string         `json:"event_id"`
	EndpointID     string         `json:"endpoint_id"`
	Status         DeliveryStatus `json:"status"`
	AttemptCount   int            `json:"attempt_count"`
	NextAttemptAt  time.Time      `json:"next_attempt_at"`
	LastStatusCode *int           `json:"last_status_code,omitempty"`
	LastError      *string        `json:"last_error,omitempty"`
	DeliveredAt    *time.Time     `json:"delivered_at,omitempty"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
}

// Tenant is an isolated customer of the service.
type Tenant struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

// APIKey authenticates a tenant. The plaintext key is never persisted; only
// Hash (SHA-256 of the key) and the non-secret Prefix are stored.
type APIKey struct {
	ID         string     `json:"id"`
	TenantID   string     `json:"tenant_id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	Hash       []byte     `json:"-"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

// Revoked reports whether the key has been revoked.
func (k APIKey) Revoked() bool { return k.RevokedAt != nil }

// Endpoint is a tenant-registered HTTP delivery target.
type Endpoint struct {
	ID            string    `json:"id"`
	TenantID      string    `json:"tenant_id"`
	URL           string    `json:"url"`
	Description   string    `json:"description"`
	SigningSecret []byte    `json:"-"`
	Disabled      bool      `json:"disabled"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}
