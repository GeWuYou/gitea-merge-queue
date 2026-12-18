package httpresponse

import (
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"

	"github.com/GeWuYou/gitea-merge-queue/internal/requestid"
	"github.com/gin-gonic/gin"
)

// ErrorEnvelope is the canonical JSON error body returned by the HTTP boundary.
type ErrorEnvelope struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id,omitempty"`
}

// Writer centralizes structured request logging, recovery, and canonical error responses.
type Writer struct {
	logger *slog.Logger
}

// NewWriter creates an HTTP response writer backed by slog.
func NewWriter(logger *slog.Logger) *Writer {
	if logger == nil {
		logger = slog.Default()
	}
	return &Writer{logger: logger}
}

// WriteError writes a sanitized error envelope without leaking internal details.
func (w *Writer) WriteError(c *gin.Context, status int, code, message string) {
	reqID := requestid.FromContext(c)
	c.AbortWithStatusJSON(status, ErrorEnvelope{
		Code:      code,
		Message:   message,
		RequestID: reqID,
	})
}

// InternalError logs the internal cause with request_id and responds with a safe 500 envelope.
func (w *Writer) InternalError(c *gin.Context, err error) {
	reqID := requestid.FromContext(c)
	w.logger.Error("http internal error",
		"request_id", reqID,
		"method", c.Request.Method,
		"route", c.FullPath(),
		"error", err,
	)
	w.WriteError(c, http.StatusInternalServerError, "internal_error", "internal server error")
}

// RequestLog emits a single structured JSON completion event per request.
func (w *Writer) RequestLog() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		status := c.Writer.Status()
		route := c.FullPath()
		if route == "" {
			route = c.Request.URL.Path
		}
		outcome := "ok"
		if status >= 500 {
			outcome = "server_error"
		} else if status >= 400 {
			outcome = "client_error"
		}
		level := slog.LevelInfo
		if status >= 500 {
			level = slog.LevelError
		} else if status >= 400 {
			level = slog.LevelWarn
		}
		w.logger.Log(c.Request.Context(), level, "http request",
			"request_id", requestid.FromContext(c),
			"method", c.Request.Method,
			"route", route,
			"status", status,
			"duration_ms", time.Since(start).Milliseconds(),
			"outcome", outcome,
		)
	}
}

// Recovery catches panics, logs structured diagnostics, and returns a safe 500 response.
func (w *Writer) Recovery() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if r := recover(); r != nil {
				w.logger.Error("http panic recovered",
					"request_id", requestid.FromContext(c),
					"method", c.Request.Method,
					"route", c.FullPath(),
					"panic", fmt.Sprint(r),
					"stack", string(debug.Stack()),
				)
				if !c.Writer.Written() {
					w.WriteError(c, http.StatusInternalServerError, "internal_error", "internal server error")
				}
			}
		}()
		c.Next()
	}
}
