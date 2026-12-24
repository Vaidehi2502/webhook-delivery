// Package config loads service configuration from the environment.
//
// Every setting has a safe local default so the binaries start with no
// configuration during development; production deployments override via env.
package config

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

// Config is the fully-resolved configuration shared by the api and worker.
type Config struct {
	// Service
	Env      string // "development" | "staging" | "production"
	LogLevel string // "debug" | "info" | "warn" | "error"

	// HTTP (api)
	HTTPAddr        string
	ShutdownTimeout time.Duration

	// AdminToken authorizes bootstrap operations (creating tenants and their
	// API keys). When empty, admin endpoints are disabled.
	AdminToken string

	// Datastores
	DatabaseURL string
	RedisURL    string

	// Worker
	WorkerConcurrency  int
	WorkerBatchSize    int
	WorkerPollInterval time.Duration

	// Delivery
	DeliveryTimeout time.Duration // per-attempt HTTP timeout
	MaxAttempts     int           // attempts before a delivery is dead-lettered
	BackoffBase     time.Duration // first retry delay (before jitter)
	BackoffCap      time.Duration // ceiling for the exponential delay
	LeaseTimeout    time.Duration // in_flight rows older than this are reclaimed
}

// Load reads configuration from environment variables, applying defaults.
// It returns an error only when a provided value cannot be parsed.
func Load() (Config, error) {
	c := Config{
		Env:         getEnv("WDS_ENV", "development"),
		LogLevel:    getEnv("WDS_LOG_LEVEL", "info"),
		HTTPAddr:    getEnv("WDS_HTTP_ADDR", ":8080"),
		AdminToken:  getEnv("WDS_ADMIN_TOKEN", ""),
		DatabaseURL: getEnv("WDS_DATABASE_URL", "postgres://webhook:webhook@localhost:5432/webhook?sslmode=disable"),
		RedisURL:    getEnv("WDS_REDIS_URL", "redis://localhost:6379/0"),
	}

	var err error
	if c.ShutdownTimeout, err = getDuration("WDS_SHUTDOWN_TIMEOUT", 15*time.Second); err != nil {
		return Config{}, err
	}
	if c.WorkerPollInterval, err = getDuration("WDS_WORKER_POLL_INTERVAL", time.Second); err != nil {
		return Config{}, err
	}
	if c.WorkerConcurrency, err = getInt("WDS_WORKER_CONCURRENCY", 8); err != nil {
		return Config{}, err
	}
	if c.WorkerBatchSize, err = getInt("WDS_WORKER_BATCH_SIZE", 50); err != nil {
		return Config{}, err
	}
	if c.DeliveryTimeout, err = getDuration("WDS_DELIVERY_TIMEOUT", 10*time.Second); err != nil {
		return Config{}, err
	}
	if c.MaxAttempts, err = getInt("WDS_MAX_ATTEMPTS", 8); err != nil {
		return Config{}, err
	}
	if c.BackoffBase, err = getDuration("WDS_BACKOFF_BASE", time.Second); err != nil {
		return Config{}, err
	}
	if c.BackoffCap, err = getDuration("WDS_BACKOFF_CAP", time.Hour); err != nil {
		return Config{}, err
	}
	if c.LeaseTimeout, err = getDuration("WDS_LEASE_TIMEOUT", 2*time.Minute); err != nil {
		return Config{}, err
	}

	return c, nil
}

func getEnv(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func getInt(key string, def int) (int, error) {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("config: %s: %w", key, err)
	}
	return n, nil
}

func getDuration(key string, def time.Duration) (time.Duration, error) {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("config: %s: %w", key, err)
	}
	return d, nil
}
