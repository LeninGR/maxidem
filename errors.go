package maxidem

import (
	"errors"
	"fmt"
)

// Sentinel errors for predictable error handling.
var (
	// ErrKeyMissing is returned when the Idempotency-Key header is absent.
	ErrKeyMissing = errors.New("idempotency key missing")

	// ErrFingerprintMismatch is returned when a retry's request body differs
	// from the original request that produced the cached response.
	ErrFingerprintMismatch = errors.New("fingerprint mismatch")

	// ErrConflict is returned when a concurrent request for the same
	// idempotency key is detected in fail-fast mode.
	ErrConflict = errors.New("conflict")

	// ErrLockMismatch is returned when Unlock is called with a token
	// that does not match the token that acquired the lock.
	ErrLockMismatch = errors.New("lock token mismatch")

	// ErrNotFound is returned when a key is not found in the store.
	ErrNotFound = errors.New("not found")
)

// ProblemDetail represents an RFC 9457 Problem Detail response body.
// It provides a structured error format for HTTP API errors.
type ProblemDetail struct {
	// Type is a URI reference identifying the problem type.
	Type string `json:"type"`

	// Title is a short, human-readable summary of the problem.
	Title string `json:"title"`

	// Status is the HTTP status code for this occurrence of the problem.
	Status int `json:"status"`

	// Detail is a human-readable explanation specific to this occurrence.
	Detail string `json:"detail"`

	// Instance is a URI reference identifying the specific occurrence (optional).
	Instance string `json:"instance,omitempty"`
}

// NewProblemDetail creates a new RFC 9457 ProblemDetail.
func NewProblemDetail(typ, title string, status int, detail, instance string) ProblemDetail {
	return ProblemDetail{
		Type:     typ,
		Title:    title,
		Status:   status,
		Detail:   detail,
		Instance: instance,
	}
}

// Error implements the error interface, returning a human-readable summary.
func (pd ProblemDetail) Error() string {
	return fmt.Sprintf("%s (%d): %s", pd.Title, pd.Status, pd.Detail)
}
