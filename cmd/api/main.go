// Command api runs the HTTP server for the webhook delivery service.
package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Vaidehi2502/webhook-delivery/internal/api"
	"github.com/Vaidehi2502/webhook-delivery/internal/config"
	"github.com/Vaidehi2502/webhook-delivery/internal/logging"
	"github.com/Vaidehi2502/webhook-delivery/internal/metrics"
	"github.com/Vaidehi2502/webhook-delivery/internal/redisx"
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
	log.Info("starting api",
		"version", version.Version,
		"env", cfg.Env,
		"addr", cfg.HTTPAddr,
	)
	if cfg.AdminToken == "" {
		log.Warn("WDS_ADMIN_TOKEN is not set; admin endpoints are disabled")
	}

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

	rdb, err := redisx.Connect(startupCtx, cfg.RedisURL)
	if err != nil {
		log.Error("connect redis", "error", err)
		return err
	}
	defer func() { _ = rdb.Close() }()

	mx := metrics.New(db, log)

	srv := api.New(api.Deps{
		Log:        log,
		Tenants:    db,
		Keys:       db,
		Endpoints:  db,
		Events:     db,
		Deliveries: db,
		AdminToken: cfg.AdminToken,
		Metrics:    mx.Handler(),
		Checks: []api.ReadinessCheck{
			{Name: "postgres", Check: db.Ping},
			{Name: "redis", Check: rdb.Ping},
		},
	})

	httpServer := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	serverErr := make(chan error, 1)
	go func() {
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	select {
	case err := <-serverErr:
		log.Error("http server failed", "error", err)
		return err
	case <-ctx.Done():
		log.Info("shutdown signal received")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()

	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		log.Error("graceful shutdown failed", "error", err)
		return err
	}
	log.Info("api stopped cleanly")
	return nil
}
