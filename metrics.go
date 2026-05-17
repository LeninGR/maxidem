package maxidem

// MetricsCallback provides observability hooks for idempotency middleware events.
// Each field is an optional callback invoked with the idempotency key.
// Use NewMetricsCallback() for no-op defaults, or set individual fields
// to integrate with your metrics system (Prometheus, Datadog, etc.).
type MetricsCallback struct {
	// OnHit is called when a cached response is replayed for a retry.
	OnHit func(key string)

	// OnMiss is called when a key is not found and the handler must execute.
	OnMiss func(key string)

	// OnError is called when the store returns an error.
	OnError func(key string)

	// OnLockContention is called when a concurrent request for the same key is detected.
	OnLockContention func(key string)

	// OnTruncated is called when a cached response body is truncated.
	OnTruncated func(key string)
}

// NewMetricsCallback returns a MetricsCallback with all fields set to
// safe no-op functions that do nothing. This is the default when no
// custom metrics are configured.
func NewMetricsCallback() MetricsCallback {
	noop := func(key string) {}
	return MetricsCallback{
		OnHit:            noop,
		OnMiss:           noop,
		OnError:          noop,
		OnLockContention: noop,
		OnTruncated:      noop,
	}
}
