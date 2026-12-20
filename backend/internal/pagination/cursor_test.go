package pagination

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/businessid"
)

func TestCursorRoundTripTamperAndFilterMismatch(t *testing.T) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	id, err := businessid.New()
	if err != nil {
		t.Fatalf("businessid.New: %v", err)
	}
	ts := time.Date(2026, 12, 20, 12, 0, 0, 123456000, time.UTC)
	fh := HashFilters(map[string]any{"repo": "acme/app", "kind": "merged"})

	tok, err := EncodeCursor(secret, "events", fh, ts, id)
	if err != nil {
		t.Fatalf("EncodeCursor: %v", err)
	}

	pos, err := DecodeCursor(secret, tok, "events", fh)
	if err != nil {
		t.Fatalf("DecodeCursor: %v", err)
	}
	if pos.ID != id || pos.CreatedAt != FormatCursorTime(ts) {
		t.Fatalf("unexpected position: %+v", pos)
	}

	// Tampered signature must fail with ErrInvalidCursor.
	parts := strings.Split(tok, ".")
	tampered := parts[0] + ".AAAA" + parts[1][4:]
	if _, err := DecodeCursor(secret, tampered, "events", fh); !errors.Is(err, ErrInvalidCursor) {
		t.Fatalf("expected ErrInvalidCursor on tampered sig, got %v", err)
	}

	// Wrong secret must fail with ErrInvalidCursor.
	if _, err := DecodeCursor([]byte("fedcba9876543210fedcba9876543210"), tok, "events", fh); !errors.Is(err, ErrInvalidCursor) {
		t.Fatalf("expected ErrInvalidCursor on wrong secret, got %v", err)
	}

	// Filter mismatch must fail with ErrCursorFilterMismatch.
	otherFH := HashFilters(map[string]any{"repo": "acme/other", "kind": "merged"})
	if _, err := DecodeCursor(secret, tok, "events", otherFH); !errors.Is(err, ErrCursorFilterMismatch) {
		t.Fatalf("expected ErrCursorFilterMismatch, got %v", err)
	}

	// Scope mismatch must fail with ErrCursorFilterMismatch.
	if _, err := DecodeCursor(secret, tok, "audit_logs", fh); !errors.Is(err, ErrCursorFilterMismatch) {
		t.Fatalf("expected ErrCursorFilterMismatch on scope mismatch, got %v", err)
	}
}
