package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
	"github.com/gin-gonic/gin"
)

func TestJWT_SignVerifyAndRejectAlgNoneAndExpired(t *testing.T) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	userID := "0195b4e2-3d9a-7000-8000-000000000042"
	tok, err := IssueAccessToken(secret, userID, "alice", "operator", "fam-1", now, 15*time.Minute)
	if err != nil {
		t.Fatalf("IssueAccessToken: %v", err)
	}
	claims, err := VerifyAccessToken(secret, tok, now.Add(5*time.Minute))
	if err != nil {
		t.Fatalf("VerifyAccessToken valid: %v", err)
	}
	uid, _ := claims.UserID()
	if uid != userID || claims.Username != "alice" || claims.Role != "operator" || claims.SessionID != "fam-1" {
		t.Fatalf("unexpected claims: %+v", claims)
	}

	// Reject expired token (past 30s skew).
	if _, err := VerifyAccessToken(secret, tok, now.Add(16*time.Minute)); err == nil {
		t.Fatal("expected expired JWT rejected")
	}

	// Reject wrong signing secret.
	if _, err := VerifyAccessToken([]byte("different-secret-0123456789abcdef"), tok, now); err == nil {
		t.Fatal("expected tampered/wrong-secret JWT rejected")
	}

	// Reject alg=none attack.
	parts := strings.Split(tok, ".")
	noneHdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	forged := noneHdr + "." + parts[1] + "."
	if _, err := VerifyAccessToken(secret, forged, now); err == nil {
		t.Fatal("expected alg=none JWT rejected")
	}
}

func TestDualTokenRefreshRotationAndReuseDetection(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = st.Close() }()

	svc, err := NewService(ctx, st, Options{
		AdminToken:      "super-secret-admin",
		AccessTokenTTL:  15 * time.Minute,
		RefreshTokenTTL: 7 * 24 * time.Hour,
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	pair1, err := svc.LoginWithAdminToken(ctx, "super-secret-admin", "TestUA", "127.0.0.1")
	if err != nil {
		t.Fatalf("LoginWithAdminToken: %v", err)
	}
	if pair1.RefreshToken == "" || pair1.RefreshToken == "super-secret-admin" {
		t.Fatal("refresh token must be opaque random, never raw admin token")
	}

	pair2, err := svc.Refresh(ctx, pair1.RefreshToken, "TestUA", "127.0.0.1")
	if err != nil {
		t.Fatalf("first refresh failed: %v", err)
	}
	if pair2.RefreshToken == pair1.RefreshToken {
		t.Fatal("expected rotated refresh token to differ from original")
	}

	// Replaying pair1.RefreshToken must trigger reuse detection and revoke the entire family!
	if _, err := svc.Refresh(ctx, pair1.RefreshToken, "AttackerUA", "10.0.0.9"); !errors.Is(err, domain.ErrTokenReused) {
		t.Fatalf("expected ErrTokenReused on replay, got %v", err)
	}

	// Even pair2.RefreshToken must now fail because the family was revoked.
	if _, err := svc.Refresh(ctx, pair2.RefreshToken, "TestUA", "127.0.0.1"); err == nil {
		t.Fatal("expected family-revoked new refresh token to fail after reuse detection")
	}
}

func TestOriginCSRFAndRateLimiter(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "csrf.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	svc, err := NewService(ctx, st, Options{
		AdminToken:     "tok",
		PublicURL:      "https://mq.girigirilove.com",
		TrustedOrigins: []string{"https://console.example.com"},
	})
	if err != nil {
		t.Fatal(err)
	}

	sameReq := httptest.NewRequest(http.MethodPost, "https://mq.girigirilove.com/api/v1/auth/refresh", nil)
	sameReq.Header.Set("Origin", "https://mq.girigirilove.com")
	if !svc.CheckTrustedOrigin(sameReq) {
		t.Fatal("expected same-origin request allowed")
	}

	trustedReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8090/api/v1/auth/refresh", nil)
	trustedReq.Header.Set("Origin", "https://console.example.com")
	if !svc.CheckTrustedOrigin(trustedReq) {
		t.Fatal("expected explicit trusted origin allowed")
	}

	evilReq := httptest.NewRequest(http.MethodPost, "https://mq.girigirilove.com/api/v1/auth/refresh", nil)
	evilReq.Header.Set("Origin", "https://evil.attacker.tld")
	if svc.CheckTrustedOrigin(evilReq) {
		t.Fatal("expected foreign Origin rejected")
	}

	crossSiteReq := httptest.NewRequest(http.MethodPost, "https://mq.girigirilove.com/api/v1/auth/refresh", nil)
	crossSiteReq.Header.Set("Sec-Fetch-Site", "cross-site")
	if svc.CheckTrustedOrigin(crossSiteReq) {
		t.Fatal("expected Sec-Fetch-Site: cross-site rejected")
	}

	// Scheme mismatch must be rejected (no HTTP-to-HTTPS downgrade).
	downgradeReq := httptest.NewRequest(http.MethodPost, "https://other.example.com/api/v1/auth/refresh", nil)
	downgradeReq.Header.Set("Origin", "http://other.example.com")
	if svc.CheckTrustedOrigin(downgradeReq) {
		t.Fatal("expected http Origin rejected on https request")
	}
	upgradeMismatchReq := httptest.NewRequest(http.MethodPost, "http://other.example.com/api/v1/auth/refresh", nil)
	upgradeMismatchReq.Header.Set("Origin", "https://other.example.com")
	if svc.CheckTrustedOrigin(upgradeMismatchReq) {
		t.Fatal("expected https Origin rejected on http request")
	}

	rl := NewRateLimiter(2, time.Minute)
	base := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	if ok, _ := rl.Allow("1.2.3.4", base); !ok {
		t.Fatal("attempt 1 should pass")
	}
	if ok, _ := rl.Allow("1.2.3.4", base.Add(time.Second)); !ok {
		t.Fatal("attempt 2 should pass")
	}
	if ok, retry := rl.Allow("1.2.3.4", base.Add(2*time.Second)); ok || retry < 1 {
		t.Fatalf("attempt 3 should be rate limited, ok=%v retry=%d", ok, retry)
	}
	if ok, _ := rl.Allow("1.2.3.4", base.Add(61*time.Second)); !ok {
		t.Fatal("attempt after sliding window expiry should pass")
	}
}

func TestRateLimiterBoundedBucketsAndEviction(t *testing.T) {
	rl := NewRateLimiter(2, time.Minute)
	rl.maxBuckets = 4
	base := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	for i, key := range []string{"k1", "k2", "k3", "k4"} {
		if ok, _ := rl.Allow(key, base.Add(time.Duration(i)*time.Second)); !ok {
			t.Fatalf("expected %s allowed", key)
		}
	}
	if len(rl.buckets) != 4 {
		t.Fatalf("expected 4 buckets, got %d", len(rl.buckets))
	}

	// Touch k1 so k2 becomes the oldest bucket, then add k5 at cap.
	if ok, _ := rl.Allow("k1", base.Add(5*time.Second)); !ok {
		t.Fatal("expected second attempt for k1 allowed")
	}
	if ok, _ := rl.Allow("k5", base.Add(6*time.Second)); !ok {
		t.Fatal("expected k5 allowed")
	}
	if len(rl.buckets) != 4 {
		t.Fatalf("bucket count must stay bounded at 4, got %d", len(rl.buckets))
	}
	if _, ok := rl.buckets["k2"]; ok {
		t.Fatal("expected oldest bucket k2 to be evicted")
	}
	if _, ok := rl.buckets["k1"]; !ok {
		t.Fatal("expected recently touched bucket k1 to remain")
	}
	// k1 already has 2 hits so a 3rd hit must still be denied.
	if ok, _ := rl.Allow("k1", base.Add(7*time.Second)); ok {
		t.Fatal("expected k1 to remain rate-limited after eviction of k2")
	}
}

func TestCreateServiceAPITokenGuardsAndAdminBearerAudit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "token-guards.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	svc, err := NewService(ctx, st, Options{AdminToken: "break-glass-secret"})
	if err != nil {
		t.Fatal(err)
	}
	svc.now = func() time.Time { return now }

	adminUser, err := st.EnsureBreakGlassUser(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// Non-interactive actors (api_token, cli, mcp) cannot create API tokens even with admin role.
	for _, tc := range []struct {
		name  string
		actor Actor
	}{
		{"api_token", Actor{UserID: adminUser.ID, Username: adminUser.Username, Role: RoleAdmin, AuthMethod: "api_token", Capabilities: CapabilitiesForRole(RoleAdmin)}},
		{"cli", Actor{UserID: adminUser.ID, Username: adminUser.Username, Role: RoleAdmin, AuthMethod: "jwt", SessionKind: "cli", Capabilities: CapabilitiesForRole(RoleAdmin)}},
		{"mcp", Actor{UserID: adminUser.ID, Username: adminUser.Username, Role: RoleAdmin, AuthMethod: "jwt", SessionKind: "mcp", Capabilities: CapabilitiesForRole(RoleAdmin)}},
	} {
		if _, _, err := svc.CreateServiceAPIToken(ctx, tc.actor, "blocked-"+tc.name, RoleViewer, nil, 7); !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("%s must be forbidden from creating API tokens, got %v", tc.name, err)
		}
	}

	// Restricted-capability web actor cannot mint a token with capabilities it does not hold.
	restrictedWeb := Actor{
		UserID:       adminUser.ID,
		Username:     adminUser.Username,
		Role:         RoleOperator,
		AuthMethod:   "jwt",
		SessionKind:  "web",
		Capabilities: []Capability{CapDashboardRead},
	}
	if _, _, err := svc.CreateServiceAPIToken(ctx, restrictedWeb, "cap-escalation", RoleOperator, []string{string(CapQueuesOperate)}, 7); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("restricted actor must not mint token with unheld capability, got %v", err)
	}
	if _, _, err := svc.CreateServiceAPIToken(ctx, restrictedWeb, "subset-ok", RoleViewer, []string{string(CapDashboardRead)}, 7); err != nil {
		t.Fatalf("restricted actor should mint subset token: %v", err)
	}

	// Static break-glass admin bearer auth records a throttled security audit entry.
	makeAdminReq := func(ip string) *gin.Context {
		rec := httptest.NewRecorder()
		gc, _ := gin.CreateTestContext(rec)
		gc.Request = httptest.NewRequest(http.MethodGet, "https://mq.example.com/api/v1/users", nil)
		gc.Request.RemoteAddr = ip + ":12345"
		gc.Request.Header.Set("Authorization", "Bearer break-glass-secret")
		return gc
	}
	if _, err := svc.AuthenticateRequest(makeAdminReq("198.51.100.10")); err != nil {
		t.Fatalf("first admin bearer auth: %v", err)
	}
	// Immediate second request from same IP is throttled (no duplicate spam).
	if _, err := svc.AuthenticateRequest(makeAdminReq("198.51.100.10")); err != nil {
		t.Fatalf("second admin bearer auth: %v", err)
	}
	audits, total, err := st.ListSecurityAudits(ctx, domain.SecurityAuditFilter{Action: string(domain.AuditActionAdminTokenLogin), Limit: 10})
	if err != nil || total != 1 || len(audits) != 1 || audits[0].TargetID != "admin_token_bearer" {
		t.Fatalf("expected 1 throttled admin bearer audit log, got total=%d items=%+v err=%v", total, audits, err)
	}
	// After throttle interval elapses, next bearer use is audited again.
	now = now.Add(adminBearerAuditInterval + time.Second)
	if _, err := svc.AuthenticateRequest(makeAdminReq("198.51.100.10")); err != nil {
		t.Fatalf("third admin bearer auth: %v", err)
	}
	_, total, err = st.ListSecurityAudits(ctx, domain.SecurityAuditFilter{Action: string(domain.AuditActionAdminTokenLogin), Limit: 10})
	if err != nil || total != 2 {
		t.Fatalf("expected 2 admin bearer audit logs after throttle window, got total=%d err=%v", total, err)
	}
}

func TestRBACCapabilitiesAndScopedAPIToken(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "rbac.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	svc, err := NewService(ctx, st, Options{AdminToken: "admin-tok"})
	if err != nil {
		t.Fatal(err)
	}

	viewer := Actor{UserID: "0195b4e2-3d9a-7000-8000-000000000001", Username: "v", Role: RoleViewer, Capabilities: CapabilitiesForRole(RoleViewer)}
	if err := Authorize(&viewer, CapDashboardRead); err != nil {
		t.Fatalf("viewer should read dashboard: %v", err)
	}
	if err := Authorize(&viewer, CapQueuesOperate); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("viewer should be forbidden queues.operate, got %v", err)
	}
	if _, _, err := svc.CreateServiceAPIToken(ctx, viewer, "bad-escalation", RoleAdmin, nil, 30); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("viewer must not mint admin API token, got %v", err)
	}

	adminUser, err := st.EnsureBreakGlassUser(ctx)
	if err != nil {
		t.Fatal(err)
	}
	admin := Actor{UserID: adminUser.ID, Username: adminUser.Username, Role: RoleAdmin, Capabilities: CapabilitiesForRole(RoleAdmin)}
	tokMeta, plain, err := svc.CreateServiceAPIToken(ctx, admin, "prometheus-scraper", RoleViewer, []string{"metrics.read"}, 30)
	if err != nil {
		t.Fatalf("CreateServiceAPIToken: %v", err)
	}
	if !strings.HasPrefix(plain, APITokenPrefix) || tokMeta.TokenPrefix != plain[:12] {
		t.Fatalf("unexpected api token format: prefix=%s plain=%s", tokMeta.TokenPrefix, plain)
	}

	effCaps := ResolveEffectiveCapabilities(RoleViewer, []string{"metrics.read"})
	scopedActor := Actor{Role: RoleViewer, Capabilities: effCaps}
	if err := Authorize(&scopedActor, CapMetricsRead); err != nil {
		t.Fatalf("metrics.read scoped token should allow metrics.read: %v", err)
	}
	if err := Authorize(&scopedActor, CapDashboardRead); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("metrics.read scoped token must deny dashboard.read, got %v", err)
	}
}

func TestRewritePublicForgeURL(t *testing.T) {
	got := RewritePublicForgeURL("http://gitea:3000/avatars/42?size=64", "http://gitea:3000", "https://gitea.example.com")
	if got != "https://gitea.example.com/avatars/42?size=64" {
		t.Fatalf("unexpected rewritten avatar URL: %s", got)
	}
	same := RewritePublicForgeURL("https://gitea.example.com/acme/app", "https://gitea.example.com", "https://gitea.example.com")
	if same != "https://gitea.example.com/acme/app" {
		t.Fatalf("unexpected identity URL: %s", same)
	}
	external := RewritePublicForgeURL("https://cdn.example.net/a.png", "http://gitea:3000", "https://gitea.example.com")
	if external != "https://cdn.example.net/a.png" {
		t.Fatalf("external URL must stay untouched, got %s", external)
	}
	rel := RewritePublicForgeURL("/gewuyou/CoreGrid/actions/runs/2613/jobs/26333", "http://gitea:3000", "https://gitea.example.com")
	if rel != "https://gitea.example.com/gewuyou/CoreGrid/actions/runs/2613/jobs/26333" {
		t.Fatalf("relative Forge path must resolve against public URL, got %s", rel)
	}
	relSameOrigin := RewritePublicForgeURL("/gewuyou/CoreGrid/actions/runs/1", "https://gitea.example.com", "https://gitea.example.com")
	if relSameOrigin != "https://gitea.example.com/gewuyou/CoreGrid/actions/runs/1" {
		t.Fatalf("relative Forge path must resolve even when internal==public, got %s", relSameOrigin)
	}
	protoRel := RewritePublicForgeURL("//cdn.example.net/asset.png", "http://gitea:3000", "https://gitea.example.com")
	if protoRel != "//cdn.example.net/asset.png" {
		t.Fatalf("protocol-relative URL must stay untouched, got %s", protoRel)
	}
}

func TestForgeOAuthTokenEncryptDecryptAndRefresh(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "oauth_tok.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	var refreshCalls int
	giteaMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login/oauth/access_token" && r.Method == http.MethodPost {
			refreshCalls++
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "fresh-access-tok",
				"refresh_token": "fresh-refresh-tok",
				"expires_in":    3600,
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer giteaMock.Close()

	baseNow := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	svc, err := NewService(ctx, st, Options{
		ForgeType:              "forgejo",
		ForgeURL:               giteaMock.URL,
		ForgePublicURL:         "https://forge.example.com",
		ForgeOAuthClientID:     "cid",
		ForgeOAuthClientSecret: "csecret",
		HTTPClient:             giteaMock.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	svc.now = func() time.Time { return baseNow }

	u, err := st.UpsertUserByExternal(ctx, domain.User{
		Username:   "devuser",
		Source:     "gitea_oauth",
		ExternalID: "1001",
	}, "admin")
	if err != nil {
		t.Fatal(err)
	}

	// Persist initial token expiring in 30 minutes -> decrypts directly without calling refresh.
	svc.persistForgeOAuthToken(ctx, u.ID, forgeOAuthToken{
		AccessToken:  "initial-access-tok",
		RefreshToken: "initial-refresh-tok",
		ExpiresIn:    1800,
	})
	rawEnc, _, _, err := st.GetUserGiteaOAuthToken(ctx, u.ID)
	if err != nil || rawEnc == "" || strings.Contains(rawEnc, "initial-access-tok") {
		t.Fatalf("expected encrypted OAuth token in SQLite, got %q (err=%v)", rawEnc, err)
	}

	got, ok, err := svc.GetUserForgeAccessToken(ctx, u.ID)
	if err != nil || !ok || got != "initial-access-tok" || refreshCalls != 0 {
		t.Fatalf("expected initial decrypted token without refresh, got=%q ok=%v calls=%d err=%v", got, ok, refreshCalls, err)
	}

	// Advance clock to within 1 minute of expiry -> auto-refreshes via mock Gitea.
	svc.now = func() time.Time { return baseNow.Add(29*time.Minute + 30*time.Second) }
	got2, ok2, err := svc.GetUserForgeAccessToken(ctx, u.ID)
	if err != nil || !ok2 || got2 != "fresh-access-tok" || refreshCalls != 1 {
		t.Fatalf("expected auto-refreshed token, got=%q ok=%v calls=%d err=%v", got2, ok2, refreshCalls, err)
	}
}
