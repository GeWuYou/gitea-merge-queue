// Package businessid owns opaque identifiers for independent application resources.
// Identifiers never replace authorization, business timestamps, or secret tokens.
package businessid

import "github.com/GeWuYou/mergerail/internal/identifier"

// New allocates a new resource identity on the server.
func New() (string, error) { return identifier.NewV7() }

// Valid accepts only the canonical UUIDv7 resource representation.
func Valid(value string) bool { return identifier.ValidV7(value) }

// Pattern validates one complete lowercase RFC 9562 UUIDv7.
const Pattern = identifier.Pattern

// PatternBody composes resource-reference syntax without duplicating the UUID grammar.
const PatternBody = identifier.PatternBody
