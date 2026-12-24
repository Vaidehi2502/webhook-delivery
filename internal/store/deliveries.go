package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Vaidehi2502/webhook-delivery/internal/model"
	"github.com/jackc/pgx/v5"
)

// LeasedDelivery is a delivery leased for one attempt, joined with the event
// payload and endpoint it targets.
type LeasedDelivery struct {
	DeliveryID    string
	AttemptCount  int // attempts already made (before this one)
	EventID       string
	EventType     string
	Payload       []byte
	EndpointID    string
	URL           string
	SigningSecret []byte
}

// LeaseDue atomically claims up to batch due, pending deliveries and marks them
// in_flight, returning them with the data needed to deliver. It uses
// FOR UPDATE SKIP LOCKED so many workers can lease disjoint batches
// concurrently without blocking each other.
func (s *Store) LeaseDue(ctx context.Context, batch int) ([]LeasedDelivery, error) {
	const q = `
		WITH due AS (
			SELECT id
			FROM deliveries
			WHERE status = 'pending' AND next_attempt_at <= now()
			ORDER BY next_attempt_at
			FOR UPDATE SKIP LOCKED
			LIMIT $1
		), leased AS (
			UPDATE deliveries d
			SET status = 'in_flight', updated_at = now()
			FROM due
			WHERE d.id = due.id
			RETURNING d.id, d.event_id, d.endpoint_id, d.attempt_count
		)
		SELECT l.id, l.attempt_count,
		       e.id, e.event_type, e.payload,
		       ep.id, ep.url, ep.signing_secret
		FROM leased l
		JOIN events e ON e.id = l.event_id
		JOIN endpoints ep ON ep.id = l.endpoint_id`

	rows, err := s.pool.Query(ctx, q, batch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []LeasedDelivery
	for rows.Next() {
		var d LeasedDelivery
		if err := rows.Scan(&d.DeliveryID, &d.AttemptCount,
			&d.EventID, &d.EventType, &d.Payload,
			&d.EndpointID, &d.URL, &d.SigningSecret); err != nil {
			return nil, err
		}
		plain, err := s.secrets.Open(d.SigningSecret)
		if err != nil {
			return nil, fmt.Errorf("store: open signing secret for endpoint %s: %w", d.EndpointID, err)
		}
		d.SigningSecret = plain
		out = append(out, d)
	}
	return out, rows.Err()
}

// MarkSucceeded records a successful delivery.
func (s *Store) MarkSucceeded(ctx context.Context, id string, attempt, statusCode int) error {
	const q = `
		UPDATE deliveries
		SET status = 'succeeded', attempt_count = $2, last_status_code = $3,
		    last_error = NULL, delivered_at = now(), updated_at = now()
		WHERE id = $1`
	_, err := s.pool.Exec(ctx, q, id, attempt, statusCode)
	return err
}

// MarkPendingRetry reschedules a failed delivery for a future attempt.
func (s *Store) MarkPendingRetry(ctx context.Context, id string, attempt int, nextAttemptAt time.Time, statusCode *int, errMsg string) error {
	const q = `
		UPDATE deliveries
		SET status = 'pending', attempt_count = $2, next_attempt_at = $3,
		    last_status_code = $4, last_error = NULLIF($5, ''), updated_at = now()
		WHERE id = $1`
	_, err := s.pool.Exec(ctx, q, id, attempt, nextAttemptAt, statusCode, errMsg)
	return err
}

// MarkDead moves an exhausted delivery to the dead-letter queue.
func (s *Store) MarkDead(ctx context.Context, id string, attempt int, statusCode *int, errMsg string) error {
	const q = `
		UPDATE deliveries
		SET status = 'dead', attempt_count = $2, last_status_code = $3,
		    last_error = NULLIF($4, ''), updated_at = now()
		WHERE id = $1`
	_, err := s.pool.Exec(ctx, q, id, attempt, statusCode, errMsg)
	return err
}

// DeliveryFilter narrows a delivery listing. Empty fields are not applied.
type DeliveryFilter struct {
	Status     string // pending | in_flight | succeeded | dead
	EndpointID string
	Limit      int
	Offset     int
}

// ListDeliveries returns a tenant's deliveries, newest first, applying the
// filter. Tenant ownership is enforced by joining through events.
func (s *Store) ListDeliveries(ctx context.Context, tenantID string, f DeliveryFilter) ([]model.Delivery, error) {
	const q = `
		SELECT d.id, d.event_id, d.endpoint_id, d.status, d.attempt_count, d.next_attempt_at,
		       d.last_status_code, d.last_error, d.delivered_at, d.created_at, d.updated_at
		FROM deliveries d
		JOIN events e ON e.id = d.event_id
		WHERE e.tenant_id = $1
		  AND ($2::text IS NULL OR d.status = $2)
		  AND ($3::text IS NULL OR d.endpoint_id::text = $3)
		ORDER BY d.created_at DESC
		LIMIT $4 OFFSET $5`
	rows, err := s.pool.Query(ctx, q, tenantID, nullIfEmpty(f.Status), nullIfEmpty(f.EndpointID), f.Limit, f.Offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectDeliveries(rows)
}

// GetDelivery fetches one of a tenant's deliveries by id.
func (s *Store) GetDelivery(ctx context.Context, tenantID, id string) (model.Delivery, error) {
	const q = `
		SELECT d.id, d.event_id, d.endpoint_id, d.status, d.attempt_count, d.next_attempt_at,
		       d.last_status_code, d.last_error, d.delivered_at, d.created_at, d.updated_at
		FROM deliveries d
		JOIN events e ON e.id = d.event_id
		WHERE d.id = $1 AND e.tenant_id = $2`
	d, err := scanDelivery(s.pool.QueryRow(ctx, q, id, tenantID))
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Delivery{}, ErrNotFound
	}
	return d, err
}

// ReplayDelivery requeues a terminal (dead or succeeded) delivery for a fresh
// round of attempts. It returns ErrNotFound if the delivery is not the
// tenant's, and ErrConflict if it is still pending or in flight.
func (s *Store) ReplayDelivery(ctx context.Context, tenantID, id string) (model.Delivery, error) {
	d, err := s.GetDelivery(ctx, tenantID, id)
	if err != nil {
		return model.Delivery{}, err
	}
	if d.Status != model.DeliveryDead && d.Status != model.DeliverySucceeded {
		return model.Delivery{}, ErrConflict
	}
	const q = `
		UPDATE deliveries
		SET status = 'pending', attempt_count = 0, next_attempt_at = now(),
		    last_status_code = NULL, last_error = NULL, delivered_at = NULL, updated_at = now()
		WHERE id = $1
		RETURNING id, event_id, endpoint_id, status, attempt_count, next_attempt_at,
		          last_status_code, last_error, delivered_at, created_at, updated_at`
	return scanDelivery(s.pool.QueryRow(ctx, q, id))
}

// ReplayDeadDeliveries requeues all of a tenant's dead deliveries, optionally
// limited to one endpoint. It returns how many were requeued.
func (s *Store) ReplayDeadDeliveries(ctx context.Context, tenantID, endpointID string) (int64, error) {
	const q = `
		UPDATE deliveries d
		SET status = 'pending', attempt_count = 0, next_attempt_at = now(),
		    last_status_code = NULL, last_error = NULL, delivered_at = NULL, updated_at = now()
		FROM events e
		WHERE e.id = d.event_id AND e.tenant_id = $1 AND d.status = 'dead'
		  AND ($2::text IS NULL OR d.endpoint_id::text = $2)`
	tag, err := s.pool.Exec(ctx, q, tenantID, nullIfEmpty(endpointID))
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// CountDeliveriesByStatus returns the number of deliveries in each status
// across all tenants, for operational metrics. Missing statuses are zero.
func (s *Store) CountDeliveriesByStatus(ctx context.Context) (map[string]int64, error) {
	counts := map[string]int64{
		string(model.DeliveryPending):   0,
		string(model.DeliveryInFlight):  0,
		string(model.DeliverySucceeded): 0,
		string(model.DeliveryDead):      0,
	}
	rows, err := s.pool.Query(ctx, `SELECT status, count(*) FROM deliveries GROUP BY status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var n int64
		if err := rows.Scan(&status, &n); err != nil {
			return nil, err
		}
		counts[status] = n
	}
	return counts, rows.Err()
}

// nullIfEmpty returns a nil *string for "" so a SQL filter can be skipped.
func nullIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// ReclaimExpired returns in_flight deliveries whose lease expired (a worker
// likely died mid-attempt) to pending so they are retried. Returns the number
// reclaimed.
func (s *Store) ReclaimExpired(ctx context.Context, leaseTimeout time.Duration) (int64, error) {
	cutoff := time.Now().Add(-leaseTimeout)
	const q = `
		UPDATE deliveries
		SET status = 'pending', updated_at = now()
		WHERE status = 'in_flight' AND updated_at < $1`
	tag, err := s.pool.Exec(ctx, q, cutoff)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
