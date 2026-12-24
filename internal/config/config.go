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

	"github.com/Vaidehi2502/webhook-delivery/internal/secretbox"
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

	// SecretEncryptionKey is a base64-encoded 32-byte key used to encrypt
	// endpoint signing secrets at rest (AES-256-GCM). When empty, secrets are
	// stored unencrypted, which is refused outside development.
	SecretEncryptionKey string

	// Datastores
	DatabaseURL string
	RedisURL    string

	// Worker
	WorkerConcurrency  int
	WorkerBatchSize    int
	WorkerPollInterval time.Duration
	WorkerMetricsAddr  string // address for the worker's /metrics server

	// AllowPrivateTargets disables the worker's SSRF-safe dialer so deliveries
	// may reach private, loopback and link-local addresses. It exists only for
	// local testing and must never be enabled in production.
	AllowPrivateTargets bool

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
		Env:                 getEnv("WDS_ENV", "development"),
		LogLevel:            getEnv("WDS_LOG_LEVEL", "info"),
		HTTPAddr:            getEnv("WDS_HTTP_ADDR", ":8080"),
		AdminToken:          getEnv("WDS_ADMIN_TOKEN", ""),
		SecretEncryptionKey: getEnv("WDS_SECRET_ENCRYPTION_KEY", ""),
		DatabaseURL:         getEnv("WDS_DATABASE_URL", "postgres://webhook:webhook@localhost:5432/webhook?sslmode=disable"),
		RedisURL:            getEnv("WDS_REDIS_URL", "redis://localhost:6379/0"),
		WorkerMetricsAddr:   getEnv("WDS_WORKER_METRICS_ADDR", ":9091"),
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
	if c.AllowPrivateTargets, err = getBool("WDS_ALLOW_PRIVATE_TARGETS", false); err != nil {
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

// BuildSecretCipher returns the cipher for encrypting signing secrets at rest.
// With a key configured it is AES-256-GCM. With no key it is a passthrough in
// development, and a hard error in production so secrets are never silently
// stored in plaintext there.
func (c Config) BuildSecretCipher() (secretbox.Cipher, error) {
	if c.SecretEncryptionKey == "" {
		if c.Env == "production" {
			return nil, fmt.Errorf("config: WDS_SECRET_ENCRYPTION_KEY is required in production")
		}
		return secretbox.Passthrough{}, nil
	}
	return secretbox.New(c.SecretEncryptionKey)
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

func getBool(key string, def bool) (bool, error) {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return def, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return false, fmt.Errorf("config: %s: %w", key, err)
	}
	return b, nil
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
