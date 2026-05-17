package maxidem

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// mockStore implements both Store and Locker for integration testing.
type mockStore struct {
	mu        sync.RWMutex
	entries   map[string]*Response
	locks     map[string]string // key → token
	getErr    error
	setErr    error
	lockErr   error
	unlockErr error
}

func newMockStore() *mockStore {
	return &mockStore{
		entries: make(map[string]*Response),
		locks:   make(map[string]string),
	}
}

func (m *mockStore) Get(_ context.Context, key string) (*Response, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.getErr != nil {
		return nil, m.getErr
	}
	resp, ok := m.entries[key]
	if !ok {
		return nil, nil
	}
	// Return a copy so callers don't mutate store internals.
	cpy := *resp
	return &cpy, nil
}

func (m *mockStore) Set(_ context.Context, key string, resp *Response) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.setErr != nil {
		return m.setErr
	}
	cpy := *resp
	m.entries[key] = &cpy
	return nil
}

func (m *mockStore) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.entries, key)
	return nil
}

func (m *mockStore) Lock(_ context.Context, key, token string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lockErr != nil {
		return m.lockErr
	}
	existingToken, locked := m.locks[key]
	if locked {
		if existingToken == token {
			return nil // re-entrant, same token
		}
		return ErrConflict
	}
	m.locks[key] = token
	return nil
}

func (m *mockStore) Unlock(_ context.Context, key, token string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.unlockErr != nil {
		return m.unlockErr
	}
	existingToken, locked := m.locks[key]
	if !locked {
		return nil // already unlocked, no-op
	}
	if existingToken != token {
		return ErrLockMismatch
	}
	delete(m.locks, key)
	return nil
}

func (m *mockStore) lockKey(key, token string) {
	m.mu.Lock()
	m.locks[key] = token
	m.mu.Unlock()
}

func (m *mockStore) unlockKey(key, token string) {
	m.mu.Lock()
	delete(m.locks, key)
	m.mu.Unlock()
}

// fpStr is a test helper that computes a fingerprint from string body.
func fpStr(method, path, body string) string {
	fp, _, _ := fingerprintRequest(method, path, strings.NewReader(body))
	return fp
}

// countingHandler wraps an http.Handler and tracks call count.
type countingHandler struct {
	handler http.Handler
	mu      sync.Mutex
	count   int
}

func (c *countingHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	c.count++
	c.mu.Unlock()
	c.handler.ServeHTTP(w, r)
}

// ---------------------------------------------------------------------------
// Test 1: Passthrough — no Idempotency-Key header
// ---------------------------------------------------------------------------

func TestPassthrough_NoIdempotencyKey(t *testing.T) {
	store := newMockStore()
	m, err := New(WithStore(store))
	if err != nil {
		t.Fatalf("New(): %v", err)
	}

	var called bool
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(200)
		w.Write([]byte("hello"))
	})
	wrapped := m.Handler(handler)

	req := httptest.NewRequest("POST", "/pay", strings.NewReader(`{"amount":100}`))
	// deliberately NO Idempotency-Key header
	rec := httptest.NewRecorder()
	wrapped.ServeHTTP(rec, req)

	if !called {
		t.Error("handler was not called — expected passthrough")
	}
	if rec.Code != 200 {
		t.Errorf("status = %d, want 200", rec.Code)
	}
	if rec.Body.String() != "hello" {
		t.Errorf("body = %q, want %q", rec.Body.String(), "hello")
	}
}

// ---------------------------------------------------------------------------
// Test 2: First request — process and cache
// ---------------------------------------------------------------------------

func TestFirstRequest_ProcessAndCache(t *testing.T) {
	store := newMockStore()
	m, err := New(WithStore(store))
	if err != nil {
		t.Fatalf("New(): %v", err)
	}

	var called bool
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.Header().Set("X-Custom", "value")
		w.WriteHeader(201)
		w.Write([]byte("created"))
	})
	wrapped := m.Handler(handler)

	req := httptest.NewRequest("POST", "/items", strings.NewReader(`{"name":"test"}`))
	req.Header.Set("Idempotency-Key", "key-001")
	rec := httptest.NewRecorder()
	wrapped.ServeHTTP(rec, req)

	// Handler must have executed.
	if !called {
		t.Error("handler was not called on first request")
	}
	if rec.Code != 201 {
		t.Errorf("status = %d, want 201", rec.Code)
	}
	if rec.Body.String() != "created" {
		t.Errorf("body = %q, want %q", rec.Body.String(), "created")
	}

	// Response must be cached in the store.
	cached, err := store.Get(context.Background(), "key-001")
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if cached == nil {
		t.Fatal("store.Get returned nil — response was not cached")
	}
	if cached.Status != 201 {
		t.Errorf("cached status = %d, want 201", cached.Status)
	}
	if string(cached.Body) != "created" {
		t.Errorf("cached body = %q, want %q", cached.Body, "created")
	}
	if cached.Fingerprint == "" {
		t.Error("cached fingerprint is empty")
	}
}

// ---------------------------------------------------------------------------
// Test 3: Retry — replay cached response
// ---------------------------------------------------------------------------

func TestRetry_ReplayCachedResponse(t *testing.T) {
	store := newMockStore()
	m, err := New(WithStore(store))
	if err != nil {
		t.Fatalf("New(): %v", err)
	}

	// Pre-populate the store with a response whose fingerprint matches
	// a POST /items with body {"name":"test"}.
	body := `{"name":"test"}`
	fp := fpStr("POST", "/items", body)
	store.Set(context.Background(), "key-001", &Response{
		Status:      201,
		Header:      http.Header{"X-Custom": []string{"value"}},
		Body:        []byte("created"),
		Fingerprint: fp,
		CreatedAt:   time.Now(),
	})

	var handlerCalled bool
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlerCalled = true
		w.WriteHeader(500)
	})
	wrapped := m.Handler(handler)

	req := httptest.NewRequest("POST", "/items", strings.NewReader(body))
	req.Header.Set("Idempotency-Key", "key-001")
	rec := httptest.NewRecorder()
	wrapped.ServeHTTP(rec, req)

	// Handler must NOT be called — this is a replay.
	if handlerCalled {
		t.Error("handler was called on retry — expected replay from cache")
	}
	if rec.Code != 201 {
		t.Errorf("status = %d, want 201 (cached)", rec.Code)
	}
	if rec.Body.String() != "created" {
		t.Errorf("body = %q, want %q", rec.Body.String(), "created")
	}
	if rec.Header().Get("X-Custom") != "value" {
		t.Errorf("X-Custom = %q, want %q", rec.Header().Get("X-Custom"), "value")
	}
	if rec.Header().Get("Idempotency-Replayed") != "true" {
		t.Error("Idempotency-Replayed header missing or not 'true'")
	}
}

// ---------------------------------------------------------------------------
// Test 4: Fingerprint mismatch — 422
// ---------------------------------------------------------------------------

func TestFingerprintMismatch_422(t *testing.T) {
	store := newMockStore()
	m, err := New(WithStore(store))
	if err != nil {
		t.Fatalf("New(): %v", err)
	}

	// Pre-populate with fingerprint for body-A.
	fpA := fpStr("POST", "/pay", `{"amount":100}`)
	store.Set(context.Background(), "key-001", &Response{
		Status:      200,
		Header:      http.Header{},
		Body:        []byte("paid"),
		Fingerprint: fpA,
		CreatedAt:   time.Now(),
	})

	var handlerCalled bool
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlerCalled = true
	})
	wrapped := m.Handler(handler)

	// Send request with body-B → different fingerprint.
	req := httptest.NewRequest("POST", "/pay", strings.NewReader(`{"amount":200}`))
	req.Header.Set("Idempotency-Key", "key-001")
	rec := httptest.NewRecorder()
	wrapped.ServeHTTP(rec, req)

	if handlerCalled {
		t.Error("handler was called on fingerprint mismatch — should return 422 directly")
	}
	if rec.Code != 422 {
		t.Errorf("status = %d, want 422", rec.Code)
	}

	ct := rec.Header().Get("Content-Type")
	if !strings.Contains(ct, "application/problem+json") {
		t.Errorf("Content-Type = %q, want application/problem+json", ct)
	}

	var pd ProblemDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &pd); err != nil {
		t.Fatalf("response body is not valid problem+json: %v", err)
	}
	if pd.Status != 422 {
		t.Errorf("problem status = %d, want 422", pd.Status)
	}
}

// ---------------------------------------------------------------------------
// Test 5: Fail-fast concurrency — 409
// ---------------------------------------------------------------------------

func TestConcurrency_FailFast_409(t *testing.T) {
	store := newMockStore()
	m, err := New(WithStore(store))
	if err != nil {
		t.Fatalf("New(): %v", err)
	}

	// Pre-lock the key to simulate a concurrent in-flight request.
	store.lockKey("key-001", "other-token")

	var handlerCalled bool
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlerCalled = true
	})
	wrapped := m.Handler(handler)

	req := httptest.NewRequest("POST", "/pay", strings.NewReader(`{"amount":100}`))
	req.Header.Set("Idempotency-Key", "key-001")
	rec := httptest.NewRecorder()
	wrapped.ServeHTTP(rec, req)

	if handlerCalled {
		t.Error("handler was called despite lock contention — should return 409")
	}
	if rec.Code != 409 {
		t.Errorf("status = %d, want 409", rec.Code)
	}

	ct := rec.Header().Get("Content-Type")
	if !strings.Contains(ct, "application/problem+json") {
		t.Errorf("Content-Type = %q, want application/problem+json", ct)
	}

	var pd ProblemDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &pd); err != nil {
		t.Fatalf("response body is not valid problem+json: %v", err)
	}
	if pd.Status != 409 {
		t.Errorf("problem status = %d, want 409", pd.Status)
	}
}

// ---------------------------------------------------------------------------
// Test 6: Wait-in-progress — polls then replays
// ---------------------------------------------------------------------------

func TestConcurrency_WaitInProgress_Replays(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping wait-in-progress integration test in short mode")
	}

	store := newMockStore()
	m, err := New(
		WithStore(store),
		WithWaitForInProgress(10*time.Millisecond, 500*time.Millisecond),
	)
	if err != nil {
		t.Fatalf("New(): %v", err)
	}

	// Pre-lock the key.
	store.lockKey("key-001", "first-token")

	var handlerCalled bool
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlerCalled = true
	})
	wrapped := m.Handler(handler)

	body := `{"amount":100}`
	fp := fpStr("POST", "/pay", body)

	// Launch the request in a goroutine (it will poll in wait mode).
	req := httptest.NewRequest("POST", "/pay", strings.NewReader(body))
	req.Header.Set("Idempotency-Key", "key-001")
	rec := httptest.NewRecorder()

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		wrapped.ServeHTTP(rec, req)
	}()

	// Simulate first request completing after a short delay.
	time.Sleep(50 * time.Millisecond)
	store.Set(context.Background(), "key-001", &Response{
		Status:      200,
		Header:      http.Header{},
		Body:        []byte("processed"),
		Fingerprint: fp,
		CreatedAt:   time.Now(),
	})
	store.unlockKey("key-001", "first-token")

	wg.Wait()

	if handlerCalled {
		t.Error("handler was called during wait — should replay from cache")
	}
	if rec.Code != 200 {
		t.Errorf("status = %d, want 200", rec.Code)
	}
	if rec.Body.String() != "processed" {
		t.Errorf("body = %q, want %q", rec.Body.String(), "processed")
	}
	if rec.Header().Get("Idempotency-Replayed") != "true" {
		t.Error("Idempotency-Replayed header missing or not 'true'")
	}
}

// ---------------------------------------------------------------------------
// Test 7: Store error — passthrough and OnError
// ---------------------------------------------------------------------------

func TestStoreError_PassthroughAndOnError(t *testing.T) {
	store := newMockStore()
	store.getErr = errors.New("store is down")

	var onErrorCalled string
	metrics := NewMetricsCallback()
	metrics.OnError = func(key string) {
		onErrorCalled = key
	}

	m, err := New(
		WithStore(store),
		WithMetrics(metrics),
	)
	if err != nil {
		t.Fatalf("New(): %v", err)
	}

	var handlerCalled bool
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlerCalled = true
		w.WriteHeader(200)
		w.Write([]byte("ok"))
	})
	wrapped := m.Handler(handler)

	req := httptest.NewRequest("POST", "/pay", strings.NewReader(`{"amount":100}`))
	req.Header.Set("Idempotency-Key", "key-001")
	rec := httptest.NewRecorder()
	wrapped.ServeHTTP(rec, req)

	// Handler must execute (graceful degradation).
	if !handlerCalled {
		t.Error("handler was NOT called on store error — should passthrough")
	}
	if rec.Code != 200 {
		t.Errorf("status = %d, want 200", rec.Code)
	}
	if rec.Body.String() != "ok" {
		t.Errorf("body = %q, want %q", rec.Body.String(), "ok")
	}

	// OnError must have been called.
	if onErrorCalled != "key-001" {
		t.Errorf("OnError called with %q, want %q", onErrorCalled, "key-001")
	}
}

// ---------------------------------------------------------------------------
// Test 8: Custom key header
// ---------------------------------------------------------------------------

func TestCustomKeyHeader(t *testing.T) {
	store := newMockStore()
	m, err := New(
		WithStore(store),
		WithKeyHeader("X-Idempotency-Key"),
	)
	if err != nil {
		t.Fatalf("New(): %v", err)
	}

	var handlerCalled bool
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlerCalled = true
		w.WriteHeader(200)
	})
	wrapped := m.Handler(handler)

	// Send with the custom header.
	req := httptest.NewRequest("POST", "/pay", strings.NewReader(`{"amount":100}`))
	req.Header.Set("X-Idempotency-Key", "key-001")
	rec := httptest.NewRecorder()
	wrapped.ServeHTTP(rec, req)

	if !handlerCalled {
		t.Error("handler was not called — expected first request processing")
	}
	if rec.Code != 200 {
		t.Errorf("status = %d, want 200", rec.Code)
	}

	// Verify that the default header is NOT recognized.
	req2 := httptest.NewRequest("POST", "/pay", strings.NewReader(`{"amount":200}`))
	req2.Header.Set("Idempotency-Key", "key-002")
	rec2 := httptest.NewRecorder()
	wrapped.ServeHTTP(rec2, req2)

	if rec2.Code != 200 {
		t.Errorf("status = %d, want 200 (passthrough for default header)", rec2.Code)
	}
	// key-002 should NOT be cached because the custom header wasn't set.
	cached, _ := store.Get(context.Background(), "key-002")
	if cached != nil {
		t.Error("key-002 was cached via default header — should only use custom header")
	}
}

// ---------------------------------------------------------------------------
// Test 9: Response truncation
// ---------------------------------------------------------------------------

func TestResponseTruncation(t *testing.T) {
	store := newMockStore()
	m, err := New(
		WithStore(store),
		WithMaxResponseBytes(10), // small limit to force truncation
	)
	if err != nil {
		t.Fatalf("New(): %v", err)
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		w.Write([]byte("this is a long response body that exceeds 10 bytes"))
	})
	wrapped := m.Handler(handler)

	req := httptest.NewRequest("POST", "/items", strings.NewReader(`{"x":1}`))
	req.Header.Set("Idempotency-Key", "key-001")
	rec := httptest.NewRecorder()
	wrapped.ServeHTTP(rec, req)

	// The client gets the FULL response from the handler (truncation only affects cache).
	if rec.Code != 200 {
		t.Errorf("status = %d, want 200", rec.Code)
	}

	// Check the cached response is truncated.
	cached, err := store.Get(context.Background(), "key-001")
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if cached == nil {
		t.Fatal("response was not cached")
	}
	if !cached.Truncated {
		t.Error("cached Truncated flag is false — expected true")
	}
	if len(cached.Body) > 10 {
		t.Errorf("cached body length = %d, want <= 10", len(cached.Body))
	}
}

// ---------------------------------------------------------------------------
// Test 9a: Truncation — replayed response
// ---------------------------------------------------------------------------

func TestResponseTruncation_Replayed(t *testing.T) {
	store := newMockStore()
	m, err := New(
		WithStore(store),
		WithMaxResponseBytes(10),
	)
	if err != nil {
		t.Fatalf("New(): %v", err)
	}

	// Pre-populate with a truncated response.
	body := `{"x":1}`
	fp := fpStr("POST", "/items", body)
	store.Set(context.Background(), "key-001", &Response{
		Status:      200,
		Header:      http.Header{},
		Body:        []byte("0123456789"), // exactly 10 bytes
		Fingerprint: fp,
		Truncated:   true,
		CreatedAt:   time.Now(),
	})

	var handlerCalled bool
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlerCalled = true
	})
	wrapped := m.Handler(handler)

	req := httptest.NewRequest("POST", "/items", strings.NewReader(body))
	req.Header.Set("Idempotency-Key", "key-001")
	rec := httptest.NewRecorder()
	wrapped.ServeHTTP(rec, req)

	if handlerCalled {
		t.Error("handler was called on replay")
	}
	if rec.Header().Get("X-Idempotent-Truncated") != "true" {
		t.Error("X-Idempotent-Truncated header missing or not 'true' on replay")
	}
	if rec.Header().Get("Idempotency-Replayed") != "true" {
		t.Error("Idempotency-Replayed header missing or not 'true'")
	}
}

// ---------------------------------------------------------------------------
// Test 10: Config validation — missing store
// ---------------------------------------------------------------------------

func TestNew_MissingStore_Error(t *testing.T) {
	m, err := New()
	if err == nil {
		if m != nil {
			t.Error("New() with missing store returned non-nil Middleware")
		}
		t.Fatal("New() with missing store should return error")
	}
}

// ---------------------------------------------------------------------------
// Test 11: First request with empty body — nil body handled
// ---------------------------------------------------------------------------

func TestFirstRequest_EmptyBody(t *testing.T) {
	store := newMockStore()
	m, err := New(WithStore(store))
	if err != nil {
		t.Fatalf("New(): %v", err)
	}

	var called bool
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		// Verify body is still readable by handler.
		data, _ := io.ReadAll(r.Body)
		if len(data) != 0 {
			t.Errorf("handler read body = %q, want empty", data)
		}
		w.WriteHeader(204)
	})
	wrapped := m.Handler(handler)

	req := httptest.NewRequest("GET", "/status", nil)
	req.Header.Set("Idempotency-Key", "key-get")
	rec := httptest.NewRecorder()
	wrapped.ServeHTTP(rec, req)

	if !called {
		t.Error("handler was not called")
	}
	if rec.Code != 204 {
		t.Errorf("status = %d, want 204", rec.Code)
	}

	// Should be cached.
	cached, err := store.Get(context.Background(), "key-get")
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if cached == nil {
		t.Error("empty-body response was not cached")
	}
}

// ---------------------------------------------------------------------------
// Test 12: Context propagation — context cancelled during wait
// ---------------------------------------------------------------------------

func TestContext_CancelledDuringWait(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping in short mode")
	}

	store := newMockStore()
	m, err := New(
		WithStore(store),
		WithWaitForInProgress(20*time.Millisecond, 500*time.Millisecond),
	)
	if err != nil {
		t.Fatalf("New(): %v", err)
	}

	store.lockKey("key-001", "locked")

	var handlerCalled bool
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlerCalled = true
	})
	wrapped := m.Handler(handler)

	// Create a request with a context that will be cancelled.
	req := httptest.NewRequest("POST", "/pay", strings.NewReader(`{"x":1}`))
	req.Header.Set("Idempotency-Key", "key-001")
	ctx, cancel := context.WithCancel(req.Context())
	req = req.WithContext(ctx)

	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		wrapped.ServeHTTP(rec, req)
		close(done)
	}()

	// Cancel after a short delay.
	time.Sleep(30 * time.Millisecond)
	cancel()

	select {
	case <-done:
		// Request completed (likely with error status due to cancellation).
		if handlerCalled {
			t.Error("handler was called despite cancelled context")
		}
	case <-time.After(1 * time.Second):
		t.Fatal("request did not complete within 1 second after context cancel")
	}
}

// ---------------------------------------------------------------------------
// Test 13: Lock token verification on unlock failure — passthrough
// ---------------------------------------------------------------------------

func TestUnlockError_Passthrough(t *testing.T) {
	store := newMockStore()
	m, err := New(WithStore(store))
	if err != nil {
		t.Fatalf("New(): %v", err)
	}

	var handlerCalled bool
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlerCalled = true
		w.WriteHeader(200)
		w.Write([]byte("ok"))
	})
	wrapped := m.Handler(handler)

	// The mock store will fail Unlock because we pre-set an unlock error.
	// But first request needs Lock → handler → Set → Unlock.
	// If Set succeeds but Unlock fails, we should still return the response.
	store.unlockErr = errors.New("unlock failed")

	req := httptest.NewRequest("POST", "/pay", strings.NewReader(`{"x":1}`))
	req.Header.Set("Idempotency-Key", "key-001")
	rec := httptest.NewRecorder()
	wrapped.ServeHTTP(rec, req)

	if !handlerCalled {
		t.Error("handler was not called")
	}
	if rec.Code != 200 {
		t.Errorf("status = %d, want 200 (response returned despite unlock failure)", rec.Code)
	}
}

// ---------------------------------------------------------------------------
// Test 14: Set error during first request — behavior
// ---------------------------------------------------------------------------

func TestSetError_StillResponds(t *testing.T) {
	store := newMockStore()
	m, err := New(WithStore(store))
	if err != nil {
		t.Fatalf("New(): %v", err)
	}

	store.setErr = errors.New("set failed")

	var handlerCalled bool
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlerCalled = true
		w.WriteHeader(200)
		w.Write([]byte("ok"))
	})
	wrapped := m.Handler(handler)

	req := httptest.NewRequest("POST", "/pay", strings.NewReader(`{"x":1}`))
	req.Header.Set("Idempotency-Key", "key-001")
	rec := httptest.NewRecorder()
	wrapped.ServeHTTP(rec, req)

	if !handlerCalled {
		t.Error("handler was not called")
	}
	if rec.Code != 200 {
		t.Errorf("status = %d, want 200 (response returned despite set error)", rec.Code)
	}
}

// ---------------------------------------------------------------------------
// Test 15: Cacheable predicate — non-cacheable status not stored
// ---------------------------------------------------------------------------

func TestCacheablePredicate_SkipsNonCacheable(t *testing.T) {
	store := newMockStore()
	m, err := New(
		WithStore(store),
		WithCacheable(func(resp *http.Response) bool {
			return resp.StatusCode == 200
		}),
	)
	if err != nil {
		t.Fatalf("New(): %v", err)
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500) // non-cacheable per our predicate
		w.Write([]byte("error"))
	})
	wrapped := m.Handler(handler)

	req := httptest.NewRequest("POST", "/pay", strings.NewReader(`{"x":1}`))
	req.Header.Set("Idempotency-Key", "key-001")
	rec := httptest.NewRecorder()
	wrapped.ServeHTTP(rec, req)

	if rec.Code != 500 {
		t.Errorf("status = %d, want 500", rec.Code)
	}

	// Should NOT be cached because 500 is not cacheable.
	cached, _ := store.Get(context.Background(), "key-001")
	if cached != nil {
		t.Error("non-cacheable response was stored — should be skipped")
	}
}

// ---------------------------------------------------------------------------
// Test 16: Metrics integration — OnMiss, OnHit, OnLockContention
// ---------------------------------------------------------------------------

func TestMetrics_Integration(t *testing.T) {
	// ── OnMiss ────────────────────────────────────────────────────────────
	t.Run("OnMiss", func(t *testing.T) {
		store := newMockStore()
		var onMissCalled bool
		metrics := NewMetricsCallback()
		metrics.OnMiss = func(key string) { onMissCalled = true }

		m, err := New(WithStore(store), WithMetrics(metrics))
		if err != nil {
			t.Fatalf("New(): %v", err)
		}
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(200)
		})
		wrapped := m.Handler(handler)

		req := httptest.NewRequest("POST", "/a", strings.NewReader(`{"x":1}`))
		req.Header.Set("Idempotency-Key", "key-onmiss")
		wrapped.ServeHTTP(httptest.NewRecorder(), req)

		if !onMissCalled {
			t.Error("OnMiss was not called on first request")
		}
	})

	// ── OnHit ─────────────────────────────────────────────────────────────
	t.Run("OnHit", func(t *testing.T) {
		store := newMockStore()
		body := `{"x":1}`
		fp := fpStr("POST", "/a", body)
		store.Set(context.Background(), "key-onhit", &Response{
			Status:      200,
			Fingerprint: fp,
			CreatedAt:   time.Now(),
		})

		var onHitCalled bool
		metrics := NewMetricsCallback()
		metrics.OnHit = func(key string) { onHitCalled = true }

		m, err := New(WithStore(store), WithMetrics(metrics))
		if err != nil {
			t.Fatalf("New(): %v", err)
		}
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(500)
		})
		wrapped := m.Handler(handler)

		req := httptest.NewRequest("POST", "/a", strings.NewReader(body))
		req.Header.Set("Idempotency-Key", "key-onhit")
		wrapped.ServeHTTP(httptest.NewRecorder(), req)

		if !onHitCalled {
			t.Error("OnHit was not called on replay")
		}
	})

	// ── OnLockContention ──────────────────────────────────────────────────
	t.Run("OnLockContention", func(t *testing.T) {
		store := newMockStore()
		store.lockKey("key-lock", "other-token")

		var onLockContentionCalled bool
		metrics := NewMetricsCallback()
		metrics.OnLockContention = func(key string) { onLockContentionCalled = true }

		m, err := New(WithStore(store), WithMetrics(metrics))
		if err != nil {
			t.Fatalf("New(): %v", err)
		}
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
		wrapped := m.Handler(handler)

		req := httptest.NewRequest("POST", "/a", strings.NewReader(`{"x":1}`))
		req.Header.Set("Idempotency-Key", "key-lock")
		wrapped.ServeHTTP(httptest.NewRecorder(), req)

		if !onLockContentionCalled {
			t.Error("OnLockContention was not called on lock conflict")
		}
	})

	// ── OnTruncated ───────────────────────────────────────────────────────
	t.Run("OnTruncated", func(t *testing.T) {
		store := newMockStore()
		var onTruncatedCalled bool
		metrics := NewMetricsCallback()
		metrics.OnTruncated = func(key string) { onTruncatedCalled = true }

		m, err := New(
			WithStore(store),
			WithMaxResponseBytes(5),
			WithMetrics(metrics),
		)
		if err != nil {
			t.Fatalf("New(): %v", err)
		}
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte("a long body"))
		})
		wrapped := m.Handler(handler)

		req := httptest.NewRequest("POST", "/a", strings.NewReader(`{"x":1}`))
		req.Header.Set("Idempotency-Key", "key-trunc")
		wrapped.ServeHTTP(httptest.NewRecorder(), req)

		if !onTruncatedCalled {
			t.Error("OnTruncated was not called when body was truncated")
		}
	})
}

// ---------------------------------------------------------------------------
// Test 17: Nil body GET request fingerprinting
// ---------------------------------------------------------------------------

func TestNilBody_GetRequest(t *testing.T) {
	store := newMockStore()
	m, err := New(WithStore(store))
	if err != nil {
		t.Fatalf("New(): %v", err)
	}

	var called bool
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(200)
	})
	wrapped := m.Handler(handler)

	req := httptest.NewRequest("GET", "/status", nil)
	req.Header.Set("Idempotency-Key", "key-get")
	rec := httptest.NewRecorder()
	wrapped.ServeHTTP(rec, req)

	if !called {
		t.Error("handler was not called for GET with nil body")
	}
	if rec.Code != 200 {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

// ---------------------------------------------------------------------------
// Test 18: Idempotency-Replayed header set ONLY on replay
// ---------------------------------------------------------------------------

func TestIdempotencyReplayed_OnlyOnReplay(t *testing.T) {
	store := newMockStore()
	m, err := New(WithStore(store))
	if err != nil {
		t.Fatalf("New(): %v", err)
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	})
	wrapped := m.Handler(handler)

	// First request — no replay header.
	req1 := httptest.NewRequest("POST", "/a", strings.NewReader(`{"x":1}`))
	req1.Header.Set("Idempotency-Key", "key-replay-test")
	rec1 := httptest.NewRecorder()
	wrapped.ServeHTTP(rec1, req1)

	if rec1.Header().Get("Idempotency-Replayed") == "true" {
		t.Error("Idempotency-Replayed was set on first request — should only be on replay")
	}

	// Second request with same body — replay.
	req2 := httptest.NewRequest("POST", "/a", strings.NewReader(`{"x":1}`))
	req2.Header.Set("Idempotency-Key", "key-replay-test")
	rec2 := httptest.NewRecorder()
	wrapped.ServeHTTP(rec2, req2)

	if rec2.Header().Get("Idempotency-Replayed") != "true" {
		t.Error("Idempotency-Replayed was NOT set on replay")
	}
}
