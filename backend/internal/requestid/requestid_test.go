package requestid

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/GeWuYou/mergerail/internal/diagnosticid"
	"github.com/GeWuYou/mergerail/internal/diagnostics"
	"github.com/gin-gonic/gin"
)

func TestMiddlewareAlwaysGeneratesFreshUUIDv7AndIgnoresInboundHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)

	r := gin.New()
	r.Use(Middleware())
	var seenGin, seenStdCtx string
	r.GET("/probe", func(c *gin.Context) {
		seenGin = FromContext(c)
		seenStdCtx = diagnostics.RequestID(c.Request.Context())
		c.Status(http.StatusNoContent)
	})

	// 1. Missing header generates canonical lowercase UUIDv7.
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/probe", nil))
	hdr := rec.Header().Get(HeaderName)
	if !diagnosticid.Valid(hdr) {
		t.Fatalf("expected canonical lowercase UUIDv7, got %q", hdr)
	}
	if seenGin != hdr || seenStdCtx != hdr {
		t.Fatalf("context mismatch: hdr=%q gin=%q ctx=%q", hdr, seenGin, seenStdCtx)
	}

	// 2. Forged inbound X-Request-ID / X-Request-Id (including spoofed UUIDv7, CRLF, and overlong strings)
	// MUST be ignored and replaced with a fresh server-generated UUIDv7.
	forgedInputs := []struct {
		header string
		value  string
	}{
		{"X-Request-ID", "trace-abc-123"},
		{"X-Request-Id", "  spoofed-id  "},
		{"X-Request-Id", "forged\r\nX-Injected: evil"},
		{"X-Request-ID", "01960c9e-1a2b-7c3d-8e4f-5a6b7c8d9e0f"},
		{"X-Request-ID", strings.Repeat("a", 128)},
	}
	for _, tc := range forgedInputs {
		req := httptest.NewRequest(http.MethodGet, "/probe", nil)
		req.Header.Set(tc.header, tc.value)
		rec = httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		got := rec.Header().Get(HeaderName)
		if !diagnosticid.Valid(got) {
			t.Fatalf("forged %s=%q was not replaced with canonical UUIDv7, got %q", tc.header, tc.value, got)
		}
		if got == strings.TrimSpace(tc.value) || strings.Contains(got, "forged") || strings.Contains(got, "trace-abc") {
			t.Fatalf("inbound header %s=%q leaked into response %q", tc.header, tc.value, got)
		}
		if seenGin != got || seenStdCtx != got {
			t.Fatalf("context mismatch after ignoring forged header: hdr=%q gin=%q ctx=%q", got, seenGin, seenStdCtx)
		}
	}
}

func TestMiddlewareGeneratorFailureAbortsSafely(t *testing.T) {
	gin.SetMode(gin.TestMode)

	genErr := errors.New("csprng unavailable")
	var capturedErr error
	var handlerCalled bool

	r := gin.New()
	r.Use(middleware(
		func() (string, error) { return "", genErr },
		func(c *gin.Context, err error) {
			capturedErr = err
			defaultFailureHandler(c, err)
		},
	))
	r.GET("/probe", func(c *gin.Context) {
		handlerCalled = true
		c.Status(http.StatusOK)
	})

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/probe", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on generator failure, got %d", rec.Code)
	}
	if handlerCalled {
		t.Fatal("downstream handler must not execute when request ID generation fails")
	}
	if !errors.Is(capturedErr, genErr) {
		t.Fatalf("expected failure handler to receive %v, got %v", genErr, capturedErr)
	}
	if strings.Contains(rec.Body.String(), "csprng unavailable") {
		t.Fatalf("error response leaked generator error: %s", rec.Body.String())
	}
	if rec.Header().Get(HeaderName) != "" {
		t.Fatalf("expected empty %s header on generator failure, got %q", HeaderName, rec.Header().Get(HeaderName))
	}
}

func TestFromContextFallbacks(t *testing.T) {
	gin.SetMode(gin.TestMode)

	if got := FromContext(nil); got != "" { //nolint:staticcheck // verifies nil-safety
		t.Fatalf("expected empty string for nil context, got %q", got)
	}
	var nilGin *gin.Context
	if got := FromContext(nilGin); got != "" {
		t.Fatalf("expected empty string for nil *gin.Context, got %q", got)
	}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req = req.WithContext(diagnostics.WithRequestID(req.Context(), "std-ctx-id"))
	c.Request = req
	if got := FromContext(c); got != "std-ctx-id" {
		t.Fatalf("expected fallback to standard context request id, got %q", got)
	}

	stdCtx := diagnosticid.WithContext(context.Background(), "plain-ctx-id")
	if got := FromContext(stdCtx); got != "plain-ctx-id" {
		t.Fatalf("expected plain context request id, got %q", got)
	}
}
