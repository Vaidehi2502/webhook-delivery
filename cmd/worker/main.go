// Command worker runs the delivery worker for the webhook delivery service.
//
// M0 provides the process lifecycle only: a poll loop skeleton with graceful
// shutdown. Leasing, delivery, backoff and the DLQ are added in M3.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Vaidehi2502/webhook-delivery/internal/config"
	"github.com/Vaidehi2502/webhook-delivery/internal/logging"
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
		"poll_interval", cfg.WorkerPollInterval.String(),
	)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	ticker := time.NewTicker(cfg.WorkerPollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			log.Info("shutdown signal received, draining")
			// M3: wait for in-flight deliveries to finish here.
			log.Info("worker stopped cleanly")
			return nil
		case <-ticker.C:
			// M3: lease a batch of due deliveries and dispatch them.
			log.Debug("poll tick (no-op until M3)")
		}
	}
}
