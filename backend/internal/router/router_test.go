package router_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/diagnosticid"
	"github.com/GeWuYou/mergerail/internal/diagnostics"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/handler"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/realtime"
	"github.com/GeWuYou/mergerail/internal/requestid"
	"github.com/GeWuYou/mergerail/internal/router"
	"github.com/GeWuYou/mergerail/internal/scheduler"
	"github.com/GeWuYou/mergerail/internal/store"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
	"github.com/GeWuYou/mergerail/internal/webhook"
	"github.com/gin-gonic/gin"
)

type stubForge struct {
	forge.Client
}

func (stubForge) Name() string                                 { return "gitea" }
func (stubForge) ValidateAuth(context.Context) (string, error) { return "bot", nil }
func (stubForge) ListRepositories(context.Context) ([]forge.Repository, error) {
	return nil, nil
}

type stubNotifier struct{}

func (stubNotifier) NotifyRepo(string, string) {}
func (stubNotifier) BotLogin() string          { return "mergerail-bot" }

func newRouterFixture(t *testing.T) (*gin.Engine, *auth.Service, store.Store, *realtime.Broker, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "router.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	broker := realtime.NewBroker(realtime.WithCoalesceWindow(10 * time.Millisecond))
	t.Cleanup(broker.Close)

	obsStore := realtime.ObserveStore(st, broker)
	fc := stubForge{}
	pm, err := policy.NewManager(ctx, obsStore, fc, nil)
	if err != nil {
		t.Fatalf("new policy manager: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := scheduler.NewEngine(obsStore, fc, pm, nil, logger)

	adminToken := "router-admin-secret"
	authSvc, err := auth.NewService(ctx, obsStore, auth.Options{
		AdminToken: adminToken,
		JWTSecret:  "0123456789abcdef0123456789abcdef",
		Logger:     logger,
	})
	if err != nil {
		t.Fatalf("new auth service: %v", err)
	}

	srv := handler.NewServer("test", "http://gitea.local", adminToken, obsStore, pm, eng, nil).
		WithAuthService(authSvc).
		WithRealtimeBroker(broker).
		WithStreamHeartbeat(50 * time.Millisecond)

	whSecret := "webhook-hmac-secret"
	errWriter := httpresponse.NewWriter(logger)
	wh := webhook.NewHandler(whSecret, stubNotifier{}, errWriter, logger)

	spa := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<html>SPA:" + r.URL.Path + "</html>"))
	})

	r := router.New(srv, wh, errWriter, router.Options{
		WebEnabled:     true,
		WebHandler:     spa,
		MetricsEnabled: true,
		MetricsHandler: func(c *gin.Context) {
			c.String(http.StatusOK, "# HELP mergerail_up 1\nmergerail_up 1\n")
		},
	})
	return r, authSvc, obsStore, broker, whSecret
}

func TestRouterMetricsRBAC(t *testing.T) {
	r, authSvc, st, _, _ := newRouterFixture(t)
	ctx := context.Background()

	// Seed break-glass admin first so the next user is not auto-promoted to admin.
	if _, err := st.EnsureBreakGlassUser(ctx); err != nil {
		t.Fatalf("ensure break-glass user: %v", err)
	}
	// Create a viewer user + service API token (lacks metrics.read).
	viewer, err := st.UpsertUserByExternal(ctx, domain.User{
		Username: "viewer1", DisplayName: "Viewer", Source: "gitea_oauth", ExternalID: "v-1", Role: string(auth.RoleViewer),
	}, string(auth.RoleViewer))
	if err != nil {
		t.Fatalf("upsert viewer: %v", err)
	}
	viewerActor := auth.Actor{
		UserID:       viewer.ID,
		Username:     viewer.Username,
		Role:         auth.RoleViewer,
		Capabilities: auth.CapabilitiesForRole(auth.RoleViewer),
	}
	_, viewerSecret, err := authSvc.CreateServiceAPIToken(ctx, viewerActor, "viewer-key", auth.RoleViewer, []string{string(auth.CapDashboardRead)}, 0)
	if err != nil {
		t.Fatalf("create viewer token: %v", err)
	}

	// 1. Unauthenticated /metrics -> 401.
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated /metrics, got %d", rec.Code)
	}

	// 2. Viewer token (no metrics.read) -> 403.
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	req.Header.Set("Authorization", "Bearer "+viewerSecret)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for viewer /metrics, got %d body=%s", rec.Code, rec.Body.String())
	}

	// 3. Admin token -> 200 with Prometheus metrics text.
	req = httptest.NewRequest(http.MethodGet, "/metrics", nil)
	req.Header.Set("Authorization", "Bearer router-admin-secret")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "mergerail_up 1") {
		t.Fatalf("expected 200 metrics payload for admin, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestRouterStreamAuth(t *testing.T) {
	r, _, _, broker, _ := newRouterFixture(t)

	// 1. Unauthenticated /api/v1/stream -> 401.
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/stream", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated /api/v1/stream, got %d", rec.Code)
	}

	// 2. Authenticated /api/v1/stream -> 200 text/event-stream and clean shutdown on broker close.
	ts := httptest.NewServer(r)
	defer ts.Close()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, ts.URL+"/api/v1/stream", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer router-admin-secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /api/v1/stream: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on authenticated stream, got %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("expected text/event-stream, got %q", ct)
	}
	broker.Close()
	_, _ = io.ReadAll(resp.Body)
}

func TestRouterWebhookRawBodyAndSPAFallbackVsAPI404(t *testing.T) {
	r, _, _, _, whSecret := newRouterFixture(t)

	// 1. POST /webhook verifies HMAC over exact raw bytes without requiring Bearer auth.
	rawBody := []byte(`{"action":"opened","repository":{"full_name":"acme/app"}}`)
	mac := hmac.New(sha256.New, []byte(whSecret))
	mac.Write(rawBody)
	sig := hex.EncodeToString(mac.Sum(nil))

	req := httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(rawBody))
	req.Header.Set("X-Gitea-Event", "ping")
	req.Header.Set("X-Gitea-Signature", sig)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"pong"`) {
		t.Fatalf("expected 200 pong for valid signed ping webhook, got %d body=%s", rec.Code, rec.Body.String())
	}

	// Bad signature rejected with 401.
	badReq := httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(rawBody))
	badReq.Header.Set("X-Gitea-Event", "ping")
	badReq.Header.Set("X-Gitea-Signature", "deadbeef")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, badReq)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad webhook signature, got %d", rec.Code)
	}

	// 2. SPA fallback serves non-API UI routes.
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/queues", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "SPA:/queues") {
		t.Fatalf("expected SPA fallback for /queues, got %d body=%s", rec.Code, rec.Body.String())
	}

	// 3. Unknown /api/* routes return JSON 404 (never SPA HTML).
	for _, path := range []string{"/api/unknown", "/api/v1/does-not-exist", "/mcp/missing"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer router-admin-secret")
		rec = httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "<html>") {
			t.Fatalf("expected JSON 404 for %s, got %d body=%s", path, rec.Code, rec.Body.String())
		}
	}

	// 4. Public health endpoint works without auth.
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/v1/health, got %d", rec.Code)
	}
}

func TestRouterRequestIDTrustBoundaryOperationDiagnosticAndErrorSanitization(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "router_diag.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	fc := stubForge{}
	pm, err := policy.NewManager(ctx, st, fc, nil)
	if err != nil {
		t.Fatalf("new policy manager: %v", err)
	}
	var logBuf bytes.Buffer
	logger, _ := diagnostics.NewDynamicLogger(&logBuf, "debug")
	eng := scheduler.NewEngine(st, fc, pm, nil, logger)
	srv := handler.NewServer("test", "http://gitea.local", "router-admin-secret", st, pm, eng, nil)
	r := router.New(srv, nil, httpresponse.NewWriter(logger), router.Options{WebEnabled: false})

	assertHealthRequestIDLog(t, r, &logBuf)
	assertMalformedJSONSanitization(t, r, &logBuf)
	assertInvalidPolicySanitization(t, r, &logBuf)
}

func assertHealthRequestIDLog(t *testing.T, r *gin.Engine, logBuf *bytes.Buffer) {
	t.Helper()
	// 1. Forged inbound X-Request-Id is ignored and StrictMiddlewareFunc records operationId in single completion log.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	req.Header.Set("X-Request-Id", "forged-client-id")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on health, got %d", rec.Code)
	}
	gotID := rec.Header().Get(requestid.HeaderName)
	if !diagnosticid.Valid(gotID) || gotID == "forged-client-id" {
		t.Fatalf("expected fresh UUIDv7 replacing forged header, got %q", gotID)
	}
	var event map[string]any
	if err := json.Unmarshal(logBuf.Bytes(), &event); err != nil {
		t.Fatalf("decode completion log: %v (raw=%s)", err, logBuf.String())
	}
	if event["operation"] != "GetHealth" || event["request_id"] != gotID || event["diagnostic_id"] != gotID || event["outcome"] != "succeeded" {
		t.Fatalf("unexpected health completion log: %+v", event)
	}
}

func assertMalformedJSONSanitization(t *testing.T, r *gin.Engine, logBuf *bytes.Buffer) {
	t.Helper()
	// 2. Malformed JSON hitting RequestErrorHandlerFunc returns sanitized message (no raw Go json parse details).
	logBuf.Reset()
	badReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/cli/start", strings.NewReader(`{"client_name": 12345`))
	badReq.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, badReq)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on malformed JSON, got %d body=%s", rec.Code, rec.Body.String())
	}
	bodyStr := rec.Body.String()
	for _, leaked := range []string{"unexpected EOF", "cannot unmarshal", "invalid character"} {
		if strings.Contains(bodyStr, leaked) {
			t.Fatalf("RequestErrorHandlerFunc leaked raw parse error %q: %s", leaked, bodyStr)
		}
	}
	if !strings.Contains(bodyStr, `"invalid request parameters or body"`) {
		t.Fatalf("expected sanitized bad_request message, got: %s", bodyStr)
	}
	if strings.Count(logBuf.String(), "HTTP request completed") != 1 {
		t.Fatalf("expected single completion log for 400 parse failure, got: %s", logBuf.String())
	}
	var event map[string]any
	if err := json.Unmarshal(logBuf.Bytes(), &event); err != nil {
		t.Fatalf("decode 400 completion log: %v", err)
	}
	if event["outcome"] != "rejected" || event["error_code"] != "bad_request" || event["level"] != "INFO" {
		t.Fatalf("unexpected 400 completion event: %+v", event)
	}
}

func assertInvalidPolicySanitization(t *testing.T, r *gin.Engine, logBuf *bytes.Buffer) {
	t.Helper()
	// 3. Domain ErrInvalidPolicy in handler returns explicit safe message (never raw err.Error()).
	logBuf.Reset()
	badLoopback := httptest.NewRequest(http.MethodPost, "/api/v1/auth/cli/start", strings.NewReader(`{"client_name":"evil","mode":"loopback","loopback_uri":"https://evil.example.com/cb","code_challenge":"0123456789abcdefghijklmnopqrstuvwxyzABCDEFG"}`))
	badLoopback.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, badLoopback)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid loopback URI, got %d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "evil.example.com") {
		t.Fatalf("handler leaked user URL or raw error detail: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"invalid CLI authorization request parameters"`) {
		t.Fatalf("expected explicit safe public message, got: %s", rec.Body.String())
	}
	if !strings.Contains(logBuf.String(), `"operation":"StartCLIAuth"`) || !strings.Contains(logBuf.String(), `"error_code":"invalid_policy"`) {
		t.Fatalf("expected StartCLIAuth diagnostic log with error_code=invalid_policy, got: %s", logBuf.String())
	}
}

func TestRouterSecurityHeadersAndTrustedProxies(t *testing.T) {
	r, _, _, _, _ := newRouterFixture(t)

	// 1. Plain HTTP response has all security headers except HSTS.
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://mq.example.com/api/v1/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	for hdr, want := range map[string]string{
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "DENY",
		"Referrer-Policy":        "strict-origin-when-cross-origin",
		"Permissions-Policy":     "camera=(), microphone=(), geolocation=()",
	} {
		if got := rec.Header().Get(hdr); got != want {
			t.Fatalf("header %s = %q, want %q", hdr, got, want)
		}
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Fatalf("unexpected CSP header: %q", csp)
	}
	if hsts := rec.Header().Get("Strict-Transport-Security"); hsts != "" {
		t.Fatalf("expected no HSTS header over plain HTTP, got %q", hsts)
	}

	// 2. HTTPS request includes HSTS.
	httpsReq := httptest.NewRequest(http.MethodGet, "https://mq.example.com/api/v1/health", nil)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httpsReq)
	if got := rec.Header().Get("Strict-Transport-Security"); got != "max-age=31536000; includeSubDomains" {
		t.Fatalf("expected HSTS header on HTTPS request, got %q", got)
	}

	// 3. TrustedProxies=nil ignores spoofed X-Forwarded-For; explicit TrustedProxies honors only configured CIDR/IP.
	checkClientIP := func(proxies []string, remoteAddr, xff string) string {
		t.Helper()
		gin.SetMode(gin.TestMode)
		logger := slog.New(slog.NewTextHandler(io.Discard, nil))
		ctx := context.Background()
		st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "proxy.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		pm, err := policy.NewManager(ctx, st, stubForge{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		eng := scheduler.NewEngine(st, stubForge{}, pm, nil, logger)
		srv := handler.NewServer("test", "http://gitea.local", "secret", st, pm, eng, nil)
		engine := router.New(srv, nil, httpresponse.NewWriter(logger), router.Options{
			TrustedProxies: proxies,
		})
		var gotIP string
		engine.GET("/_test_ip", func(c *gin.Context) {
			gotIP = c.ClientIP()
			c.Status(http.StatusOK)
		})
		req := httptest.NewRequest(http.MethodGet, "http://mq.example.com/_test_ip", nil)
		req.RemoteAddr = remoteAddr
		if xff != "" {
			req.Header.Set("X-Forwarded-For", xff)
		}
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		return gotIP
	}

	if ip := checkClientIP(nil, "198.51.100.2:4444", "203.0.113.9"); ip != "198.51.100.2" {
		t.Fatalf("nil TrustedProxies must ignore X-Forwarded-For, got %q", ip)
	}
	if ip := checkClientIP([]string{"127.0.0.1"}, "127.0.0.1:4444", "203.0.113.9"); ip != "203.0.113.9" {
		t.Fatalf("trusted loopback proxy must honor X-Forwarded-For, got %q", ip)
	}
	if ip := checkClientIP([]string{"127.0.0.1"}, "198.51.100.2:4444", "203.0.113.9"); ip != "198.51.100.2" {
		t.Fatalf("untrusted remote must ignore X-Forwarded-For, got %q", ip)
	}
}
