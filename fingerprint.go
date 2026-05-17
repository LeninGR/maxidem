package maxidem

import (
	"crypto/sha256"
	"fmt"
	"io"
)

// fingerprintRequest computes a SHA-256 hex digest of the concatenation
// (method + path + body). It reads the request body into a buffer and
// returns the fingerprint and the buffered body so the caller can
// replace the request body without consuming it.
//
// A nil body is treated as empty.
func fingerprintRequest(method string, path string, body io.Reader) (fingerprint string, bodyBytes []byte, err error) {
	if body == nil {
		b := sha256.Sum256([]byte(method + path))
		return fmt.Sprintf("%x", b[:]), nil, nil
	}

	bodyBytes, err = io.ReadAll(body)
	if err != nil {
		return "", nil, fmt.Errorf("fingerprint: read body: %w", err)
	}

	h := sha256.New()
	h.Write([]byte(method))
	h.Write([]byte(path))
	h.Write(bodyBytes)

	fingerprint = fmt.Sprintf("%x", h.Sum(nil))
	return fingerprint, bodyBytes, nil
}
