package memory_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/LeninGR/maxidem"
	"github.com/LeninGR/maxidem/memory"
)

func setupStore(ttl time.Duration) (*memory.Store, func()) {
	s := memory.NewStore(ttl)
	return s, func() { s.Close() }
}

func TestGetSetDeleteRoundtrip(t *testing.T) {
	s, cleanup := setupStore(5 * time.Second)
	defer cleanup()

	ctx := context.Background()
	resp := &maxidem.Response{
		Status:      200,
		Body:        []byte(`{"ok":true}`),
		Fingerprint: "abc123",
		CreatedAt:   time.Now(),
	}

	// Set
	if err := s.Set(ctx, "key-1", resp); err != nil {
		t.Fatalf("Set failed: %v", err)
	}

	// Get
	got, err := s.Get(ctx, "key-1")
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if got == nil {
		t.Fatal("Get returned nil response for existing key")
	}
	if got.Status != 200 {
		t.Errorf("Status: got %d, want 200", got.Status)
	}
	if string(got.Body) != `{"ok":true}` {
		t.Errorf("Body: got %q, want %q", string(got.Body), `{"ok":true}`)
	}
	if got.Fingerprint != "abc123" {
		t.Errorf("Fingerprint: got %q, want %q", got.Fingerprint, "abc123")
	}

	// Delete
	if err := s.Delete(ctx, "key-1"); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}

	// Get after delete
	got, err = s.Get(ctx, "key-1")
	if err != nil {
		t.Fatalf("Get after delete failed: %v", err)
	}
	if got != nil {
		t.Errorf("Get after delete: expected nil, got %v", got)
	}
}

func TestMissingKeyReturnsNil(t *testing.T) {
	s, cleanup := setupStore(5 * time.Second)
	defer cleanup()

	ctx := context.Background()
	got, err := s.Get(ctx, "nonexistent")
	if err != nil {
		t.Fatalf("Get for missing key returned error: %v", err)
	}
	if got != nil {
		t.Errorf("Get for missing key: expected nil, got %v", got)
	}
}

func TestLockUnlockWithCorrectToken(t *testing.T) {
	s, cleanup := setupStore(5 * time.Second)
	defer cleanup()

	ctx := context.Background()
	token := "token-abc-123"

	// Lock
	if err := s.Lock(ctx, "key-lock", token); err != nil {
		t.Fatalf("Lock failed: %v", err)
	}

	// Unlock with correct token
	if err := s.Unlock(ctx, "key-lock", token); err != nil {
		t.Fatalf("Unlock with correct token failed: %v", err)
	}
}

func TestUnlockWithWrongTokenFails(t *testing.T) {
	s, cleanup := setupStore(5 * time.Second)
	defer cleanup()

	ctx := context.Background()

	// Lock with token A
	if err := s.Lock(ctx, "key-lock", "token-A"); err != nil {
		t.Fatalf("Lock failed: %v", err)
	}

	// Try to unlock with token B
	err := s.Unlock(ctx, "key-lock", "token-B")
	if err == nil {
		t.Fatal("Unlock with wrong token should return error")
	}
	if !errorsIs(err, maxidem.ErrLockMismatch) {
		t.Errorf("expected ErrLockMismatch, got: %v", err)
	}

	// Verify the lock is still held — token A should be able to unlock
	if err := s.Unlock(ctx, "key-lock", "token-A"); err != nil {
		t.Errorf("token-A should still be able to unlock: %v", err)
	}
}

func TestLockConflict(t *testing.T) {
	s, cleanup := setupStore(5 * time.Second)
	defer cleanup()

	ctx := context.Background()

	// Lock with token A
	if err := s.Lock(ctx, "key-lock", "token-A"); err != nil {
		t.Fatalf("first Lock failed: %v", err)
	}

	// Try to lock with token B
	err := s.Lock(ctx, "key-lock", "token-B")
	if err == nil {
		t.Fatal("second Lock should return error (conflict)")
	}
	if !errorsIs(err, maxidem.ErrConflict) {
		t.Errorf("expected ErrConflict, got: %v", err)
	}

	// Unlock with correct token
	if err := s.Unlock(ctx, "key-lock", "token-A"); err != nil {
		t.Fatalf("Unlock failed: %v", err)
	}

	// Now token B should be able to lock
	if err := s.Lock(ctx, "key-lock", "token-B"); err != nil {
		t.Fatalf("Lock after unlock failed: %v", err)
	}
}

func TestTTLExpiry(t *testing.T) {
	// Use a short TTL so we can test expiry quickly
	s, cleanup := setupStore(100 * time.Millisecond)
	defer cleanup()

	ctx := context.Background()
	resp := &maxidem.Response{
		Status: 200,
		Body:   []byte(`data`),
	}

	// Set entry
	if err := s.Set(ctx, "key-expire", resp); err != nil {
		t.Fatalf("Set failed: %v", err)
	}

	// Should be readable immediately
	got, err := s.Get(ctx, "key-expire")
	if err != nil {
		t.Fatalf("Get before expiry failed: %v", err)
	}
	if got == nil {
		t.Fatal("Get before expiry returned nil")
	}

	// Wait for expiry (TTL + cleanup interval margin)
	time.Sleep(200 * time.Millisecond)

	// Should be expired now
	got, err = s.Get(ctx, "key-expire")
	if err != nil {
		t.Fatalf("Get after expiry failed: %v", err)
	}
	if got != nil {
		t.Errorf("Get after expiry: expected nil, got %v", got)
	}
}

func TestCloseStopsCleanupGoroutine(t *testing.T) {
	s := memory.NewStore(50 * time.Millisecond)

	// Close the store
	s.Close()

	// Operations after close should fail or be safe
	ctx := context.Background()

	// Set after close
	err := s.Set(ctx, "key", &maxidem.Response{Status: 200})
	if err == nil {
		t.Error("Set after Close should return error")
	}

	// Get after close
	_, err = s.Get(ctx, "key")
	if err == nil {
		t.Error("Get after Close should return error")
	}

	// Delete after close
	err = s.Delete(ctx, "key")
	if err == nil {
		t.Error("Delete after Close should return error")
	}

	// Lock after close
	err = s.Lock(ctx, "key", "token")
	if err == nil {
		t.Error("Lock after Close should return error")
	}
}

func TestConcurrentReadWrite(t *testing.T) {
	s, cleanup := setupStore(10 * time.Second)
	defer cleanup()

	ctx := context.Background()
	var wg sync.WaitGroup
	numGoroutines := 20

	// Concurrent writes to different keys
	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			key := "concurrent-key-" + string(rune('A'+idx%26))
			resp := &maxidem.Response{
				Status: 200 + idx,
				Body:   []byte("data"),
			}
			if err := s.Set(ctx, key, resp); err != nil {
				t.Errorf("concurrent Set failed: %v", err)
			}
		}(i)
	}

	// Concurrent reads
	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			key := "concurrent-key-" + string(rune('A'+idx%26))
			_, _ = s.Get(ctx, key) // may or may not exist
		}(i)
	}

	wg.Wait()
}

func TestConcurrentLockContention(t *testing.T) {
	s, cleanup := setupStore(10 * time.Second)
	defer cleanup()

	ctx := context.Background()
	key := "contended-key"
	var wg sync.WaitGroup
	var successCount, failCount int
	var mu sync.Mutex

	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			token, _ := maxidem.NewUUIDv7Token()
			err := s.Lock(ctx, key, token)
			mu.Lock()
			if err == nil {
				successCount++
				// Hold the lock briefly
				time.Sleep(10 * time.Millisecond)
				s.Unlock(ctx, key, token)
			} else {
				failCount++
			}
			mu.Unlock()
		}(i)
	}

	wg.Wait()

	if successCount != 1 {
		t.Errorf("expected exactly 1 successful lock, got %d (failures: %d)", successCount, failCount)
	}
}

func TestSetOverwritesLockedKey(t *testing.T) {
	s, cleanup := setupStore(5 * time.Second)
	defer cleanup()

	ctx := context.Background()
	token := "token-set-test"

	// Lock the key
	if err := s.Lock(ctx, "key-set", token); err != nil {
		t.Fatalf("Lock failed: %v", err)
	}

	// Set a response while locked
	resp := &maxidem.Response{
		Status:      201,
		Body:        []byte(`created`),
		Fingerprint: "fp1",
		CreatedAt:   time.Now(),
	}
	if err := s.Set(ctx, "key-set", resp); err != nil {
		t.Fatalf("Set on locked key failed: %v", err)
	}

	// Get should return the response even while locked
	got, err := s.Get(ctx, "key-set")
	if err != nil {
		t.Fatalf("Get on set+locked key failed: %v", err)
	}
	if got == nil {
		t.Fatal("Get returned nil for set+locked key")
	}
	if got.Status != 201 {
		t.Errorf("Status: got %d, want 201", got.Status)
	}
}

// errorsIs is a helper to check if an error matches a sentinel.
func errorsIs(err, target error) bool {
	// Simple comparison since our sentinels are direct errors, not wrapped
	return err == target
}
