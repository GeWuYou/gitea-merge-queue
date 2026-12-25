package httpresponse

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/GeWuYou/mergerail/internal/requestid"
	"github.com/gin-gonic/gin"
)

// ErrorDetail describes one structured field or parameter validation failure.
type ErrorDetail struct {
	Location   string `json:"location"`
	Path       string `json:"path"`
	Code       string `json:"code"`
	Message    string `json:"message"`
	MessageKey string `json:"message_key,omitempty"`
}

// ErrorEnvelope is the canonical JSON error body returned by the HTTP boundary.
type ErrorEnvelope struct {
	Code       string        `json:"code"`
	Message    string        `json:"message"`
	MessageKey string        `json:"message_key,omitempty"`
	RequestID  string        `json:"request_id,omitempty"`
	Details    []ErrorDetail `json:"details,omitempty"`
}

// MessageKeyForCode returns the stable client i18n lookup key for an API error code.
func MessageKeyForCode(code string) string {
	if code == "" {
		return ""
	}
	return "error." + code
}

// AllErrorCodes returns every canonical HTTP API error code exposed by MergeRail.
func AllErrorCodes() []string {
	return []string{
		"admin_lockout",
		"already_queued",
		"bad_request",
		"cursor_filter_mismatch",
		"forbidden",
		"internal_error",
		"invalid_cursor",
		"invalid_naming",
		"invalid_policy",
		"last_admin",
		"not_found",
		"not_ready",
		"notify_channel_already_exists",
		"pr_not_open",
		"rate_limited",
		"rerun_failed_unavailable",
		"role_already_exists",
		"role_in_use",
		"role_not_found",
		"self_delete_forbidden",
		"stream_capacity_exceeded",
		"stream_unavailable",
		"streaming_unsupported",
		"system_role_protected",
		"token_reused",
		"unauthorized",
		"update_in_progress",
		"user_already_exists",
		"user_not_found",
		"version_conflict",
	}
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
	w.WriteErrorWithDetails(c, status, code, message, MessageKeyForCode(code), nil)
}

// WriteErrorWithDetails writes a sanitized error envelope with structured message_key and field details.
func (w *Writer) WriteErrorWithDetails(c *gin.Context, status int, code, message, messageKey string, details []ErrorDetail) {
	if record := requestRecord(c); record != nil && code != "" {
		record.Lock()
		record.code = code
		record.Unlock()
	}
	reqID := requestid.FromContext(c)
	if reqID != "" {
		c.Header(requestid.HeaderName, reqID)
	}
	if messageKey == "" && code != "" {
		messageKey = MessageKeyForCode(code)
	}
	c.AbortWithStatusJSON(status, ErrorEnvelope{
		Code:       code,
		Message:    message,
		MessageKey: messageKey,
		RequestID:  reqID,
		Details:    details,
	})
}

// InternalError records the internal cause on the request diagnostic and responds with a safe 500 envelope.
func (w *Writer) InternalError(c *gin.Context, err error) {
	RecordFailure(c, err)
	if !c.Writer.Written() {
		w.WriteError(c, http.StatusInternalServerError, "internal_error", "internal server error")
		return
	}
	c.Abort()
}

// RequestLog wraps each request and emits a single structured JSON completion event.
func (w *Writer) RequestLog() gin.HandlerFunc {
	return func(c *gin.Context) {
		started := time.Now()
		record := &requestDiagnostic{operation: "unmatched"}
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), diagnosticKey{}, record))
		c.Writer = &diagnosticResponseWriter{ResponseWriter: c.Writer, ctx: c.Request.Context()}
		defer func() {
			record.Lock()
			defer record.Unlock()
			writeRequestLog(w.logger, c, started, record)
		}()
		c.Next()
	}
}

// Recovery catches panics, records sanitized causes and stack frames, and returns a safe 500 response.
func (w *Writer) Recovery() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if r := recover(); r != nil {
				RecordPanic(c, r)
				if !c.Writer.Written() {
					w.WriteError(c, http.StatusInternalServerError, "internal_error", "internal server error")
				}
				c.Abort()
			}
		}()
		c.Next()
	}
}
