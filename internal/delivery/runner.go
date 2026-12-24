package delivery

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/Vaidehi2502/webhook-delivery/internal/store"
)

// QueueStore is the queue access the runner needs.
type QueueStore interface {
	LeaseDue(ctx context.Context, batch int) ([]store.LeasedDelivery, error)
	ReclaimExpired(ctx context.Context, leaseTimeout time.Duration) (int64, error)
}

// Runner polls the delivery queue and dispatches due deliveries with bounded
// concurrency, reclaiming stuck in_flight rows between polls.
type Runner struct {
	store        QueueStore
	dispatcher   *Dispatcher
	log          *slog.Logger
	concurrency  int
	batchSize    int
	pollInterval time.Duration
	leaseTimeout time.Duration
}

// RunnerConfig configures a Runner.
type RunnerConfig struct {
	Store        QueueStore
	Dispatcher   *Dispatcher
	Log          *slog.Logger
	Concurrency  int
	BatchSize    int
	PollInterval time.Duration
	LeaseTimeout time.Duration
}

// NewRunner builds a Runner, filling defaults.
func NewRunner(cfg RunnerConfig) *Runner {
	r := &Runner{
		store:        cfg.Store,
		dispatcher:   cfg.Dispatcher,
		log:          cfg.Log,
		concurrency:  cfg.Concurrency,
		batchSize:    cfg.BatchSize,
		pollInterval: cfg.PollInterval,
		leaseTimeout: cfg.LeaseTimeout,
	}
	if r.concurrency < 1 {
		r.concurrency = 1
	}
	if r.batchSize < 1 {
		r.batchSize = 1
	}
	if r.pollInterval <= 0 {
		r.pollInterval = time.Second
	}
	return r
}

// Run polls until ctx is cancelled, then drains in-flight dispatches and
// returns.
func (r *Runner) Run(ctx context.Context) {
	r.log.Info("delivery runner started",
		slog.Int("concurrency", r.concurrency),
		slog.Int("batch_size", r.batchSize),
		slog.Duration("poll_interval", r.pollInterval),
	)
	ticker := time.NewTicker(r.pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			r.log.Info("delivery runner stopping")
			return
		case <-ticker.C:
			r.reclaim(ctx)
			r.drain(ctx)
		}
	}
}

// reclaim returns expired in_flight deliveries to pending.
func (r *Runner) reclaim(ctx context.Context) {
	n, err := r.store.ReclaimExpired(ctx, r.leaseTimeout)
	if err != nil {
		r.log.Error("reclaim expired failed", "error", err)
		return
	}
	if n > 0 {
		r.log.Warn("reclaimed stuck deliveries", slog.Int64("count", n))
	}
}

// drain leases and dispatches batches until the queue is empty or ctx is done.
func (r *Runner) drain(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		batch, err := r.store.LeaseDue(ctx, r.batchSize)
		if err != nil {
			r.log.Error("lease due failed", "error", err)
			return
		}
		if len(batch) == 0 {
			return
		}
		r.dispatchBatch(ctx, batch)

		// A short batch means the queue is drained for now; wait for the next
		// tick rather than busy-looping.
		if len(batch) < r.batchSize {
			return
		}
	}
}

// dispatchBatch delivers a batch concurrently, bounded by r.concurrency, and
// waits for all of them to complete.
func (r *Runner) dispatchBatch(ctx context.Context, batch []store.LeasedDelivery) {
	sem := make(chan struct{}, r.concurrency)
	var wg sync.WaitGroup
	for _, ld := range batch {
		wg.Add(1)
		sem <- struct{}{}
		go func(ld store.LeasedDelivery) {
			defer wg.Done()
			defer func() { <-sem }()
			if err := r.dispatcher.Deliver(ctx, ld); err != nil {
				// Persisting the outcome failed; the reaper will reclaim the
				// in_flight row and it will be retried.
				r.log.Error("record delivery outcome failed",
					slog.String("delivery_id", ld.DeliveryID),
					"error", err,
				)
			}
		}(ld)
	}
	wg.Wait()
}
