package maxidem

import (
	"testing"
)

func TestNewUUIDv7TokenFormat(t *testing.T) {
	token, err := NewUUIDv7Token()
	if err != nil {
		t.Fatalf("NewUUIDv7Token() returned error: %v", err)
	}

	// UUID string is exactly 36 characters (8-4-4-4-12)
	if len(token) != 36 {
		t.Errorf("token length: got %d, want 36 (%q)", len(token), token)
	}

	// Check for hyphens at correct positions
	if token[8] != '-' || token[13] != '-' || token[18] != '-' || token[23] != '-' {
		t.Errorf("token has wrong hyphen positions: %q", token)
	}
}

func TestNewUUIDv7TokenIsVersion7(t *testing.T) {
	token, err := NewUUIDv7Token()
	if err != nil {
		t.Fatalf("NewUUIDv7Token() returned error: %v", err)
	}

	// The version nibble is at position 14 (the 13th character is '-', so char 14)
	// UUID format: 00000000-0000-Vxxx-xxxx-xxxxxxxxxxxx
	// V is at index 14, should be '7'
	if len(token) > 14 && token[14] != '7' {
		t.Errorf("UUID version: got %c, want '7' in token %q", token[14], token)
	}
}

func TestNewUUIDv7TokenIsVariant(t *testing.T) {
	token, err := NewUUIDv7Token()
	if err != nil {
		t.Fatalf("NewUUIDv7Token() returned error: %v", err)
	}

	// The variant nibble is at position 19 (the 18th char is '-', so char 19)
	// UUID format: 00000000-0000-7000-Vxxx-xxxxxxxxxxxx
	// V should be '8', '9', 'a', or 'b' (10xx variant)
	if len(token) > 19 {
		v := token[19]
		if v != '8' && v != '9' && v != 'a' && v != 'b' && v != 'A' && v != 'B' {
			t.Errorf("UUID variant: got %c, want 8/a/b in token %q", v, token)
		}
	}
}

func TestNewUUIDv7TokenIsRandom(t *testing.T) {
	// Two consecutive calls should produce different tokens
	t1, err1 := NewUUIDv7Token()
	if err1 != nil {
		t.Fatalf("first NewUUIDv7Token() failed: %v", err1)
	}
	t2, err2 := NewUUIDv7Token()
	if err2 != nil {
		t.Fatalf("second NewUUIDv7Token() failed: %v", err2)
	}

	if t1 == t2 {
		t.Errorf("two successive tokens are identical: %q", t1)
	}
}
