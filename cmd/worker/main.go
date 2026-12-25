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
	"github.com/Vaidehi2502/webhook-delivery/internal/metrics"
	"github.com/Vaidehi2502/webhook-delivery/internal/safedial"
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
		logging.New("info").Error("load config", "error", err)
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

	cipher, err := cfg.BuildSecretCipher()
	if err != nil {
		log.Error("build secret cipher", "error", err)
		return err
	}
	if cfg.SecretEncryptionKey == "" {
		log.Warn("WDS_SECRET_ENCRYPTION_KEY is not set; signing secrets are stored unencrypted")
	}
	db.UseSecretCipher(cipher)

	// The SSRF-safe transport re-checks every resolved IP at connect time,
	// blocking private, loopback and link-local targets (DNS-rebinding included).
	// The escape hatch is for local testing only and is loudly logged.
	var transport http.RoundTripper = safedial.NewTransport(cfg.DeliveryTimeout)
	if cfg.AllowPrivateTargets {
		log.Warn("WDS_ALLOW_PRIVATE_TARGETS is set; SSRF protection is DISABLED (do not use in production)")
		transport = http.DefaultTransport
	}
	client := &http.Client{
		Timeout:   cfg.DeliveryTimeout,
		Transport: transport,
	}

	mx := metrics.New(db, log)

	dispatcher := delivery.NewDispatcher(delivery.Config{
		Client:      client,
		Store:       db,
		Log:         log,
		Signer:      delivery.HMACSigner{},
		Recorder:    mx,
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

	// Serve Prometheus metrics for the worker process.
	metricsSrv := &http.Server{
		Addr:              cfg.WorkerMetricsAddr,
		Handler:           metricsMux(mx.Handler()),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		log.Info("metrics server listening", "addr", cfg.WorkerMetricsAddr)
		if err := metricsSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("metrics server failed", "error", err)
		}
	}()
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = metricsSrv.Shutdown(shutdownCtx)
	}()

	runner.Run(ctx) // blocks until ctx is cancelled, then drains
	log.Info("worker stopped cleanly")
	return nil
}

// metricsMux serves the metrics handler at /metrics.
func metricsMux(h http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", h)
	return mux
}
