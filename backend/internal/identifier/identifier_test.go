package identifier

import (
	"errors"
	"strings"
	"testing"
	"time"
)

type failingReader struct{ err error }

func (f failingReader) Read([]byte) (int, error) { return 0, f.err }

func TestNewV7AndValidV7(t *testing.T) {
	id, err := NewV7()
	if err != nil {
		t.Fatalf("NewV7 returned unexpected error: %v", err)
	}
	if !ValidV7(id) {
		t.Fatalf("NewV7 returned non-canonical UUIDv7: %q", id)
	}
	if id != strings.ToLower(id) {
		t.Fatalf("expected lowercase UUIDv7, got %q", id)
	}

	validCases := []string{
		id,
		"01960c9e-1a2b-7c3d-8e4f-5a6b7c8d9e0f",
		"01960c9e-1a2b-7c3d-9e4f-5a6b7c8d9e0f",
		"01960c9e-1a2b-7c3d-ae4f-5a6b7c8d9e0f",
		"01960c9e-1a2b-7c3d-be4f-5a6b7c8d9e0f",
	}
	for _, tc := range validCases {
		if !ValidV7(tc) {
			t.Fatalf("expected ValidV7(%q) == true", tc)
		}
	}

	invalidCases := []string{
		"",
		strings.ToUpper(id),
		"550e8400-e29b-41d4-a716-446655440000", // UUIDv4
		"01960c9e-1a2b-7c3d-ce4f-5a6b7c8d9e0f", // invalid variant nibble
		"01960c9e-1a2b-7c3d-7e4f-5a6b7c8d9e0f", // invalid variant nibble
		" " + id,
		id + "\n",
		"not-a-uuid",
	}
	for _, tc := range invalidCases {
		if ValidV7(tc) {
			t.Fatalf("expected ValidV7(%q) == false", tc)
		}
	}
}

func TestNewV7PropagatesEntropyFailureWithoutFallback(t *testing.T) {
	sentinel := errors.New("entropy source exhausted")
	id, err := newV7(failingReader{err: sentinel})
	if err == nil {
		t.Fatalf("expected error on entropy failure, got id=%q", id)
	}
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected wrapped sentinel error, got %v", err)
	}
	if id != "" {
		t.Fatalf("expected empty id on error (no UUIDv4 fallback), got %q", id)
	}
}

func TestNewV7AtOrdersByTimestampAndSequence(t *testing.T) {
	t1 := time.Date(2025, 1, 15, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2025, 1, 15, 10, 0, 1, 0, time.UTC)
	a, err := NewV7At(t1, 0)
	if err != nil || !ValidV7(a) {
		t.Fatalf("NewV7At(t1, 0) = %q, err=%v", a, err)
	}
	b, err := NewV7At(t1, 1)
	if err != nil || !ValidV7(b) {
		t.Fatalf("NewV7At(t1, 1) = %q, err=%v", b, err)
	}
	c, err := NewV7At(t2, 0)
	if err != nil || !ValidV7(c) {
		t.Fatalf("NewV7At(t2, 0) = %q, err=%v", c, err)
	}
	if a >= b || b >= c {
		t.Fatalf("expected monotonic UUIDv7 order a < b < c, got %q, %q, %q", a, b, c)
	}
}
