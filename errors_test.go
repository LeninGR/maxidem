package maxidem

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestSentinelErrorsExist(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"ErrKeyMissing", ErrKeyMissing, "idempotency key missing"},
		{"ErrFingerprintMismatch", ErrFingerprintMismatch, "fingerprint mismatch"},
		{"ErrConflict", ErrConflict, "conflict"},
		{"ErrLockMismatch", ErrLockMismatch, "lock token mismatch"},
		{"ErrNotFound", ErrNotFound, "not found"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.err == nil {
				t.Fatal("sentinel error is nil")
			}
			if tt.err.Error() != tt.want {
				t.Errorf("Error(): got %q, want %q", tt.err.Error(), tt.want)
			}
		})
	}
}

func TestErrorsIs(t *testing.T) {
	// Verify that errors.Is works with the sentinel errors
	if !errors.Is(ErrKeyMissing, ErrKeyMissing) {
		t.Error("errors.Is(ErrKeyMissing, ErrKeyMissing) should be true")
	}
	if !errors.Is(ErrNotFound, ErrNotFound) {
		t.Error("errors.Is(ErrNotFound, ErrNotFound) should be true")
	}
}

func TestProblemDetailJSON(t *testing.T) {
	// Arrange
	pd := NewProblemDetail(
		"https://example.com/probs/fingerprint-mismatch",
		"Fingerprint Mismatch",
		422,
		"The request body does not match the original request",
		"/payments/123",
	)

	// Act
	data, err := json.Marshal(pd)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}

	// Assert — verify JSON structure
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal to map failed: %v", err)
	}

	if raw["type"] != "https://example.com/probs/fingerprint-mismatch" {
		t.Errorf("type: got %v, want uri", raw["type"])
	}
	if raw["title"] != "Fingerprint Mismatch" {
		t.Errorf("title: got %v", raw["title"])
	}
	// status is float64 from JSON unmarshal
	if int(raw["status"].(float64)) != 422 {
		t.Errorf("status: got %v, want 422", raw["status"])
	}
	if raw["detail"] != "The request body does not match the original request" {
		t.Errorf("detail: got %v", raw["detail"])
	}
	if raw["instance"] != "/payments/123" {
		t.Errorf("instance: got %v", raw["instance"])
	}
}

func TestProblemDetailRoundtrip(t *testing.T) {
	// Arrange
	orig := NewProblemDetail(
		"urn:example:out-of-credit",
		"You do not have enough credit",
		403,
		"Your current balance is 30, but that costs 50",
		"",
	)

	// Act
	data, err := json.Marshal(orig)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}

	var restored ProblemDetail
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}

	// Assert
	if restored.Type != orig.Type {
		t.Errorf("Type: got %q, want %q", restored.Type, orig.Type)
	}
	if restored.Title != orig.Title {
		t.Errorf("Title: got %q, want %q", restored.Title, orig.Title)
	}
	if restored.Status != orig.Status {
		t.Errorf("Status: got %d, want %d", restored.Status, orig.Status)
	}
	if restored.Detail != orig.Detail {
		t.Errorf("Detail: got %q, want %q", restored.Detail, orig.Detail)
	}
	if restored.Instance != orig.Instance {
		t.Errorf("Instance: got %q, want %q", restored.Instance, orig.Instance)
	}
}
