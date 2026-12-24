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
	"github.com/Vaidehi2502/webhook-delivery/internal/version"
)

func main() {
	if err := run(); err != nil {
		// run only returns on fatal startup/shutdown errors.
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	log := logging.New(cfg.LogLevel)
	log.Info("starting api",
		"version", version.Version,
		"env", cfg.Env,
		"addr", cfg.HTTPAddr,
	)

	srv := api.New(log)

	httpServer := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	// Run the listener in the background; surface its error on the channel.
	serverErr := make(chan error, 1)
	go func() {
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	// Wait for a fatal server error or a shutdown signal.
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
