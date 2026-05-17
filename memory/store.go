// Package memory provides an in-memory implementation of the Store and Locker interfaces.
// It stores cached HTTP responses in a map protected by sync.RWMutex with a background
// goroutine that periodically cleans up expired entries.
package memory

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/LeninGR/maxidem"
)

// entry holds a cached response along with lock ownership metadata.
type entry struct {
	response  *maxidem.Response
	createdAt time.Time

	// Lock fields (zero values when not locked)
	lockToken string
	lockedAt  time.Time
}

// Store implements both Store and Locker interfaces using an in-memory map.
// It is safe for concurrent use and includes a background goroutine for TTL cleanup.
type Store struct {
	mu      sync.RWMutex
	entries map[string]*entry

	// Per-key mutexes for lock deduplication during Lock/Unlock calls.
	lockMu sync.Mutex
	locks  map[string]*sync.Mutex

	ttl      time.Duration
	done     chan struct{}
	stopped  bool
	stopOnce sync.Once
}

// NewStore creates a new in-memory Store with the given TTL.
// A background goroutine runs periodic cleanup of expired entries.
// Call Close() when the store is no longer needed to stop the goroutine.
func NewStore(ttl time.Duration) *Store {
	s := &Store{
		entries: make(map[string]*entry),
		locks:   make(map[string]*sync.Mutex),
		ttl:     ttl,
		done:    make(chan struct{}),
	}

	// Start background cleanup goroutine
	go s.cleanupLoop()

	return s
}

// cleanupLoop periodically removes expired entries.
func (s *Store) cleanupLoop() {
	// Tick at half the TTL, minimum 100ms
	interval := s.ttl / 2
	if interval < 100*time.Millisecond {
		interval = 100 * time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-s.done:
			return
		case <-ticker.C:
			s.cleanupExpired()
		}
	}
}

// cleanupExpired removes entries whose TTL has elapsed.
func (s *Store) cleanupExpired() {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()

	for key, e := range s.entries {
		if now.After(e.createdAt.Add(s.ttl)) {
			delete(s.entries, key)
		}
	}
}

// Close stops the background cleanup goroutine and marks the store as closed.
// After Close, all operations return an error. Close is idempotent.
func (s *Store) Close() {
	s.stopOnce.Do(func() {
		close(s.done)
		s.mu.Lock()
		s.stopped = true
		s.mu.Unlock()
	})
}

// checkClosed returns an error if the store has been closed.
func (s *Store) checkClosed() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.stopped {
		return fmt.Errorf("store is closed")
	}
	return nil
}

// Get retrieves a cached Response for the given key.
// Returns nil Response and nil error if the key is not found or the entry has expired.
func (s *Store) Get(ctx context.Context, key string) (*maxidem.Response, error) {
	if err := s.checkClosed(); err != nil {
		return nil, err
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	e, ok := s.entries[key]
	if !ok {
		return nil, nil
	}

	// Check TTL expiry
	if time.Now().After(e.createdAt.Add(s.ttl)) {
		return nil, nil
	}

	return e.response, nil
}

// Set stores a Response under the given key.
func (s *Store) Set(ctx context.Context, key string, resp *maxidem.Response) error {
	if err := s.checkClosed(); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	e, ok := s.entries[key]
	if !ok {
		e = &entry{}
		s.entries[key] = e
	}

	e.response = resp
	e.createdAt = time.Now()

	return nil
}

// Delete removes a cached entry for the given key.
func (s *Store) Delete(ctx context.Context, key string) error {
	if err := s.checkClosed(); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.entries, key)
	return nil
}

// Lock acquires a lock for the given key using the provided token.
// Returns ErrConflict if the key is already locked by another token.
// An expired lock is treated as available.
func (s *Store) Lock(ctx context.Context, key string, token string) error {
	if err := s.checkClosed(); err != nil {
		return err
	}

	// Acquire per-key mutex for lock deduplication
	keyMu := s.getOrCreateKeyMutex(key)
	keyMu.Lock()
	defer keyMu.Unlock()

	s.mu.Lock()
	defer s.mu.Unlock()

	e, ok := s.entries[key]
	if ok && e.lockToken != "" {
		// Key is locked — check if the lock has expired
		if time.Now().Before(e.lockedAt.Add(s.ttl)) {
			return maxidem.ErrConflict
		}
		// Lock expired, allow new acquisition
	}

	if !ok {
		e = &entry{}
		s.entries[key] = e
	}

	e.lockToken = token
	e.lockedAt = time.Now()

	return nil
}

// Unlock releases a lock for the given key. Returns ErrLockMismatch
// if the token does not match the one that acquired the lock.
func (s *Store) Unlock(ctx context.Context, key string, token string) error {
	if err := s.checkClosed(); err != nil {
		return err
	}

	// Acquire per-key mutex for lock deduplication
	keyMu := s.getOrCreateKeyMutex(key)
	keyMu.Lock()
	defer keyMu.Unlock()

	s.mu.Lock()
	defer s.mu.Unlock()

	e, ok := s.entries[key]
	if !ok || e.lockToken == "" {
		return maxidem.ErrLockMismatch
	}

	if e.lockToken != token {
		return maxidem.ErrLockMismatch
	}

	// Clear lock fields
	e.lockToken = ""
	e.lockedAt = time.Time{}

	// If entry has no response (was only locked, never set), remove it
	if e.response == nil {
		delete(s.entries, key)
	}

	return nil
}

// getOrCreateKeyMutex returns the per-key mutex for lock deduplication.
func (s *Store) getOrCreateKeyMutex(key string) *sync.Mutex {
	s.lockMu.Lock()
	defer s.lockMu.Unlock()

	mu, ok := s.locks[key]
	if !ok {
		mu = &sync.Mutex{}
		s.locks[key] = mu
	}
	return mu
}
