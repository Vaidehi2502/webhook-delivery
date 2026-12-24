package store

import (
	"context"
	"errors"

	"github.com/Vaidehi2502/webhook-delivery/internal/model"
	"github.com/jackc/pgx/v5"
)

// CreateTenant inserts a tenant and returns the stored row.
func (s *Store) CreateTenant(ctx context.Context, name string) (model.Tenant, error) {
	const q = `
		INSERT INTO tenants (name)
		VALUES ($1)
		RETURNING id, name, created_at`
	var t model.Tenant
	err := s.pool.QueryRow(ctx, q, name).Scan(&t.ID, &t.Name, &t.CreatedAt)
	if err != nil {
		return model.Tenant{}, err
	}
	return t, nil
}

// GetTenant fetches a tenant by id.
func (s *Store) GetTenant(ctx context.Context, id string) (model.Tenant, error) {
	const q = `SELECT id, name, created_at FROM tenants WHERE id = $1`
	var t model.Tenant
	err := s.pool.QueryRow(ctx, q, id).Scan(&t.ID, &t.Name, &t.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Tenant{}, ErrNotFound
	}
	if err != nil {
		return model.Tenant{}, err
	}
	return t, nil
}
