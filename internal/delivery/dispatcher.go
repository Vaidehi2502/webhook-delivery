package delivery

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strconv"
	"time"

	"github.com/Vaidehi2502/webhook-delivery/internal/store"
	"github.com/Vaidehi2502/webhook-delivery/internal/version"
)

// maxResponseBytes caps how much of an endpoint's response we read (then
// discard) so that connections can be reused without unbounded memory.
const maxResponseBytes = 64 << 10

// ResultStore records the terminal or retry state of a delivery attempt.
type ResultStore interface {
	MarkSucceeded(ctx context.Context, id string, attempt, statusCode int) error
	MarkPendingRetry(ctx context.Context, id string, attempt int, nextAttemptAt time.Time, statusCode *int, errMsg string) error
	MarkDead(ctx context.Context, id string, attempt int, statusCode *int, errMsg string) error
}

// Delivery outcomes reported to a Recorder.
const (
	OutcomeSucceeded = "succeeded"
	OutcomeRetry     = "retry"
	OutcomeDead      = "dead"
)

// Recorder observes delivery attempt outcomes for metrics. A nil Recorder
// disables recording.
type Recorder interface {
	RecordAttempt(outcome string, latency time.Duration)
}

// Dispatcher performs one delivery attempt and persists its outcome.
type Dispatcher struct {
	client      *http.Client
	store       ResultStore
	log         *slog.Logger
	signer      Signer
	recorder    Recorder
	maxAttempts int
	backoffBase time.Duration
	backoffCap  time.Duration

	now    func() time.Time
	rand01 func() float64
}

// Config configures a Dispatcher.
type Config struct {
	Client      *http.Client
	Store       ResultStore
	Log         *slog.Logger
	Signer      Signer
	Recorder    Recorder
	MaxAttempts int
	BackoffBase time.Duration
	BackoffCap  time.Duration

	// Now and Rand01 are injectable for tests; nil uses the real clock and RNG.
	Now    func() time.Time
	Rand01 func() float64
}

// NewDispatcher builds a Dispatcher, filling defaults.
func NewDispatcher(cfg Config) *Dispatcher {
	d := &Dispatcher{
		client:      cfg.Client,
		store:       cfg.Store,
		log:         cfg.Log,
		signer:      cfg.Signer,
		recorder:    cfg.Recorder,
		maxAttempts: cfg.MaxAttempts,
		backoffBase: cfg.BackoffBase,
		backoffCap:  cfg.BackoffCap,
		now:         cfg.Now,
		rand01:      cfg.Rand01,
	}
	if d.now == nil {
		d.now = time.Now
	}
	if d.rand01 == nil {
		d.rand01 = rand.Float64
	}
	if d.maxAttempts < 1 {
		d.maxAttempts = 1
	}
	return d
}

// Deliver performs one attempt for a leased delivery and records the result.
// It returns an error only when persisting the outcome fails (a real problem);
// a failed HTTP attempt is a normal, recorded outcome, not an error.
func (d *Dispatcher) Deliver(ctx context.Context, ld store.LeasedDelivery) error {
	ts := d.now().Unix()
	start := d.now()
	code, attemptErr := d.attempt(ctx, ld, ts)
	latency := d.now().Sub(start)
	newAttempt := ld.AttemptCount + 1

	if attemptErr == nil && code >= 200 && code < 300 {
		d.log.Info("delivery succeeded",
			slog.String("delivery_id", ld.DeliveryID),
			slog.String("endpoint_id", ld.EndpointID),
			slog.Int("status", code),
			slog.Int("attempt", newAttempt),
		)
		d.record(OutcomeSucceeded, latency)
		return d.store.MarkSucceeded(ctx, ld.DeliveryID, newAttempt, code)
	}

	var codePtr *int
	if code > 0 {
		codePtr = &code
	}
	errMsg := failureMessage(code, attemptErr)

	if newAttempt >= d.maxAttempts {
		d.log.Warn("delivery dead-lettered",
			slog.String("delivery_id", ld.DeliveryID),
			slog.String("endpoint_id", ld.EndpointID),
			slog.Int("attempt", newAttempt),
			slog.String("reason", errMsg),
		)
		d.record(OutcomeDead, latency)
		return d.store.MarkDead(ctx, ld.DeliveryID, newAttempt, codePtr, errMsg)
	}

	delay := Backoff(newAttempt, d.backoffBase, d.backoffCap, d.rand01)
	next := d.now().Add(delay)
	d.log.Info("delivery retry scheduled",
		slog.String("delivery_id", ld.DeliveryID),
		slog.String("endpoint_id", ld.EndpointID),
		slog.Int("attempt", newAttempt),
		slog.Duration("delay", delay),
		slog.String("reason", errMsg),
	)
	d.record(OutcomeRetry, latency)
	return d.store.MarkPendingRetry(ctx, ld.DeliveryID, newAttempt, next, codePtr, errMsg)
}

// record reports an attempt outcome to the recorder when one is configured.
func (d *Dispatcher) record(outcome string, latency time.Duration) {
	if d.recorder != nil {
		d.recorder.RecordAttempt(outcome, latency)
	}
}

// attempt performs the HTTP POST. It returns the status code (0 on a transport
// error) and a transport error if the request could not complete.
func (d *Dispatcher) attempt(ctx context.Context, ld store.LeasedDelivery, ts int64) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ld.URL, bytes.NewReader(ld.Payload))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "webhook-delivery/"+version.Version)
	req.Header.Set("Webhook-Id", ld.EventID)
	req.Header.Set("Webhook-Timestamp", strconv.FormatInt(ts, 10))
	req.Header.Set("X-Webhook-Delivery-Id", ld.DeliveryID)
	req.Header.Set("X-Webhook-Event-Type", ld.EventType)
	if d.signer != nil {
		d.signer.Sign(req.Header, ld.EventID, ts, ld.Payload, ld.SigningSecret)
	}

	resp, err := d.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseBytes))
	return resp.StatusCode, nil
}

func failureMessage(code int, err error) string {
	if err != nil {
		return "transport error: " + err.Error()
	}
	return fmt.Sprintf("endpoint returned status %d", code)
}
