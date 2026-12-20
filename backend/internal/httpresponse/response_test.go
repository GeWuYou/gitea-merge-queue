package httpresponse

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/GeWuYou/mergerail/internal/requestid"
	"github.com/gin-gonic/gin"
)

func TestWriterErrorEnvelopesAndInternalErrorSanitization(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	w := NewWriter(logger)

	r := gin.New()
	r.Use(requestid.Middleware(), w.RequestLog(), w.Recovery())
	r.GET("/bad", func(c *gin.Context) {
		w.WriteError(c, http.StatusBadRequest, "bad_input", "missing field")
	})
	r.GET("/boom", func(c *gin.Context) {
		w.InternalError(c, errors.New("secret-db-password-leak"))
	})
	r.GET("/panic", func(c *gin.Context) {
		panic("unexpected nil deref")
	})
	r.GET("/ok", func(c *gin.Context) {
		c.String(http.StatusOK, "pong")
	})

	// 1. WriteError preserves status, code, message, and request_id.
	req := httptest.NewRequest(http.MethodGet, "/bad", nil)
	req.Header.Set(requestid.HeaderName, "req-400")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
	var env ErrorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode error envelope: %v", err)
	}
	if env.Code != "bad_input" || env.Message != "missing field" || env.RequestID != "req-400" {
		t.Fatalf("unexpected envelope: %+v", env)
	}

	// 2. InternalError logs the cause but never leaks internal error text to HTTP callers.
	req = httptest.NewRequest(http.MethodGet, "/boom", nil)
	req.Header.Set(requestid.HeaderName, "req-500")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "secret-db-password-leak") {
		t.Fatalf("InternalError leaked internal cause in HTTP body: %s", rec.Body.String())
	}
	if !strings.Contains(logBuf.String(), "secret-db-password-leak") {
		t.Fatalf("expected internal cause in structured log, got: %s", logBuf.String())
	}

	// 3. Recovery catches panics and returns sanitized 500 JSON.
	req = httptest.NewRequest(http.MethodGet, "/panic", nil)
	req.Header.Set(requestid.HeaderName, "req-panic")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on panic, got %d", rec.Code)
	}
	env = ErrorEnvelope{}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode panic envelope: %v", err)
	}
	if env.Code != "internal_error" || env.RequestID != "req-panic" {
		t.Fatalf("unexpected panic envelope: %+v", env)
	}
	if !strings.Contains(logBuf.String(), "http panic recovered") {
		t.Fatalf("expected panic log entry")
	}

	// 4. RequestLog records 200 outcome=ok and NewWriter(nil) works safely.
	req = httptest.NewRequest(http.MethodGet, "/ok", nil)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(logBuf.String(), `"outcome":"ok"`) {
		t.Fatalf("expected 200 ok request log, status=%d log=%s", rec.Code, logBuf.String())
	}
	if NewWriter(nil).logger == nil {
		t.Fatalf("expected NewWriter(nil) to initialize default logger")
	}
}
