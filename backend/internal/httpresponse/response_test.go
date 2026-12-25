package httpresponse

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"

	"github.com/GeWuYou/mergerail/internal/diagnosticid"
	"github.com/GeWuYou/mergerail/internal/diagnostics"
	"github.com/GeWuYou/mergerail/internal/requestid"
	"github.com/gin-gonic/gin"
)

func TestWriterSingleCompletionLogAndSanitization(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var logBuf bytes.Buffer
	logger, _ := diagnostics.NewDynamicLogger(&logBuf, "debug")
	w := NewWriter(logger)

	r := gin.New()
	r.Use(requestid.Middleware(), w.RequestLog(), w.Recovery())
	r.GET("/bad", func(c *gin.Context) {
		SetOperation(c, "BadInputOp")
		w.WriteError(c, http.StatusBadRequest, "bad_input", "missing field")
	})
	r.GET("/boom", func(c *gin.Context) {
		SetOperation(c, "BoomOp")
		w.InternalError(c, errors.New("password=secret-db-password-leak"))
	})
	r.GET("/panic", func(c *gin.Context) {
		SetOperation(c, "PanicOp")
		panic("token=mrk_supersecretvalue123456")
	})
	r.GET("/ok", func(c *gin.Context) {
		SetOperation(c, "OkOp")
		c.String(http.StatusOK, "pong")
	})

	assertWriteErrorSanitization(t, r, &logBuf)
	assertInternalErrorSanitization(t, r, &logBuf)
	assertPanicRecoverySanitization(t, r, &logBuf)

	// 4. RequestLog records 200 outcome=succeeded and NewWriter(nil) works safely.
	logBuf.Reset()
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ok", nil))
	if rec.Code != http.StatusOK || !strings.Contains(logBuf.String(), `"outcome":"succeeded"`) {
		t.Fatalf("expected 200 succeeded request log, status=%d log=%s", rec.Code, logBuf.String())
	}
	if NewWriter(nil).logger == nil {
		t.Fatalf("expected NewWriter(nil) to initialize default logger")
	}
}

func assertWriteErrorSanitization(t *testing.T, r *gin.Engine, logBuf *bytes.Buffer) {
	t.Helper()
	// 1. WriteError preserves status, code, message, and server-generated UUIDv7 request_id.
	logBuf.Reset()
	req := httptest.NewRequest(http.MethodGet, "/bad", nil)
	req.Header.Set(requestid.HeaderName, "forged-req-400")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
	var env ErrorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode error envelope: %v", err)
	}
	if env.Code != "bad_input" || env.Message != "missing field" || !diagnosticid.Valid(env.RequestID) || env.RequestID == "forged-req-400" {
		t.Fatalf("unexpected envelope: %+v", env)
	}
	var event map[string]any
	if err := json.Unmarshal(logBuf.Bytes(), &event); err != nil {
		t.Fatalf("unmarshal single log line: %v (raw=%s)", err, logBuf.String())
	}
	if event["outcome"] != "rejected" || event["error_code"] != "bad_input" || event["operation"] != "BadInputOp" ||
		event["request_id"] != env.RequestID || event["diagnostic_id"] != env.RequestID || event["diagnostic_origin"] != "backend" {
		t.Fatalf("unexpected 400 log event: %+v", event)
	}
}

func assertInternalErrorSanitization(t *testing.T, r *gin.Engine, logBuf *bytes.Buffer) {
	t.Helper()
	// 2. InternalError emits ONE completion event (no duplicate error log) and scrubs secrets.
	logBuf.Reset()
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/boom", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "secret-db-password-leak") {
		t.Fatalf("InternalError leaked internal cause in HTTP body: %s", rec.Body.String())
	}
	if strings.Count(logBuf.String(), "HTTP request completed") != 1 {
		t.Fatalf("expected exactly one completion log, got: %s", logBuf.String())
	}
	if strings.Contains(logBuf.String(), "secret-db-password-leak") {
		t.Fatalf("expected password to be redacted in log, got: %s", logBuf.String())
	}
	var event map[string]any
	if err := json.Unmarshal(logBuf.Bytes(), &event); err != nil {
		t.Fatalf("unmarshal 500 log: %v", err)
	}
	if event["level"] != "ERROR" || event["outcome"] != "failed" || event["category"] != "unexpected" || event["error_code"] != "internal_error" {
		t.Fatalf("unexpected 500 event: %+v", event)
	}
}

func assertPanicRecoverySanitization(t *testing.T, r *gin.Engine, logBuf *bytes.Buffer) {
	t.Helper()
	// 3. Recovery catches panics, emits ONE completion event with sanitized symbol:line stack (no debug.Stack paths).
	logBuf.Reset()
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/panic", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on panic, got %d", rec.Code)
	}
	var env ErrorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode panic envelope: %v", err)
	}
	if env.Code != "internal_error" || !diagnosticid.Valid(env.RequestID) {
		t.Fatalf("unexpected panic envelope: %+v", env)
	}
	logStr := logBuf.String()
	if strings.Count(logStr, "HTTP request completed") != 1 {
		t.Fatalf("expected single completion log on panic, got: %s", logStr)
	}
	if strings.Contains(logStr, "mrk_supersecretvalue123456") || strings.Contains(logStr, ".go:") {
		t.Fatalf("panic log leaked token or file path: %s", logStr)
	}
	if !strings.Contains(logStr, `"stack"`) || !strings.Contains(logStr, `"outcome":"failed"`) {
		t.Fatalf("expected stack and failed outcome in panic log: %s", logStr)
	}
}

type failingWriteRecorder struct {
	*httptest.ResponseRecorder
	err error
}

func (w failingWriteRecorder) Write([]byte) (int, error)       { return 0, w.err }
func (w failingWriteRecorder) WriteString(string) (int, error) { return 0, w.err }

func TestClientDisconnectClassifiesAsCanceledNotServerError(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for _, cause := range []error{syscall.EPIPE, syscall.ECONNRESET} {
		var logBuf bytes.Buffer
		logger, _ := diagnostics.NewDynamicLogger(&logBuf, "debug")
		w := NewWriter(logger)

		r := gin.New()
		r.Use(requestid.Middleware(), w.RequestLog(), w.Recovery())
		r.GET("/stream", func(c *gin.Context) {
			c.Status(http.StatusOK)
			_, _ = c.Writer.Write([]byte("chunk"))
		})

		rec := failingWriteRecorder{ResponseRecorder: httptest.NewRecorder(), err: fmt.Errorf("write tcp: %w", cause)}
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/stream", nil))

		var event map[string]any
		if err := json.Unmarshal(logBuf.Bytes(), &event); err != nil {
			t.Fatalf("unmarshal disconnect log: %v (raw=%s)", err, logBuf.String())
		}
		if event["level"] != "INFO" || event["outcome"] != "canceled" || event["category"] != "canceled" {
			t.Fatalf("expected INFO canceled event for %v, got: %+v", cause, event)
		}
	}
}

func TestUnexpectedResponseWriteFailureClassifiesAsFailed(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var logBuf bytes.Buffer
	logger, _ := diagnostics.NewDynamicLogger(&logBuf, "debug")
	w := NewWriter(logger)

	r := gin.New()
	r.Use(requestid.Middleware(), w.RequestLog(), w.Recovery())
	r.GET("/data", func(c *gin.Context) {
		c.Status(http.StatusOK)
		_, _ = c.Writer.WriteString("payload")
	})

	rec := failingWriteRecorder{ResponseRecorder: httptest.NewRecorder(), err: errors.New("encoder broken")}
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/data", nil))

	var event map[string]any
	if err := json.Unmarshal(logBuf.Bytes(), &event); err != nil {
		t.Fatalf("unmarshal write failure log: %v", err)
	}
	if event["level"] != "ERROR" || event["outcome"] != "failed" || event["category"] != "unexpected" {
		t.Fatalf("expected ERROR failed event for unexpected write failure, got: %+v", event)
	}
}

func TestRecordRejectionLogsRejectedCategory(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var logBuf bytes.Buffer
	logger, _ := diagnostics.NewDynamicLogger(&logBuf, "debug")
	w := NewWriter(logger)

	r := gin.New()
	r.Use(requestid.Middleware(), w.RequestLog(), w.Recovery())
	r.POST("/rerun", func(c *gin.Context) {
		SetOperation(c, "RerunFailedQueueItem")
		RecordRejection(c, "not_found", errors.New("not found"))
		c.JSON(http.StatusNotFound, map[string]string{"code": "not_found"})
	})

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/rerun", nil))

	var event map[string]any
	if err := json.Unmarshal(logBuf.Bytes(), &event); err != nil {
		t.Fatalf("unmarshal rejection log: %v (raw=%s)", err, logBuf.String())
	}
	if event["level"] != "INFO" || event["outcome"] != "rejected" || event["category"] != "rejected" {
		t.Fatalf("expected INFO rejected category, got: %+v", event)
	}
}
