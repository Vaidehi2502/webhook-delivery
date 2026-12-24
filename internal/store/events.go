package store

import (
	"context"
	"errors"

	"github.com/Vaidehi2502/webhook-delivery/internal/model"
	"github.com/jackc/pgx/v5"
)

// PublishResult is the outcome of a publish: the event, the deliveries fanned
// out to enabled endpoints, and whether the event was newly created (false on
// an idempotent replay).
type PublishResult struct {
	Event      model.Event
	Deliveries []model.Delivery
	Created    bool
}

// PublishEvent stores an event and fans it out to the tenant's enabled
// endpoints, atomically. When idempotencyKey is non-nil and already used by the
// tenant, the existing event and its deliveries are returned unchanged
// (Created=false).
func (s *Store) PublishEvent(ctx context.Context, tenantID string, idempotencyKey *string, eventType string, payload []byte) (PublishResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return PublishResult{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	const insertEvent = `
		INSERT INTO events (tenant_id, idempotency_key, event_type, payload)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (tenant_id, idempotency_key) DO NOTHING
		RETURNING id, tenant_id, idempotency_key, event_type, payload, created_at`

	ev, err := scanEvent(tx.QueryRow(ctx, insertEvent, tenantID, idempotencyKey, eventType, payload))
	switch {
	case err == nil:
		// New event: fan out, commit, done.
		deliveries, err := fanOut(ctx, tx, ev.ID, tenantID)
		if err != nil {
			return PublishResult{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return PublishResult{}, err
		}
		return PublishResult{Event: ev, Deliveries: deliveries, Created: true}, nil

	case errors.Is(err, pgx.ErrNoRows):
		// Idempotent hit: the (tenant, key) already exists. Return it as-is.
		existing, deliveries, err := getEventTx(ctx, tx, tenantID, *idempotencyKey)
		if err != nil {
			return PublishResult{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return PublishResult{}, err
		}
		return PublishResult{Event: existing, Deliveries: deliveries, Created: false}, nil

	default:
		return PublishResult{}, err
	}
}

// fanOut inserts one pending delivery per enabled endpoint and returns them.
func fanOut(ctx context.Context, tx pgx.Tx, eventID, tenantID string) ([]model.Delivery, error) {
	const q = `
		INSERT INTO deliveries (event_id, endpoint_id)
		SELECT $1, id FROM endpoints WHERE tenant_id = $2 AND disabled = FALSE
		RETURNING id, event_id, endpoint_id, status, attempt_count, next_attempt_at,
		          last_status_code, last_error, delivered_at, created_at, updated_at`
	rows, err := tx.Query(ctx, q, eventID, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.Delivery
	for rows.Next() {
		d, err := scanDelivery(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// GetEvent fetches a tenant's event by id along with its deliveries.
func (s *Store) GetEvent(ctx context.Context, tenantID, id string) (model.Event, []model.Delivery, error) {
	const q = `
		SELECT id, tenant_id, idempotency_key, event_type, payload, created_at
		FROM events
		WHERE id = $1 AND tenant_id = $2`
	ev, err := scanEvent(s.pool.QueryRow(ctx, q, id, tenantID))
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Event{}, nil, ErrNotFound
	}
	if err != nil {
		return model.Event{}, nil, err
	}
	deliveries, err := s.listDeliveriesByEvent(ctx, ev.ID)
	return ev, deliveries, err
}

// getEventTx fetches an event by (tenant, idempotency key) within a tx.
func getEventTx(ctx context.Context, tx pgx.Tx, tenantID, idempotencyKey string) (model.Event, []model.Delivery, error) {
	const q = `
		SELECT id, tenant_id, idempotency_key, event_type, payload, created_at
		FROM events
		WHERE tenant_id = $1 AND idempotency_key = $2`
	ev, err := scanEvent(tx.QueryRow(ctx, q, tenantID, idempotencyKey))
	if err != nil {
		return model.Event{}, nil, err
	}
	const dq = `
		SELECT id, event_id, endpoint_id, status, attempt_count, next_attempt_at,
		       last_status_code, last_error, delivered_at, created_at, updated_at
		FROM deliveries WHERE event_id = $1 ORDER BY created_at`
	rows, err := tx.Query(ctx, dq, ev.ID)
	if err != nil {
		return model.Event{}, nil, err
	}
	defer rows.Close()
	deliveries, err := collectDeliveries(rows)
	return ev, deliveries, err
}

func (s *Store) listDeliveriesByEvent(ctx context.Context, eventID string) ([]model.Delivery, error) {
	const q = `
		SELECT id, event_id, endpoint_id, status, attempt_count, next_attempt_at,
		       last_status_code, last_error, delivered_at, created_at, updated_at
		FROM deliveries WHERE event_id = $1 ORDER BY created_at`
	rows, err := s.pool.Query(ctx, q, eventID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectDeliveries(rows)
}

func collectDeliveries(rows pgx.Rows) ([]model.Delivery, error) {
	var out []model.Delivery
	for rows.Next() {
		d, err := scanDelivery(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func scanEvent(r rowScanner) (model.Event, error) {
	var e model.Event
	err := r.Scan(&e.ID, &e.TenantID, &e.IdempotencyKey, &e.Type, &e.Payload, &e.CreatedAt)
	return e, err
}

func scanDelivery(r rowScanner) (model.Delivery, error) {
	var d model.Delivery
	err := r.Scan(&d.ID, &d.EventID, &d.EndpointID, &d.Status, &d.AttemptCount,
		&d.NextAttemptAt, &d.LastStatusCode, &d.LastError, &d.DeliveredAt,
		&d.CreatedAt, &d.UpdatedAt)
	return d, err
}
