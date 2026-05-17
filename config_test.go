package maxidem

import (
	"context"
	"net/http"
	"testing"
	"time"
)

// testStore is a minimal Store implementation for config validation tests.
type testStore struct{}

func (s *testStore) Get(_ context.Context, _ string) (*Response, error) { return nil, nil }
func (s *testStore) Set(_ context.Context, _ string, _ *Response) error { return nil }
func (s *testStore) Delete(_ context.Context, _ string) error           { return nil }

func TestNewConfigDefaults(t *testing.T) {
	// Arrange
	s := &testStore{}

	// Act
	cfg, err := newConfig(WithStore(s))

	// Assert
	if err != nil {
		t.Fatalf("newConfig() returned unexpected error: %v", err)
	}
	if cfg.store != s {
		t.Error("store not set correctly")
	}
	if cfg.ttl != 24*time.Hour {
		t.Errorf("default TTL: got %v, want 24h", cfg.ttl)
	}
	if cfg.lockTTL != 30*time.Second {
		t.Errorf("default LockTTL: got %v, want 30s", cfg.lockTTL)
	}
	if cfg.keyHeader != "Idempotency-Key" {
		t.Errorf("default KeyHeader: got %q, want %q", cfg.keyHeader, "Idempotency-Key")
	}
	if cfg.maxResponseBytes != 1<<20 {
		t.Errorf("default MaxResponseBytes: got %d, want %d", cfg.maxResponseBytes, 1<<20)
	}
	if cfg.cacheable == nil {
		t.Fatal("default Cacheable is nil")
	}
	// Verify Cacheable predicate caches 2xx by default.
	resp2xx := &http.Response{StatusCode: 200}
	if !cfg.cacheable(resp2xx) {
		t.Error("default Cacheable should cache 2xx")
	}
	resp4xx := &http.Response{StatusCode: 404}
	if cfg.cacheable(resp4xx) {
		t.Error("default Cacheable should NOT cache 4xx")
	}
	// Verify Metrics defaults are non-nil (no-op callbacks).
	if cfg.metrics.OnHit == nil || cfg.metrics.OnMiss == nil ||
		cfg.metrics.OnError == nil || cfg.metrics.OnLockContention == nil ||
		cfg.metrics.OnTruncated == nil {
		t.Error("default Metrics callbacks should be non-nil")
	}
}

func TestWithStoreOption(t *testing.T) {
	s1 := &testStore{}
	s2 := &testStore{}

	cfg, err := newConfig(WithStore(s1))
	if err != nil {
		t.Fatalf("newConfig() returned error: %v", err)
	}
	if cfg.store != s1 {
		t.Error("WithStore did not set the store")
	}

	// Second call overrides
	cfg, err = newConfig(WithStore(s1), WithStore(s2))
	if err != nil {
		t.Fatalf("newConfig() returned error: %v", err)
	}
	if cfg.store != s2 {
		t.Error("second WithStore should override the first")
	}
}

func TestWithTTLOption(t *testing.T) {
	cfg, err := newConfig(WithStore(&testStore{}), WithTTL(5*time.Minute))
	if err != nil {
		t.Fatalf("newConfig() returned error: %v", err)
	}
	if cfg.ttl != 5*time.Minute {
		t.Errorf("TTL: got %v, want 5m", cfg.ttl)
	}
}

func TestWithLockTTLOption(t *testing.T) {
	cfg, err := newConfig(WithStore(&testStore{}), WithLockTTL(10*time.Second))
	if err != nil {
		t.Fatalf("newConfig() returned error: %v", err)
	}
	if cfg.lockTTL != 10*time.Second {
		t.Errorf("LockTTL: got %v, want 10s", cfg.lockTTL)
	}
}

func TestWithCacheableOption(t *testing.T) {
	// Custom predicate that caches 5xx only (contrived, but verifies option).
	only5xx := func(resp *http.Response) bool {
		return resp.StatusCode >= 500 && resp.StatusCode < 600
	}
	cfg, err := newConfig(WithStore(&testStore{}), WithCacheable(only5xx))
	if err != nil {
		t.Fatalf("newConfig() returned error: %v", err)
	}
	if !cfg.cacheable(&http.Response{StatusCode: 500}) {
		t.Error("custom Cacheable should cache 500")
	}
	if cfg.cacheable(&http.Response{StatusCode: 200}) {
		t.Error("custom Cacheable should NOT cache 200")
	}
}

func TestWithKeyHeaderOption(t *testing.T) {
	cfg, err := newConfig(WithStore(&testStore{}), WithKeyHeader("X-Request-Id"))
	if err != nil {
		t.Fatalf("newConfig() returned error: %v", err)
	}
	if cfg.keyHeader != "X-Request-Id" {
		t.Errorf("KeyHeader: got %q, want %q", cfg.keyHeader, "X-Request-Id")
	}
}

func TestWithMaxResponseBytesOption(t *testing.T) {
	// Zero means unlimited
	cfg, err := newConfig(WithStore(&testStore{}), WithMaxResponseBytes(0))
	if err != nil {
		t.Fatalf("newConfig() returned error: %v", err)
	}
	if cfg.maxResponseBytes != 0 {
		t.Errorf("MaxResponseBytes: got %d, want 0", cfg.maxResponseBytes)
	}

	// Custom value
	cfg, err = newConfig(WithStore(&testStore{}), WithMaxResponseBytes(2048))
	if err != nil {
		t.Fatalf("newConfig() returned error: %v", err)
	}
	if cfg.maxResponseBytes != 2048 {
		t.Errorf("MaxResponseBytes: got %d, want 2048", cfg.maxResponseBytes)
	}
}

func TestWithWaitForInProgressOption(t *testing.T) {
	cfg, err := newConfig(WithStore(&testStore{}), WithWaitForInProgress(100*time.Millisecond, 5*time.Second))
	if err != nil {
		t.Fatalf("newConfig() returned error: %v", err)
	}
	if cfg.waitInterval != 100*time.Millisecond {
		t.Errorf("WaitInterval: got %v, want 100ms", cfg.waitInterval)
	}
	if cfg.waitTimeout != 5*time.Second {
		t.Errorf("WaitTimeout: got %v, want 5s", cfg.waitTimeout)
	}
}

func TestWithMetricsOption(t *testing.T) {
	var called string
	custom := MetricsCallback{
		OnHit:  func(key string) { called = "hit:" + key },
		OnMiss: func(key string) {},
	}

	cfg, err := newConfig(WithStore(&testStore{}), WithMetrics(custom))
	if err != nil {
		t.Fatalf("newConfig() returned error: %v", err)
	}
	cfg.metrics.OnHit("key-1")
	if called != "hit:key-1" {
		t.Errorf("Metrics callback not invoked: got %q, want %q", called, "hit:key-1")
	}
}

func TestNewConfigTTLTooSmall(t *testing.T) {
	_, err := newConfig(WithStore(&testStore{}), WithTTL(30*time.Second))
	if err == nil {
		t.Fatal("expected error for TTL < 1min, got nil")
	}
}

func TestNewConfigTTLTooLarge(t *testing.T) {
	_, err := newConfig(WithStore(&testStore{}), WithTTL(31*24*time.Hour))
	if err == nil {
		t.Fatal("expected error for TTL > 30 days, got nil")
	}
}

func TestNewConfigTTLBoundaryValid(t *testing.T) {
	// Exactly at boundaries should pass
	t.Run("1min", func(t *testing.T) {
		_, err := newConfig(WithStore(&testStore{}), WithTTL(1*time.Minute))
		if err != nil {
			t.Errorf("TTL at 1min should be valid, got error: %v", err)
		}
	})
	t.Run("30days", func(t *testing.T) {
		_, err := newConfig(WithStore(&testStore{}), WithTTL(30*24*time.Hour))
		if err != nil {
			t.Errorf("TTL at 30d should be valid, got error: %v", err)
		}
	})
}

func TestNewConfigLockTTLExceedsTTL(t *testing.T) {
	_, err := newConfig(WithStore(&testStore{}), WithTTL(1*time.Minute), WithLockTTL(2*time.Minute))
	if err == nil {
		t.Fatal("expected error for LockTTL > TTL, got nil")
	}
}

func TestNewConfigLockTTLEqualsTTL(t *testing.T) {
	// LockTTL == TTL should be valid
	_, err := newConfig(WithStore(&testStore{}), WithTTL(5*time.Minute), WithLockTTL(5*time.Minute))
	if err != nil {
		t.Errorf("LockTTL equal to TTL should be valid, got error: %v", err)
	}
}

func TestNewConfigMissingStore(t *testing.T) {
	cfg, err := newConfig()
	if err == nil {
		t.Fatalf("expected error for missing store, got config: %+v", cfg)
	}
}

func TestNewConfigWaitIntervalExceedsTimeout(t *testing.T) {
	_, err := newConfig(WithStore(&testStore{}), WithWaitForInProgress(5*time.Second, 1*time.Second))
	if err == nil {
		t.Fatal("expected error for wait interval > timeout, got nil")
	}
}

func TestNewConfigMultipleOptionsCombined(t *testing.T) {
	customCacheable := func(resp *http.Response) bool { return true }
	customMetrics := MetricsCallback{
		OnHit: func(key string) {},
	}

	cfg, err := newConfig(
		WithStore(&testStore{}),
		WithTTL(10*time.Minute),
		WithLockTTL(60*time.Second),
		WithKeyHeader("X-Idem-Key"),
		WithMaxResponseBytes(500*1024),
		WithCacheable(customCacheable),
		WithMetrics(customMetrics),
	)
	if err != nil {
		t.Fatalf("newConfig() with all options returned error: %v", err)
	}

	if cfg.store == nil {
		t.Error("store nil after combined options")
	}
	if cfg.ttl != 10*time.Minute {
		t.Errorf("TTL: got %v, want 10m", cfg.ttl)
	}
	if cfg.lockTTL != 60*time.Second {
		t.Errorf("LockTTL: got %v, want 60s", cfg.lockTTL)
	}
	if cfg.keyHeader != "X-Idem-Key" {
		t.Errorf("KeyHeader: got %q, want X-Idem-Key", cfg.keyHeader)
	}
	if cfg.maxResponseBytes != 500*1024 {
		t.Errorf("MaxResponseBytes: got %d, want 512000", cfg.maxResponseBytes)
	}
	if cfg.cacheable == nil {
		t.Fatal("Cacheable nil after combined options")
	}
}
