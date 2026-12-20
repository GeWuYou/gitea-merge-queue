package requestid

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/GeWuYou/mergerail/internal/diagnostics"
	"github.com/gin-gonic/gin"
)

func TestMiddlewareGeneratesAndPropagatesRequestID(t *testing.T) {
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
	if len(hdr) != 36 || hdr != strings.ToLower(hdr) {
		t.Fatalf("expected 36-char lowercase UUIDv7, got %q", hdr)
	}
	if seenGin != hdr || seenStdCtx != hdr {
		t.Fatalf("context mismatch: hdr=%q gin=%q ctx=%q", hdr, seenGin, seenStdCtx)
	}

	// 2. Valid incoming header is preserved.
	req := httptest.NewRequest(http.MethodGet, "/probe", nil)
	req.Header.Set(HeaderName, "  trace-abc-123  ")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if got := rec.Header().Get(HeaderName); got != "trace-abc-123" {
		t.Fatalf("expected preserved request ID, got %q", got)
	}
	if seenGin != "trace-abc-123" || seenStdCtx != "trace-abc-123" {
		t.Fatalf("expected preserved ID in contexts, got gin=%q ctx=%q", seenGin, seenStdCtx)
	}

	// 3. Overlong (>64 chars) incoming header is replaced.
	req = httptest.NewRequest(http.MethodGet, "/probe", nil)
	req.Header.Set(HeaderName, strings.Repeat("a", 65))
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if got := rec.Header().Get(HeaderName); len(got) != 36 {
		t.Fatalf("expected overlong header to be replaced with UUID, got %q", got)
	}
}

func TestFromContextFallbacks(t *testing.T) {
	gin.SetMode(gin.TestMode)

	if got := FromContext(nil); got != "" {
		t.Fatalf("expected empty string for nil gin context, got %q", got)
	}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req = req.WithContext(diagnostics.WithRequestID(req.Context(), "std-ctx-id"))
	c.Request = req
	if got := FromContext(c); got != "std-ctx-id" {
		t.Fatalf("expected fallback to standard context request id, got %q", got)
	}
}
