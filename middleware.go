package maxidem

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"
)

// Middleware provides idempotent request processing for net/http handlers.
// It intercepts requests with an Idempotency-Key header, caches responses,
// and replays them for retry requests with matching fingerprints.
//
// Use New() to create and configure a Middleware instance.
type Middleware struct {
	cfg *config
}

// New creates a new Middleware with the given options.
// At minimum, WithStore must be provided. Returns an error if validation fails.
func New(opts ...Option) (*Middleware, error) {
	cfg, err := newConfig(opts...)
	if err != nil {
		return nil, err
	}
	return &Middleware{cfg: cfg}, nil
}

// Handler wraps an http.Handler with idempotency middleware logic.
// It implements the full state machine:
//
//	No Idempotency-Key → passthrough
//	Key present, not in store → lock → execute handler → cache response → unlock → return
//	Key present, in store, fingerprint match → replay cached response
//	Key present, in store, fingerprint mismatch → 422 RFC 9457 problem+json
//	Lock contention, fail-fast (default) → 409 RFC 9457 problem+json
//	Lock contention, wait-in-progress → poll until found or timeout → replay or 504
//	Store error → passthrough + OnError callback
func (m *Middleware) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get(m.cfg.keyHeader)
		if key == "" {
			// No idempotency key — passthrough.
			next.ServeHTTP(w, r)
			return
		}

		// Fingerprint the request.
		fp, bodyBytes, err := fingerprintRequest(r.Method, r.URL.Path, r.Body)
		if err != nil {
			// Body read error — passthrough without caching.
			if bodyBytes != nil {
				r.Body = io.NopCloser(bytes.NewReader(bodyBytes))
			}
			next.ServeHTTP(w, r)
			return
		}
		// Replace body so the handler can read it.
		if bodyBytes != nil {
			r.Body = io.NopCloser(bytes.NewReader(bodyBytes))
		}

		// Check the store for an existing response.
		cached, storeErr := m.cfg.store.Get(r.Context(), key)
		if storeErr != nil {
			// Store error — graceful degradation: execute handler, skip caching.
			m.callOnError(key)
			next.ServeHTTP(w, r)
			return
		}

		if cached != nil {
			// Cached entry exists.
			if cached.Fingerprint != fp {
				// Fingerprint mismatch — 422.
				writeProblemJSON(w, ProblemDetail{
					Type:   "https://github.com/LeninGR/maxidem/problems/fingerprint-mismatch",
					Title:  "Fingerprint Mismatch",
					Status: http.StatusUnprocessableEntity,
					Detail: "The request body differs from the original request for this idempotency key.",
				})
				return
			}
			// Replay cached response.
			m.callOnHit(key)
			replayResponse(w, cached)
			return
		}

		// Key not found — first request. Try to acquire a lock.
		token, tokenErr := NewUUIDv7Token()
		if tokenErr != nil {
			// Token generation failed — passthrough without caching.
			m.callOnError(key)
			next.ServeHTTP(w, r)
			return
		}

		locker, hasLocker := m.cfg.store.(Locker)
		if !hasLocker {
			// No Locker implementation — execute handler, cache, respond.
			m.callOnMiss(key)
			rec := &responseRecorder{}
			next.ServeHTTP(rec, r)
			m.cacheAndRespond(w, rec, key, fp, r)
			return
		}

		// Attempt to acquire the lock.
		lockErr := locker.Lock(r.Context(), key, token)
		if lockErr != nil {
			if errors.Is(lockErr, ErrConflict) {
				// Lock contention.
				m.callOnLockContention(key)

				// Wait-in-progress mode?
				if m.cfg.waitInterval > 0 && m.cfg.waitTimeout > 0 {
					m.waitAndReplay(w, r, key, token, locker)
					return
				}

				// Fail-fast mode (default).
				writeProblemJSON(w, ProblemDetail{
					Type:   "https://github.com/LeninGR/maxidem/problems/conflict",
					Title:  "Conflict",
					Status: http.StatusConflict,
					Detail: "A request with this idempotency key is already in progress.",
				})
				return
			}
			// Unexpected lock error — passthrough.
			m.callOnError(key)
			next.ServeHTTP(w, r)
			return
		}

		// Lock acquired — execute handler.
		defer func() {
			_ = locker.Unlock(r.Context(), key, token)
		}()

		m.callOnMiss(key)
		rec := &responseRecorder{}
		next.ServeHTTP(rec, r)
		m.cacheAndRespond(w, rec, key, fp, r)
	})
}

// waitAndReplay polls the store until a response appears or a timeout is reached.
// It is used in wait-in-progress concurrency mode.
func (m *Middleware) waitAndReplay(w http.ResponseWriter, r *http.Request, key, token string, locker Locker) {
	deadline := time.After(m.cfg.waitTimeout)
	ticker := time.NewTicker(m.cfg.waitInterval)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			writeProblemJSON(w, ProblemDetail{
				Type:   "https://github.com/LeninGR/maxidem/problems/cancelled",
				Title:  "Request Cancelled",
				Status: 499,
				Detail: "The client cancelled the request while waiting for an in-progress request.",
			})
			return
		case <-deadline:
			writeProblemJSON(w, ProblemDetail{
				Type:   "https://github.com/LeninGR/maxidem/problems/timeout",
				Title:  "Gateway Timeout",
				Status: http.StatusGatewayTimeout,
				Detail: "Timed out waiting for the in-progress request to complete.",
			})
			return
		case <-ticker.C:
			cached, err := m.cfg.store.Get(r.Context(), key)
			if err != nil {
				m.callOnError(key)
				continue // Retry on transient store errors.
			}
			if cached != nil {
				m.callOnHit(key)
				replayResponse(w, cached)
				return
			}
			// Not found yet — keep polling.
		}
	}
}

// cacheAndRespond stores the response in the cache and writes it to the client.
// It applies the Cacheable predicate and truncation before caching.
func (m *Middleware) cacheAndRespond(w http.ResponseWriter, rec *responseRecorder, key, fp string, r *http.Request) {
	// Build a synthetic *http.Response for the Cacheable predicate.
	body := rec.body.Bytes()
	synthResp := &http.Response{
		StatusCode: rec.statusCode,
		Header:     rec.header,
		Body:       io.NopCloser(bytes.NewReader(body)),
	}

	if m.cfg.cacheable(synthResp) {
		cachedBody := body
		truncated := false

		if m.cfg.maxResponseBytes > 0 && int64(len(cachedBody)) > m.cfg.maxResponseBytes {
			cachedBody = cachedBody[:m.cfg.maxResponseBytes]
			truncated = true
			m.callOnTruncated(key)
		}

		header := make(http.Header)
		if rec.header != nil {
			for k, vs := range rec.header {
				header[k] = append(header[k], vs...)
			}
		}

		cached := &Response{
			Status:      rec.statusCode,
			Header:      header,
			Body:        cachedBody,
			Fingerprint: fp,
			Truncated:   truncated,
			CreatedAt:   time.Now(),
		}

		if err := m.cfg.store.Set(r.Context(), key, cached); err != nil {
			m.callOnError(key)
		}
	}

	// Write the full (untruncated) response to the client.
	if rec.header != nil {
		for k, vs := range rec.header {
			for _, v := range vs {
				w.Header().Add(k, v)
			}
		}
	}
	if rec.statusCode > 0 {
		w.WriteHeader(rec.statusCode)
	} else {
		w.WriteHeader(http.StatusOK)
	}
	if len(body) > 0 {
		w.Write(body)
	}
}

// responseRecorder captures an HTTP response written by a handler.
// It implements http.ResponseWriter by recording status, headers, and body
// without forwarding to another writer.
type responseRecorder struct {
	statusCode  int
	header      http.Header
	body        bytes.Buffer
	wroteHeader bool
}

// Header returns the response header map, creating one if nil.
func (r *responseRecorder) Header() http.Header {
	if r.header == nil {
		r.header = make(http.Header)
	}
	return r.header
}

// WriteHeader records the status code. Only the first call is honored.
func (r *responseRecorder) WriteHeader(statusCode int) {
	if r.wroteHeader {
		return
	}
	r.statusCode = statusCode
	r.wroteHeader = true
}

// Write appends data to the body. If WriteHeader has not been called,
// it defaults to 200 OK.
func (r *responseRecorder) Write(data []byte) (int, error) {
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK)
	}
	return r.body.Write(data)
}

// ── Callback helpers (nil-safe) ──────────────────────────────────────────

func (m *Middleware) callOnHit(key string) {
	if m.cfg.metrics.OnHit != nil {
		m.cfg.metrics.OnHit(key)
	}
}

func (m *Middleware) callOnMiss(key string) {
	if m.cfg.metrics.OnMiss != nil {
		m.cfg.metrics.OnMiss(key)
	}
}

func (m *Middleware) callOnError(key string) {
	if m.cfg.metrics.OnError != nil {
		m.cfg.metrics.OnError(key)
	}
}

func (m *Middleware) callOnLockContention(key string) {
	if m.cfg.metrics.OnLockContention != nil {
		m.cfg.metrics.OnLockContention(key)
	}
}

func (m *Middleware) callOnTruncated(key string) {
	if m.cfg.metrics.OnTruncated != nil {
		m.cfg.metrics.OnTruncated(key)
	}
}

// ── Helpers ───────────────────────────────────────────────────────────────

// writeProblemJSON writes an RFC 9457 Problem Detail as a JSON response.
func writeProblemJSON(w http.ResponseWriter, pd ProblemDetail) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(pd.Status)
	_ = json.NewEncoder(w).Encode(pd)
}

// replayResponse writes a cached Response back to the client.
// It sets Idempotency-Replayed: true and copies all cached headers.
func replayResponse(w http.ResponseWriter, cached *Response) {
	// Copy cached headers to the response writer.
	for k, vs := range cached.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	// Set middleware-specific headers (after cached headers to override).
	w.Header().Set("Idempotency-Replayed", "true")
	if cached.Truncated {
		w.Header().Set("X-Idempotent-Truncated", "true")
	}
	w.WriteHeader(cached.Status)
	if len(cached.Body) > 0 {
		w.Write(cached.Body)
	}
}
