package maxidem

import (
	"testing"
)

func TestNewMetricsCallbackReturnsNoopDefaults(t *testing.T) {
	m := NewMetricsCallback()

	// Verify all fields are non-nil (set to no-op functions)
	if m.OnHit == nil {
		t.Error("OnHit should be non-nil (no-op default)")
	}
	if m.OnMiss == nil {
		t.Error("OnMiss should be non-nil (no-op default)")
	}
	if m.OnError == nil {
		t.Error("OnError should be non-nil (no-op default)")
	}
	if m.OnLockContention == nil {
		t.Error("OnLockContention should be non-nil (no-op default)")
	}
	if m.OnTruncated == nil {
		t.Error("OnTruncated should be non-nil (no-op default)")
	}

	// Verify they don't panic when called
	m.OnHit("key-1")
	m.OnMiss("key-2")
	m.OnError("key-3")
	m.OnLockContention("key-4")
	m.OnTruncated("key-5")
}

func TestMetricsCallbackCustomFunctions(t *testing.T) {
	var hits, misses, errors, contentions, truncations []string

	m := MetricsCallback{
		OnHit:            func(key string) { hits = append(hits, key) },
		OnMiss:           func(key string) { misses = append(misses, key) },
		OnError:          func(key string) { errors = append(errors, key) },
		OnLockContention: func(key string) { contentions = append(contentions, key) },
		OnTruncated:      func(key string) { truncations = append(truncations, key) },
	}

	m.OnHit("key-A")
	m.OnMiss("key-B")
	m.OnError("key-C")
	m.OnLockContention("key-D")
	m.OnTruncated("key-E")

	if len(hits) != 1 || hits[0] != "key-A" {
		t.Errorf("OnHit: got %v, want [key-A]", hits)
	}
	if len(misses) != 1 || misses[0] != "key-B" {
		t.Errorf("OnMiss: got %v, want [key-B]", misses)
	}
	if len(errors) != 1 || errors[0] != "key-C" {
		t.Errorf("OnError: got %v, want [key-C]", errors)
	}
	if len(contentions) != 1 || contentions[0] != "key-D" {
		t.Errorf("OnLockContention: got %v, want [key-D]", contentions)
	}
	if len(truncations) != 1 || truncations[0] != "key-E" {
		t.Errorf("OnTruncated: got %v, want [key-E]", truncations)
	}
}
