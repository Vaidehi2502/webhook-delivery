// Package model holds the domain types shared across the store and API layers.
package model

import "time"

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
