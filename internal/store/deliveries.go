package store

import (
	"context"
	"fmt"
	"time"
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
