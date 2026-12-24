// Package store is the Postgres persistence layer. It owns the connection
// pool and the tenant, API-key, and endpoint repositories.
package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Vaidehi2502/webhook-delivery/internal/secretbox"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrNotFound is returned when a requested row does not exist.
var ErrNotFound = errors.New("store: not found")

// ErrConflict is returned on a unique-constraint violation.
var ErrConflict = errors.New("store: conflict")

// Store aggregates the repositories over a single pgx pool.
type Store struct {
	pool    *pgxpool.Pool
	secrets secretbox.Cipher // encrypts endpoint signing secrets at rest
}

// UseSecretCipher sets the cipher used to encrypt and decrypt endpoint signing
// secrets. It must be called during startup, before the pool serves requests.
func (s *Store) UseSecretCipher(c secretbox.Cipher) { s.secrets = c }

// Connect opens a pgx pool to databaseURL and verifies connectivity.
func Connect(ctx context.Context, databaseURL string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("store: parse database url: %w", err)
	}
	cfg.MaxConns = 10
	cfg.MaxConnIdleTime = 5 * time.Minute

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("store: connect: %w", err)
	}

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("store: ping: %w", err)
	}
	// Default to passthrough so the store is usable before a cipher is set;
	// production startup installs a real AES-GCM cipher via UseSecretCipher.
	return &Store{pool: pool, secrets: secretbox.Passthrough{}}, nil
}

// Ping checks database connectivity; used by the readiness probe.
func (s *Store) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

// Close releases the pool.
func (s *Store) Close() { s.pool.Close() }
