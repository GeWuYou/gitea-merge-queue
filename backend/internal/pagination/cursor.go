// Package pagination implements integrity-checked opaque keyset cursors bound to normalized query filters.
package pagination

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/businessid"
)

const cursorVersion = 1

var (
	// ErrInvalidCursor indicates a malformed, corrupted, or signature-failed cursor token.
	ErrInvalidCursor = errors.New("invalid pagination cursor")
	// ErrCursorFilterMismatch indicates the cursor was issued for a different endpoint or filter set.
	ErrCursorFilterMismatch = errors.New("pagination cursor does not match active filters")
)

// CursorPosition represents a validated (created_at, id) keyset tie-breaker position.
type CursorPosition struct {
	CreatedAt string
	ID        string
}

type cursorPayload struct {
	V          int    `json:"v"`
	Scope      string `json:"s"`
	FilterHash string `json:"fh"`
	CreatedAt  string `json:"t"`
	ID         string `json:"id"`
}

// HashFilters returns a deterministic hex digest of normalized filter parameters.
func HashFilters(normalized any) string {
	raw, _ := json.Marshal(normalized)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// FormatCursorTime formats a timestamp consistently with SQLite RFC3339Nano storage.
func FormatCursorTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

// EncodeCursor creates an opaque base64url + HMAC-SHA256 cursor bound to scope and filterHash.
func EncodeCursor(secret []byte, scope, filterHash string, createdAt time.Time, id string) (string, error) {
	if len(secret) < 16 || strings.TrimSpace(scope) == "" || !businessid.Valid(id) || createdAt.IsZero() {
		return "", ErrInvalidCursor
	}
	payload := cursorPayload{
		V:          cursorVersion,
		Scope:      scope,
		FilterHash: filterHash,
		CreatedAt:  FormatCursorTime(createdAt),
		ID:         id,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(raw)
	sig := computeMAC(secret, encoded)
	return encoded + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// DecodeCursor verifies the HMAC signature, schema, UUIDv7 ID, scope, and filter binding.
func DecodeCursor(secret []byte, rawCursor, expectedScope, expectedFilterHash string) (CursorPosition, error) {
	trimmed := strings.TrimSpace(rawCursor)
	if len(secret) < 16 || trimmed == "" {
		return CursorPosition{}, ErrInvalidCursor
	}
	encoded, sigB64, ok := strings.Cut(trimmed, ".")
	if !ok || encoded == "" || sigB64 == "" || strings.Contains(sigB64, ".") {
		return CursorPosition{}, ErrInvalidCursor
	}
	gotSig, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil {
		return CursorPosition{}, ErrInvalidCursor
	}
	expectedSig := computeMAC(secret, encoded)
	if !hmac.Equal(gotSig, expectedSig) {
		return CursorPosition{}, ErrInvalidCursor
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return CursorPosition{}, ErrInvalidCursor
	}
	var payload cursorPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return CursorPosition{}, ErrInvalidCursor
	}
	if payload.V != cursorVersion || payload.CreatedAt == "" || !businessid.Valid(payload.ID) {
		return CursorPosition{}, ErrInvalidCursor
	}
	if _, err := time.Parse(time.RFC3339Nano, payload.CreatedAt); err != nil {
		return CursorPosition{}, ErrInvalidCursor
	}
	if payload.Scope != expectedScope || payload.FilterHash != expectedFilterHash {
		return CursorPosition{}, ErrCursorFilterMismatch
	}
	return CursorPosition{
		CreatedAt: payload.CreatedAt,
		ID:        payload.ID,
	}, nil
}

func computeMAC(secret []byte, data string) []byte {
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(data))
	return mac.Sum(nil)
}
