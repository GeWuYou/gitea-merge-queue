// Package identifier implements the canonical UUIDv7 representation shared by identifier owners.
package identifier

import (
	"fmt"
	"io"
	"regexp"

	"github.com/google/uuid"
)

// PatternBody is the canonical UUIDv7 grammar for embedding in resource references.
const PatternBody = `[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}`

// Pattern validates one complete lowercase RFC 9562 UUIDv7.
const Pattern = "^" + PatternBody + "$"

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
