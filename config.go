package maxidem

import (
	"fmt"
	"net/http"
	"time"
)

// config holds the middleware configuration. It is unexported;
// use functional options to construct it via newConfig.
type config struct {
	store            Store
	ttl              time.Duration
	lockTTL          time.Duration
	cacheable        func(*http.Response) bool
	keyHeader        string
	maxResponseBytes int64
	waitInterval     time.Duration
	waitTimeout      time.Duration
	metrics          MetricsCallback
}

// Option is a functional option for configuring the middleware.
type Option func(*config)

// Default configuration values.
const (
	defaultTTL              = 24 * time.Hour
	defaultLockTTL          = 30 * time.Second
	defaultKeyHeader        = "Idempotency-Key"
	defaultMaxResponseBytes = 1 << 20 // 1 MiB
)

// defaultCacheable is the default predicate: caches 2xx responses only.
func defaultCacheable(resp *http.Response) bool {
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

// WithStore sets the Store backend. This option is required.
func WithStore(s Store) Option {
	return func(c *config) {
		c.store = s
	}
}

// WithTTL sets the time-to-live for cached idempotency responses.
// Must be between 1 minute and 30 days. Default is 24 hours.
func WithTTL(d time.Duration) Option {
	return func(c *config) {
		c.ttl = d
	}
}

// WithLockTTL sets the maximum time a lock can be held for an in-progress request.
// Must not exceed TTL. Default is 30 seconds.
func WithLockTTL(d time.Duration) Option {
	return func(c *config) {
		c.lockTTL = d
	}
}

// WithCacheable sets the predicate that determines which responses to cache.
// Default caches responses with 2xx status codes.
func WithCacheable(fn func(*http.Response) bool) Option {
	return func(c *config) {
		c.cacheable = fn
	}
}

// WithKeyHeader sets the HTTP header name used for the idempotency key.
// Default is "Idempotency-Key".
func WithKeyHeader(h string) Option {
	return func(c *config) {
		c.keyHeader = h
	}
}

// WithMaxResponseBytes sets the maximum response body size (in bytes) to cache.
// Bodies exceeding this limit are truncated. Zero means unlimited.
// Default is 1 MiB (1048576 bytes).
func WithMaxResponseBytes(n int64) Option {
	return func(c *config) {
		c.maxResponseBytes = n
	}
}

// WithWaitForInProgress enables wait-in-progress mode for concurrent requests.
// When enabled, conflicting requests poll the store at the given interval
// until the first request completes or the timeout is reached.
// Interval must not exceed timeout.
func WithWaitForInProgress(interval, timeout time.Duration) Option {
	return func(c *config) {
		c.waitInterval = interval
		c.waitTimeout = timeout
	}
}

// WithMetrics sets the MetricsCallback for observability hooks.
// Default is a no-op callback (all functions are no-ops).
func WithMetrics(m MetricsCallback) Option {
	return func(c *config) {
		c.metrics = m
	}
}

// newConfig creates a validated *config from functional options.
// Returns an error if validation fails (missing store, invalid TTL, etc.).
func newConfig(opts ...Option) (*config, error) {
	cfg := &config{
		ttl:              defaultTTL,
		lockTTL:          defaultLockTTL,
		keyHeader:        defaultKeyHeader,
		maxResponseBytes: defaultMaxResponseBytes,
		cacheable:        defaultCacheable,
		metrics:          NewMetricsCallback(),
	}

	for _, opt := range opts {
		opt(cfg)
	}

	// Validation
	if cfg.store == nil {
		return nil, fmt.Errorf("store is required")
	}

	minTTL := 1 * time.Minute
	maxTTL := 30 * 24 * time.Hour
	if cfg.ttl < minTTL {
		return nil, fmt.Errorf("ttl must be at least 1 minute, got %v", cfg.ttl)
	}
	if cfg.ttl > maxTTL {
		return nil, fmt.Errorf("ttl must not exceed 30 days, got %v", cfg.ttl)
	}

	if cfg.lockTTL > cfg.ttl {
		return nil, fmt.Errorf("lock ttl (%v) must not exceed ttl (%v)", cfg.lockTTL, cfg.ttl)
	}

	if cfg.waitInterval > 0 && cfg.waitTimeout > 0 && cfg.waitInterval > cfg.waitTimeout {
		return nil, fmt.Errorf("wait interval (%v) must not exceed wait timeout (%v)", cfg.waitInterval, cfg.waitTimeout)
	}

	return cfg, nil
}
