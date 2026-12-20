// Package identifier implements the canonical UUIDv7 representation shared by identifier owners.
package identifier

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"io"
	"regexp"
	"time"

	"github.com/google/uuid"
)

// PatternBody is the canonical UUIDv7 grammar for embedding in resource references.
const PatternBody = `[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}`

// Pattern validates one complete lowercase RFC 9562 UUIDv7.
const Pattern = "^" + PatternBody + "$"

// SQLiteUUIDv7Glob is the exact SQLite GLOB pattern matching canonical lowercase RFC 9562 UUIDv7.
const SQLiteUUIDv7Glob = `[0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f]-[0-9a-f][0-9a-f][0-9a-f][0-9a-f]-7[0-9a-f][0-9a-f][0-9a-f]-[89ab][0-9a-f][0-9a-f][0-9a-f]-[0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f]`

// SQLiteIDCheck is the canonical SQLite CHECK constraint expression for entity primary keys.
const SQLiteIDCheck = `length(id) = 36 AND id GLOB '` + SQLiteUUIDv7Glob + `'`

var canonical = regexp.MustCompile(Pattern)

// NewV7 generates an identifier using the operating system cryptographic source.
// Random-source failures propagate directly without falling back to UUIDv4.
func NewV7() (string, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return "", fmt.Errorf("generate UUIDv7: %w", err)
	}
	return id.String(), nil
}

func newV7(source io.Reader) (string, error) {
	id, err := uuid.NewV7FromReader(source)
	if err != nil {
		return "", fmt.Errorf("generate UUIDv7: %w", err)
	}
	return id.String(), nil
}

// ValidV7 requires the canonical lowercase spelling, version 7, and RFC 9562 variant.
func ValidV7(value string) bool { return canonical.MatchString(value) }

// NewV7At generates a canonical lowercase RFC 9562 UUIDv7 seeded from ts and a 12-bit sequence
// counter (used by one-time migrations to preserve historical ordering).
func NewV7At(ts time.Time, seq uint16) (string, error) {
	return newV7At(ts, seq, rand.Reader)
}

func newV7At(ts time.Time, seq uint16, source io.Reader) (string, error) {
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	ms := ts.UTC().UnixMilli()
	if ms < 0 {
		ms = 0
	}
	// Carry overflow beyond 12-bit rand_a into milliseconds to preserve strict monotonicity.
	ms += int64(seq >> 12)
	var b [16]byte
	var tsBuf [8]byte
	binary.BigEndian.PutUint64(tsBuf[:], uint64(ms))
	copy(b[0:6], tsBuf[2:8])

	seq12 := seq & 0x0fff
	b[6] = 0x70 | byte(seq12>>8)
	b[7] = byte(seq12 & 0xff)

	if _, err := io.ReadFull(source, b[8:16]); err != nil {
		return "", fmt.Errorf("generate seeded UUIDv7: %w", err)
	}
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		binary.BigEndian.Uint32(b[0:4]),
		binary.BigEndian.Uint16(b[4:6]),
		binary.BigEndian.Uint16(b[6:8]),
		binary.BigEndian.Uint16(b[8:10]),
		b[10:16],
	), nil
}
