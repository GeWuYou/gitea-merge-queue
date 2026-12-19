package diagnostics

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/google/uuid"
)

type ctxKey string

const requestIDKey ctxKey = "request_id"

var defaultLevelVar = new(slog.LevelVar)

// ParseLevel converts a level string ("debug"|"info"|"warn"|"error") into a slog.Level.
func ParseLevel(logLevel string) (slog.Level, bool) {
	switch strings.ToLower(strings.TrimSpace(logLevel)) {
	case "debug":
		return slog.LevelDebug, true
	case "info":
		return slog.LevelInfo, true
	case "warn", "warning":
		return slog.LevelWarn, true
	case "error":
		return slog.LevelError, true
	default:
		return slog.LevelInfo, false
	}
}

// SetLevel updates the live log level on the global logger created by NewLogger.
func SetLevel(logLevel string) bool {
	lvl, ok := ParseLevel(logLevel)
	if !ok {
		return false
	}
	defaultLevelVar.Set(lvl)
	return true
}

// CurrentLevel returns the active level name of the global dynamic logger.
func CurrentLevel() string {
	switch defaultLevelVar.Level() {
	case slog.LevelDebug:
		return "debug"
	case slog.LevelWarn:
		return "warn"
	case slog.LevelError:
		return "error"
	default:
		return "info"
	}
}

// NewLogger creates a structured JSON logger with live dynamic level controlled via SetLevel.
func NewLogger(logLevel string) *slog.Logger {
	lvl, _ := ParseLevel(logLevel)
	defaultLevelVar.Set(lvl)
	handler := slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{
		Level: defaultLevelVar,
	})
	return slog.New(handler)
}

// NewDynamicLogger creates an isolated JSON logger with its own *slog.LevelVar (useful in tests).
func NewDynamicLogger(w io.Writer, logLevel string) (*slog.Logger, *slog.LevelVar) {
	if w == nil {
		w = os.Stderr
	}
	lv := new(slog.LevelVar)
	lvl, _ := ParseLevel(logLevel)
	lv.Set(lvl)
	handler := slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level: lv,
	})
	return slog.New(handler), lv
}

// NewID generates a canonical lowercase UUIDv7 identifier, falling back to UUIDv4 if needed.
func NewID() string {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.NewString()
	}
	return id.String()
}

// WithRequestID binds a request/diagnostic identifier to context.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey, id)
}

// RequestID retrieves the request/diagnostic identifier from context.
func RequestID(ctx context.Context) string {
	if v, ok := ctx.Value(requestIDKey).(string); ok {
		return v
	}
	return ""
}
