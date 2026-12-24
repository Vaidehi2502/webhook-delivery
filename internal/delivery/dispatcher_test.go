package delivery

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Vaidehi2502/webhook-delivery/internal/store"
)

type markCall struct {
	method     string // "succeeded" | "retry" | "dead"
	id         string
	attempt    int
	statusCode *int
	next       time.Time
	errMsg     string
}

type fakeResultStore struct {
	calls []markCall
}

func (f *fakeResultStore) MarkSucceeded(_ context.Context, id string, attempt, statusCode int) error {
	f.calls = append(f.calls, markCall{method: "succeeded", id: id, attempt: attempt, statusCode: &statusCode})
	return nil
}

func (f *fakeResultStore) MarkPendingRetry(_ context.Context, id string, attempt int, next time.Time, statusCode *int, errMsg string) error {
	f.calls = append(f.calls, markCall{method: "retry", id: id, attempt: attempt, next: next, statusCode: statusCode, errMsg: errMsg})
	return nil
}

func (f *fakeResultStore) MarkDead(_ context.Context, id string, attempt int, statusCode *int, errMsg string) error {
	f.calls = append(f.calls, markCall{method: "dead", id: id, attempt: attempt, statusCode: statusCode, errMsg: errMsg})
	return nil
}

func newTestDispatcher(rs ResultStore, maxAttempts int) *Dispatcher {
	return NewDispatcher(Config{
		Client:      &http.Client{Timeout: 2 * time.Second},
		Store:       rs,
		Log:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		MaxAttempts: maxAttempts,
		BackoffBase: time.Second,
		BackoffCap:  time.Minute,
		Now:         func() time.Time { return time.Unix(1_700_000_000, 0) },
		Rand01:      func() float64 { return 0.5 },
	})
}

func leased(url string, attempts int) store.LeasedDelivery {
	return store.LeasedDelivery{
		DeliveryID:   "del-1",
		AttemptCount: attempts,
		EventID:      "evt-1",
		EventType:    "test.event",
		Payload:      []byte(`{"hello":"world"}`),
		EndpointID:   "ep-1",
		URL:          url,
	}
}

func TestDeliverSuccess(t *testing.T) {
	var gotHeaders http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeaders = r.Header.Clone()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	rs := &fakeResultStore{}
	d := newTestDispatcher(rs, 8)
	if err := d.Deliver(context.Background(), leased(srv.URL, 0)); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if len(rs.calls) != 1 || rs.calls[0].method != "succeeded" {
		t.Fatalf("expected one 'succeeded' call, got %+v", rs.calls)
	}
	if rs.calls[0].attempt != 1 {
		t.Fatalf("attempt = %d, want 1", rs.calls[0].attempt)
	}
	// Delivery headers present.
	if gotHeaders.Get("Webhook-Id") != "evt-1" {
		t.Errorf("Webhook-Id = %q, want evt-1", gotHeaders.Get("Webhook-Id"))
	}
	if gotHeaders.Get("Webhook-Timestamp") == "" {
		t.Error("Webhook-Timestamp missing")
	}
	if gotHeaders.Get("X-Webhook-Event-Type") != "test.event" {
		t.Errorf("event type header = %q", gotHeaders.Get("X-Webhook-Event-Type"))
	}
}

func TestDeliverRetryOn5xx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	rs := &fakeResultStore{}
	d := newTestDispatcher(rs, 8)
	// 2 prior attempts -> this is attempt 3, below max (8) -> retry.
	if err := d.Deliver(context.Background(), leased(srv.URL, 2)); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if len(rs.calls) != 1 || rs.calls[0].method != "retry" {
		t.Fatalf("expected one 'retry' call, got %+v", rs.calls)
	}
	c := rs.calls[0]
	if c.attempt != 3 {
		t.Fatalf("attempt = %d, want 3", c.attempt)
	}
	if c.statusCode == nil || *c.statusCode != 500 {
		t.Fatalf("statusCode = %v, want 500", c.statusCode)
	}
	if !c.next.After(time.Unix(1_700_000_000, 0)) {
		t.Fatalf("next attempt %v not in the future", c.next)
	}
}

func TestDeliverDeadAtMaxAttempts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	rs := &fakeResultStore{}
	d := newTestDispatcher(rs, 3)
	// 2 prior attempts -> this is attempt 3 == max -> dead.
	if err := d.Deliver(context.Background(), leased(srv.URL, 2)); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if len(rs.calls) != 1 || rs.calls[0].method != "dead" {
		t.Fatalf("expected one 'dead' call, got %+v", rs.calls)
	}
	if rs.calls[0].attempt != 3 {
		t.Fatalf("attempt = %d, want 3", rs.calls[0].attempt)
	}
}

func TestDeliverTransportErrorHasNoStatus(t *testing.T) {
	// Point at a closed server to force a transport error.
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := srv.URL
	srv.Close()

	rs := &fakeResultStore{}
	d := newTestDispatcher(rs, 8)
	if err := d.Deliver(context.Background(), leased(url, 0)); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if len(rs.calls) != 1 || rs.calls[0].method != "retry" {
		t.Fatalf("expected one 'retry' call, got %+v", rs.calls)
	}
	if rs.calls[0].statusCode != nil {
		t.Fatalf("statusCode = %v, want nil on transport error", rs.calls[0].statusCode)
	}
}
