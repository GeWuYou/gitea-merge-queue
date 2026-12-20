// Package httpresponse provides structured HTTP error envelopes, recovery, and completion logging.
package httpresponse

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"sync"
	"syscall"
	"time"

	"github.com/GeWuYou/mergerail/internal/diagnostics"
	"github.com/GeWuYou/mergerail/internal/requestid"
	"github.com/gin-gonic/gin"
)

type diagnosticKey struct{}

type requestDiagnostic struct {
	sync.Mutex
	operation       string
	code            string
	causes          []error
	rejectionCauses []error
	stack           []string
	clientCanceled  bool
	serverFailed    bool
}

func requestRecord(ctx context.Context) *requestDiagnostic {
	if ctx == nil {
		return nil
	}
	if c, ok := ctx.(*gin.Context); ok {
		if c == nil || c.Request == nil {
			return nil
		}
		ctx = c.Request.Context()
	}
	record, _ := ctx.Value(diagnosticKey{}).(*requestDiagnostic)
	return record
}

// RecordFailure preserves an internal failure cause until the single request completion event.
func RecordFailure(ctx context.Context, err error) {
	if err == nil {
		err = errors.New("internal error boundary received no cause")
	}
	if record := requestRecord(ctx); record != nil {
		record.Lock()
		defer record.Unlock()
		record.causes = append(record.causes, err)
		record.code = "internal_error"
		record.serverFailed = true
		return
	}
	diagnostics.Log(ctx, "http_without_request_context", err)
}

// RecordPanic records a recovered panic cause and sanitized symbol:line stack on the request diagnostic.
func RecordPanic(ctx context.Context, recovered any) {
	cause, ok := recovered.(error)
	if !ok {
		cause = fmt.Errorf("HTTP panic: %s", diagnostics.SafeText(fmt.Sprint(recovered)))
	}
	stack := diagnostics.Stack()
	if record := requestRecord(ctx); record != nil {
		record.Lock()
		defer record.Unlock()
		record.causes = append(record.causes, cause)
		record.code = "internal_error"
		record.stack = stack
		record.serverFailed = true
		return
	}
	diagnostics.Log(ctx, "http_panic_without_request_context", cause, "stack", stack)
}

// RecordRejection records a sanitized client or expected domain rejection cause without elevating to ERROR.
func RecordRejection(ctx context.Context, code string, err error) {
	record := requestRecord(ctx)
	if record == nil {
		return
	}
	record.Lock()
	defer record.Unlock()
	if code != "" {
		record.code = code
	}
	if err != nil {
		record.rejectionCauses = append(record.rejectionCauses, err)
	}
}

func isClientDisconnect(err error) bool {
	return errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, context.Canceled)
}

// RecordResponseWriteFailure classifies client socket disconnects separately from server failures
// so already-started HTTP 200 responses do not log as internal server errors.
func RecordResponseWriteFailure(ctx context.Context, err error) {
	if err == nil {
		return
	}
	if !isClientDisconnect(err) {
		RecordFailure(ctx, err)
		return
	}
	if record := requestRecord(ctx); record != nil {
		record.Lock()
		defer record.Unlock()
		record.causes = append(record.causes, err)
		record.clientCanceled = true
	}
}

// SetOperation associates an OpenAPI operationId or route operation name with this request.
func SetOperation(ctx context.Context, operation string) {
	if operation == "" {
		return
	}
	if record := requestRecord(ctx); record != nil {
		record.Lock()
		record.operation = operation
		record.Unlock()
	}
}

// RecordResponseCode extracts the machine-readable error code from a generated response struct
// without logging response text or payloads.
func RecordResponseCode(ctx context.Context, response any) {
	record := requestRecord(ctx)
	if record == nil || response == nil {
		return
	}
	code := extractResponseCode(reflect.ValueOf(response))
	if code == "" {
		return
	}
	record.Lock()
	record.code = code
	record.Unlock()
}

func extractResponseCode(value reflect.Value) string {
	if !value.IsValid() {
		return ""
	}
	if value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return ""
		}
		value = value.Elem()
	}
	if value.Kind() != reflect.Struct {
		return ""
	}
	if field := value.FieldByName("Code"); field.IsValid() && field.Kind() == reflect.String {
		return field.String()
	}
	if body := value.FieldByName("Body"); body.IsValid() && body.Kind() == reflect.Struct {
		if field := body.FieldByName("Code"); field.IsValid() && field.Kind() == reflect.String {
			return field.String()
		}
		if env := body.FieldByName("Error"); env.IsValid() && env.Kind() == reflect.Struct {
			if field := env.FieldByName("Code"); field.IsValid() && field.Kind() == reflect.String {
				return field.String()
			}
		}
	}
	return ""
}

func writeRequestLog(logger *slog.Logger, c *gin.Context, started time.Time, record *requestDiagnostic) {
	level, outcome := slog.LevelInfo, "succeeded"
	status := c.Writer.Status()
	if status >= 400 {
		outcome = "rejected"
	}
	if status >= 500 && len(record.causes) == 0 && len(record.rejectionCauses) == 0 {
		record.causes = append(record.causes, errors.New("server failure missing cause"))
	}
	reqID := requestid.FromContext(c)
	attrs := []any{
		"request_id", reqID,
		"diagnostic_id", reqID,
		"diagnostic_origin", "backend",
		"operation", record.operation,
		"route", c.FullPath(),
		"method", c.Request.Method,
		"status", status,
		"duration_ms", time.Since(started).Milliseconds(),
		"error_code", record.code,
	}
	if len(record.causes) > 0 {
		var causeAttrs []any
		level, outcome, causeAttrs = classifyCauses(record)
		attrs = append(attrs, causeAttrs...)
	} else if len(record.rejectionCauses) > 0 {
		err := errors.Join(record.rejectionCauses...)
		attrs = append(attrs, "category", diagnostics.Category(err), "causes", diagnostics.Cause(err))
	}
	if len(record.stack) > 0 {
		attrs = append(attrs, "stack", record.stack)
	}
	attrs = append(attrs, "outcome", outcome)
	logger.Log(c.Request.Context(), level, "HTTP request completed", attrs...)
}

func classifyCauses(record *requestDiagnostic) (slog.Level, string, []any) {
	err := errors.Join(record.causes...)
	category := diagnostics.Category(err)
	if category == "canceled" || (record.clientCanceled && !record.serverFailed) {
		return slog.LevelInfo, "canceled", []any{"category", "canceled", "causes", diagnostics.Cause(err)}
	}
	return slog.LevelError, "failed", []any{"category", category, "causes", diagnostics.Cause(err)}
}

// diagnosticResponseWriter captures write failures at the HTTP response boundary.
type diagnosticResponseWriter struct {
	gin.ResponseWriter
	ctx context.Context
}

func (w *diagnosticResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *diagnosticResponseWriter) Write(data []byte) (int, error) {
	n, err := w.ResponseWriter.Write(data)
	if err != nil {
		RecordResponseWriteFailure(w.ctx, err)
	}
	return n, err
}

func (w *diagnosticResponseWriter) WriteString(data string) (int, error) {
	n, err := w.ResponseWriter.WriteString(data)
	if err != nil {
		RecordResponseWriteFailure(w.ctx, err)
	}
	return n, err
}
