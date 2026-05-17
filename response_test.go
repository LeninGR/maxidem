package maxidem

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func TestResponseJSONRoundtrip(t *testing.T) {
	// Arrange
	createdAt := time.Date(2026, 5, 17, 12, 0, 0, 0, time.UTC)
	orig := &Response{
		Status:      201,
		Header:      http.Header{"Content-Type": []string{"application/json"}},
		Body:        []byte(`{"result":"ok"}`),
		Fingerprint: "abc123def456",
		Truncated:   true,
		CreatedAt:   createdAt,
	}

	// Act — marshal to JSON
	data, err := json.Marshal(orig)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}

	// Act — unmarshal back
	var restored Response
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}

	// Assert — all fields match
	if restored.Status != orig.Status {
		t.Errorf("Status: got %d, want %d", restored.Status, orig.Status)
	}
	if restored.Fingerprint != orig.Fingerprint {
		t.Errorf("Fingerprint: got %q, want %q", restored.Fingerprint, orig.Fingerprint)
	}
	if restored.Truncated != orig.Truncated {
		t.Errorf("Truncated: got %v, want %v", restored.Truncated, orig.Truncated)
	}
	if string(restored.Body) != string(orig.Body) {
		t.Errorf("Body: got %q, want %q", string(restored.Body), string(orig.Body))
	}
	if restored.Header.Get("Content-Type") != orig.Header.Get("Content-Type") {
		t.Errorf("Header Content-Type: got %q, want %q",
			restored.Header.Get("Content-Type"), orig.Header.Get("Content-Type"))
	}
	if !restored.CreatedAt.Equal(createdAt) {
		t.Errorf("CreatedAt: got %v, want %v", restored.CreatedAt, createdAt)
	}
}

func TestResponseJSONRoundtripMinimal(t *testing.T) {
	// Arrange — only required fields populated
	orig := &Response{
		Status:    200,
		Body:      nil,
		CreatedAt: time.Now(),
	}

	// Act
	data, err := json.Marshal(orig)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	var restored Response
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}

	// Assert
	if restored.Status != 200 {
		t.Errorf("Status: got %d, want 200", restored.Status)
	}
}
