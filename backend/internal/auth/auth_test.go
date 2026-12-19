package auth

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/gitea-merge-queue/internal/domain"
	"github.com/GeWuYou/gitea-merge-queue/internal/store/sqlite"
)

func TestJWT_SignVerifyAndRejectAlgNoneAndExpired(t *testing.T) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	tok, err := IssueAccessToken(secret, 42, "alice", "operator", "fam-1", now, 15*time.Minute)
	if err != nil {
		t.Fatalf("IssueAccessToken: %v", err)
	}
	claims, err := VerifyAccessToken(secret, tok, now.Add(5*time.Minute))
	if err != nil {
		t.Fatalf("VerifyAccessToken valid: %v", err)
	}
	uid, _ := claims.UserID()
	if uid != 42 || claims.Username != "alice" || claims.Role != "operator" || claims.SessionID != "fam-1" {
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

	viewer := Actor{UserID: 1, Username: "v", Role: RoleViewer, Capabilities: CapabilitiesForRole(RoleViewer)}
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
