// Command worker runs the delivery worker for the webhook delivery service.
//
// It leases due deliveries from Postgres, posts them to tenant endpoints, and
// drives retries, backoff and the dead-letter queue.
package main

import (
	"context"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Vaidehi2502/webhook-delivery/internal/config"
	"github.com/Vaidehi2502/webhook-delivery/internal/delivery"
	"github.com/Vaidehi2502/webhook-delivery/internal/logging"
	"github.com/Vaidehi2502/webhook-delivery/internal/store"
	"github.com/Vaidehi2502/webhook-delivery/internal/version"
)

func main() {
	if err := run(); err != nil {
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	log := logging.New(cfg.LogLevel)
	log.Info("starting worker",
		"version", version.Version,
		"env", cfg.Env,
		"concurrency", cfg.WorkerConcurrency,
		"batch_size", cfg.WorkerBatchSize,
		"max_attempts", cfg.MaxAttempts,
	)

	startupCtx, cancelStartup := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancelStartup()

	db, err := store.Connect(startupCtx, cfg.DatabaseURL)
	if err != nil {
		log.Error("connect postgres", "error", err)
		return err
	}
	defer db.Close()

	// M4 replaces this client's transport with an SSRF-safe dialer.
	client := &http.Client{Timeout: cfg.DeliveryTimeout}

	dispatcher := delivery.NewDispatcher(delivery.Config{
		Client:      client,
		Store:       db,
		Log:         log,
		MaxAttempts: cfg.MaxAttempts,
		BackoffBase: cfg.BackoffBase,
		BackoffCap:  cfg.BackoffCap,
	})

	runner := delivery.NewRunner(delivery.RunnerConfig{
		Store:        db,
		Dispatcher:   dispatcher,
		Log:          log,
		Concurrency:  cfg.WorkerConcurrency,
		BatchSize:    cfg.WorkerBatchSize,
		PollInterval: cfg.WorkerPollInterval,
		LeaseTimeout: cfg.LeaseTimeout,
	})

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	runner.Run(ctx) // blocks until ctx is cancelled, then drains
	log.Info("worker stopped cleanly")
	return nil
}
