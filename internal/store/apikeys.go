package store

import (
	"context"
	"errors"

	"github.com/Vaidehi2502/webhook-delivery/internal/model"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const uniqueViolation = "23505"

// CreateAPIKey stores a new key for a tenant. hash and prefix are precomputed
// by the caller (see internal/auth).
func (s *Store) CreateAPIKey(ctx context.Context, tenantID, name, prefix string, hash []byte) (model.APIKey, error) {
	const q = `
		INSERT INTO api_keys (tenant_id, name, prefix, key_hash)
		VALUES ($1, $2, $3, $4)
		RETURNING id, tenant_id, name, prefix, created_at`
	var k model.APIKey
	err := s.pool.QueryRow(ctx, q, tenantID, name, prefix, hash).
		Scan(&k.ID, &k.TenantID, &k.Name, &k.Prefix, &k.CreatedAt)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation {
		return model.APIKey{}, ErrConflict
	}
	if err != nil {
		return model.APIKey{}, err
	}
	return k, nil
}

// GetAPIKeyByPrefix looks up a key by its non-secret prefix for authentication.
func (s *Store) GetAPIKeyByPrefix(ctx context.Context, prefix string) (model.APIKey, error) {
	const q = `
		SELECT id, tenant_id, name, prefix, key_hash, created_at, last_used_at, revoked_at
		FROM api_keys
		WHERE prefix = $1`
	k, err := scanKey(s.pool.QueryRow(ctx, q, prefix))
	if errors.Is(err, pgx.ErrNoRows) {
		return model.APIKey{}, ErrNotFound
	}
	return k, err
}

// ListAPIKeys returns a tenant's keys, newest first (without hashes).
func (s *Store) ListAPIKeys(ctx context.Context, tenantID string) ([]model.APIKey, error) {
	const q = `
		SELECT id, tenant_id, name, prefix, key_hash, created_at, last_used_at, revoked_at
		FROM api_keys
		WHERE tenant_id = $1
		ORDER BY created_at DESC`
	rows, err := s.pool.Query(ctx, q, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var keys []model.APIKey
	for rows.Next() {
		k, err := scanKey(rows)
		if err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

// RevokeAPIKey marks a tenant's key revoked (idempotent). Returns ErrNotFound
// if the key does not belong to the tenant.
func (s *Store) RevokeAPIKey(ctx context.Context, tenantID, keyID string) error {
	const q = `
		UPDATE api_keys
		SET revoked_at = COALESCE(revoked_at, now())
		WHERE id = $1 AND tenant_id = $2`
	tag, err := s.pool.Exec(ctx, q, keyID, tenantID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// TouchAPIKey records the time a key was last used for authentication.
func (s *Store) TouchAPIKey(ctx context.Context, keyID string) error {
	const q = `UPDATE api_keys SET last_used_at = now() WHERE id = $1`
	_, err := s.pool.Exec(ctx, q, keyID)
	return err
}

// rowScanner is satisfied by both pgx.Row and pgx.Rows.
type rowScanner interface {
	Scan(dest ...any) error
}

func scanKey(r rowScanner) (model.APIKey, error) {
	var k model.APIKey
	err := r.Scan(&k.ID, &k.TenantID, &k.Name, &k.Prefix, &k.Hash,
		&k.CreatedAt, &k.LastUsedAt, &k.RevokedAt)
	return k, err
}
