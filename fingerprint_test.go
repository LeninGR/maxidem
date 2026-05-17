package maxidem

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestFingerprintRequestSamePayloadProducesSameFingerprint(t *testing.T) {
	// Arrange
	method := "POST"
	path := "/pay"
	body1 := strings.NewReader(`{"amount":100}`)
	body2 := strings.NewReader(`{"amount":100}`)

	// Act
	fp1, buf1, err1 := fingerprintRequest(method, path, body1)
	fp2, buf2, err2 := fingerprintRequest(method, path, body2)

	// Assert
	if err1 != nil {
		t.Fatalf("first fingerprintRequest returned error: %v", err1)
	}
	if err2 != nil {
		t.Fatalf("second fingerprintRequest returned error: %v", err2)
	}
	if fp1 != fp2 {
		t.Errorf("identical payloads produced different fingerprints:\n  fp1=%s\n  fp2=%s", fp1, fp2)
	}
	// Verify body buffers match the input
	if string(buf1) != `{"amount":100}` {
		t.Errorf("buffer 1: got %q, want %q", string(buf1), `{"amount":100}`)
	}
	if string(buf2) != `{"amount":100}` {
		t.Errorf("buffer 2: got %q, want %q", string(buf2), `{"amount":100}`)
	}
}

func TestFingerprintRequestDifferentPayloadProducesDifferentFingerprint(t *testing.T) {
	// Arrange
	method := "POST"
	path := "/pay"

	// Act
	fp1, _, err1 := fingerprintRequest(method, path, strings.NewReader(`{"amount":100}`))
	fp2, _, err2 := fingerprintRequest(method, path, strings.NewReader(`{"amount":200}`))

	// Assert
	if err1 != nil {
		t.Fatalf("first fingerprintRequest returned error: %v", err1)
	}
	if err2 != nil {
		t.Fatalf("second fingerprintRequest returned error: %v", err2)
	}
	if fp1 == fp2 {
		t.Errorf("different payloads produced identical fingerprint: %s", fp1)
	}
}

func TestFingerprintRequestDifferentMethodProducesDifferentFingerprint(t *testing.T) {
	fp1, _, err1 := fingerprintRequest("POST", "/pay", strings.NewReader(`{"amount":100}`))
	fp2, _, err2 := fingerprintRequest("PUT", "/pay", strings.NewReader(`{"amount":100}`))

	if err1 != nil {
		t.Fatalf("first fingerprintRequest returned error: %v", err1)
	}
	if err2 != nil {
		t.Fatalf("second fingerprintRequest returned error: %v", err2)
	}
	if fp1 == fp2 {
		t.Errorf("different methods produced identical fingerprint: %s", fp1)
	}
}

func TestFingerprintRequestDifferentPathProducesDifferentFingerprint(t *testing.T) {
	fp1, _, err1 := fingerprintRequest("POST", "/pay", strings.NewReader(`{"amount":100}`))
	fp2, _, err2 := fingerprintRequest("POST", "/refund", strings.NewReader(`{"amount":100}`))

	if err1 != nil {
		t.Fatalf("first fingerprintRequest returned error: %v", err1)
	}
	if err2 != nil {
		t.Fatalf("second fingerprintRequest returned error: %v", err2)
	}
	if fp1 == fp2 {
		t.Errorf("different paths produced identical fingerprint: %s", fp1)
	}
}

func TestFingerprintRequestNilBody(t *testing.T) {
	// nil body should be handled gracefully (treated as empty)
	fp, buf, err := fingerprintRequest("GET", "/health", nil)
	if err != nil {
		t.Fatalf("fingerprintRequest with nil body returned error: %v", err)
	}
	if fp == "" {
		t.Error("fingerprint should not be empty for nil body")
	}
	if len(buf) != 0 {
		t.Errorf("buffer for nil body should be empty, got %d bytes", len(buf))
	}
}

func TestFingerprintRequestBodyPreserved(t *testing.T) {
	// The returned buffer must contain the full body so the caller
	// can replace the request body with it.
	original := strings.Repeat("x", 10000)
	body := strings.NewReader(original)

	fp, buf, err := fingerprintRequest("POST", "/upload", body)

	if err != nil {
		t.Fatalf("fingerprintRequest returned error: %v", err)
	}
	if fp == "" {
		t.Error("fingerprint should not be empty")
	}
	if string(buf) != original {
		t.Errorf("buffer: got %d bytes, want %d bytes", len(buf), len(original))
	}

	// Verify the buffer is reusable (can be read multiple times)
	r := bytes.NewReader(buf)
	readBack, _ := io.ReadAll(r)
	if string(readBack) != original {
		t.Error("buffer contents do not match original body")
	}
}

func TestFingerprintRequestHexFormat(t *testing.T) {
	// SHA-256 produces 64 hex characters
	fp, _, err := fingerprintRequest("POST", "/pay", strings.NewReader(`{"amount":100}`))
	if err != nil {
		t.Fatalf("fingerprintRequest returned error: %v", err)
	}
	if len(fp) != 64 {
		t.Errorf("fingerprint length: got %d, want 64 (SHA-256 hex)", len(fp))
	}
	// Verify all characters are valid hex
	for _, c := range fp {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			t.Errorf("fingerprint contains non-hex character: %c in %s", c, fp)
			break
		}
	}
}

func TestFingerprintRequestDeterministic(t *testing.T) {
	// Same inputs must always produce the same fingerprint.
	method := "DELETE"
	path := "/resource/42"
	body := strings.NewReader("")

	fp1, _, err1 := fingerprintRequest(method, path, body)
	body2 := strings.NewReader("")
	fp2, _, err2 := fingerprintRequest(method, path, body2)

	if err1 != nil {
		t.Fatalf("first fingerprintRequest returned error: %v", err1)
	}
	if err2 != nil {
		t.Fatalf("second fingerprintRequest returned error: %v", err2)
	}
	if fp1 != fp2 {
		t.Errorf("deterministic: got %s and %s for same inputs", fp1, fp2)
	}
}
