// Package diagnosticid owns canonical diagnostic identifiers independently of transport.
package diagnosticid

import (
	"context"

	"github.com/GeWuYou/mergerail/internal/identifier"
)

// New generates one canonical diagnostic identifier independently of transport.
func New() (string, error) { return identifier.NewV7() }

// Valid recognizes canonical lowercase UUIDv7 diagnostic identifiers.
func Valid(id string) bool { return identifier.ValidV7(id) }

type contextKey struct{}

// WithContext associates a trusted internally generated identifier with an operation.
// It does not validate or adopt external input and is independent of HTTP and tracing.
func WithContext(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, contextKey{}, id)
}

// FromContext returns the operation diagnostic identifier without generating another.
func FromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(contextKey{}).(string)
	return id
}
