package maxidem

import (
	"encoding/json"
	"net/http"
	"time"
)

// Response represents a cached HTTP response for idempotency replay.
// It stores the full response state (status, headers, body) along with
// the fingerprint used to detect request content changes.
type Response struct {
	// Status is the HTTP status code of the cached response.
	Status int `json:"status"`

	// Header contains the response headers that were cached.
	Header http.Header `json:"header"`

	// Body is the cached response body (possibly truncated if MaxResponseBytes was exceeded).
	Body []byte `json:"body"`

	// Fingerprint is the SHA-256 hash of (method + path + body) from the original request.
	Fingerprint string `json:"fingerprint"`

	// Truncated is true when the body was truncated to fit MaxResponseBytes.
	Truncated bool `json:"truncated"`

	// CreatedAt is the time when this response was first cached.
	CreatedAt time.Time `json:"createdAt"`
}

// MarshalJSON implements custom JSON marshaling for Response.
// This handles http.Header serialization correctly.
func (r *Response) MarshalJSON() ([]byte, error) {
	type alias Response
	aux := &struct {
		Header map[string][]string `json:"header"`
		*alias
	}{
		Header: map[string][]string(r.Header),
		alias:  (*alias)(r),
	}
	return json.Marshal(aux)
}

// UnmarshalJSON implements custom JSON unmarshaling for Response.
func (r *Response) UnmarshalJSON(data []byte) error {
	type alias Response
	aux := &struct {
		Header map[string][]string `json:"header"`
		*alias
	}{
		alias: (*alias)(r),
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	r.Header = http.Header(aux.Header)
	return nil
}
