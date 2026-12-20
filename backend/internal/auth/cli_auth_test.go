package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/store"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
	"github.com/gin-gonic/gin"
)

func TestValidateLoopbackURI(t *testing.T) {
	valid := []struct {
		in   string
		want string
	}{
		{"http://127.0.0.1:49152/callback", "http://127.0.0.1:49152/callback"},
		{"http://127.0.0.1:1024/callback", "http://127.0.0.1:1024/callback"},
		{"http://127.0.0.1:65535/callback", "http://127.0.0.1:65535/callback"},
		{"http://[::1]:54321/callback", "http://[::1]:54321/callback"},
	}
	for _, tc := range valid {
		got, err := ValidateLoopbackURI(tc.in)
		if err != nil || got != tc.want {
			t.Fatalf("ValidateLoopbackURI(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
		}
	}

	invalid := []string{
		"",
		"https://127.0.0.1:49152/callback",
		"http://localhost:49152/callback",
		"http://0.0.0.0:49152/callback",
		"http://192.168.1.5:49152/callback",
		"http://evil.example.com:49152/callback",
		"http://127.0.0.1:80/callback",
		"http://127.0.0.1:1023/callback",
		"http://127.0.0.1:65536/callback",
		"http://127.0.0.1/callback",
		"http://127.0.0.1:49152/other",
		"http://127.0.0.1:49152/callback/",
		"http://127.0.0.1:49152/%63allback",
		(&url.URL{Scheme: "http", User: url.UserPassword("alice", "pw"), Host: "127.0.0.1:49152", Path: "/callback"}).String(),
		"http://127.0.0.1:49152/callback?foo=bar",
		"http://127.0.0.1:49152/callback#frag",
		"javascript://127.0.0.1:49152/callback",
	}
	for _, raw := range invalid {
		if got, err := ValidateLoopbackURI(raw); !errors.Is(err, domain.ErrInvalidPolicy) {
			t.Fatalf("ValidateLoopbackURI(%q) expected ErrInvalidPolicy, got (%q, %v)", raw, got, err)
		}
	}
}

func TestPKCES256AndUserCode(t *testing.T) {
	verifier := "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG" // 43 chars
	challenge := ComputePKCES256Challenge(verifier)
	if !VerifyPKCES256(verifier, challenge) {
		t.Fatal("expected valid PKCE S256 verifier to pass")
	}
	if VerifyPKCES256(verifier+"x", challenge) {
		t.Fatal("expected wrong verifier to fail")
	}
	if VerifyPKCES256("short", challenge) {
		t.Fatal("expected short verifier (<43 chars) to fail")
	}

	for range 32 {
		code, err := GenerateUserCode()
		if err != nil {
			t.Fatalf("GenerateUserCode: %v", err)
		}
		if len(code) != 9 || code[4] != '-' {
			t.Fatalf("unexpected user_code format: %q", code)
		}
		if strings.ContainsAny(code, "0O1I") {
			t.Fatalf("user_code %q contains ambiguous character", code)
		}
	}
}

func TestSanitizeReturnTo(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "/"},
		{"/cli/authorize/abc-123", "/cli/authorize/abc-123"},
		{"/queues?tab=history", "/queues?tab=history"},
		{"https://evil.example.com/phish", "/"},
		{"http://evil.example.com/phish", "/"},
		{"//evil.example.com/phish", "/"},
		{"/\\evil.example.com", "/"},
		{"/ok\r\nSet-Cookie: bad=1", "/"},
		{"/ok\x00null", "/"},
		{"relative/no-slash", "/"},
		{"/" + strings.Repeat("a", 520), "/"},
	}
	for _, tc := range cases {
		if got := SanitizeReturnTo(tc.in); got != tc.want {
			t.Fatalf("SanitizeReturnTo(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestForgeOAuthReturnToEmbeddedAndSanitized(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "oauth_rt.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	forgeMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/oauth/access_token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "forge-access-1",
				"expires_in":   3600,
			})
		case "/api/v1/user":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":       101,
				"login":    "alice",
				"is_admin": true,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer forgeMock.Close()

	svc, err := NewService(ctx, st, Options{
		PublicURL:              "https://mq.example.com",
		ForgeURL:               forgeMock.URL,
		ForgePublicURL:         "https://forge.example.com",
		ForgeOAuthClientID:     "cid",
		ForgeOAuthClientSecret: "csecret",
		HTTPClient:             forgeMock.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}

	runFlow := func(returnToParam string) string {
		t.Helper()
		startRec := httptest.NewRecorder()
		startCtx, _ := gin.CreateTestContext(startRec)
		startCtx.Request = httptest.NewRequest(http.MethodGet, "/api/v1/auth/oauth/forge/start?return_to="+url.QueryEscape(returnToParam), nil)
		svc.StartForgeOAuth(startCtx)
		if startRec.Code != http.StatusFound {
			t.Fatalf("StartForgeOAuth status=%d", startRec.Code)
		}
		loc, err := url.Parse(startRec.Header().Get("Location"))
		if err != nil {
			t.Fatalf("parse redirect: %v", err)
		}
		state := loc.Query().Get("state")
		var stateCookie *http.Cookie
		for _, ck := range startRec.Result().Cookies() {
			if ck.Name == OAuthStateCookieName {
				stateCookie = ck
				break
			}
		}
		if stateCookie == nil || state == "" {
			t.Fatal("missing oauth state cookie or state param")
		}

		cbRec := httptest.NewRecorder()
		cbCtx, _ := gin.CreateTestContext(cbRec)
		cbCtx.Request = httptest.NewRequest(http.MethodGet, "/api/v1/auth/oauth/forge/callback?code=forge-code&state="+url.QueryEscape(state), nil)
		cbCtx.Request.AddCookie(stateCookie)
		svc.HandleForgeCallback(cbCtx)
		if cbRec.Code != http.StatusFound {
			t.Fatalf("HandleForgeCallback status=%d", cbRec.Code)
		}
		return cbRec.Header().Get("Location")
	}

	if loc := runFlow("/cli/authorize/req-123"); loc != "/cli/authorize/req-123" {
		t.Fatalf("expected redirect to /cli/authorize/req-123, got %q", loc)
	}
	if loc := runFlow("https://evil.attacker.tld/steal"); loc != "/" {
		t.Fatalf("expected open redirect sanitized to /, got %q", loc)
	}
	if loc := runFlow("//evil.attacker.tld/steal"); loc != "/" {
		t.Fatalf("expected protocol-relative redirect sanitized to /, got %q", loc)
	}
}

func TestCLIAuthFlowsScopePreservationRevocationAndIsolation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "cli_auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	svc, err := NewService(ctx, st, Options{
		AdminToken:      "admin-secret",
		PublicURL:       "https://mq.example.com",
		AccessTokenTTL:  15 * time.Minute,
		RefreshTokenTTL: 7 * 24 * time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}

	adminUser, err := st.UpsertUserByExternal(ctx, domain.User{
		Username:   "alice",
		Source:     "gitea_oauth",
		ExternalID: "1",
	}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	viewerUser, err := st.UpsertUserByExternal(ctx, domain.User{
		Username:   "bob",
		Source:     "gitea_oauth",
		ExternalID: "2",
	}, "viewer")
	if err != nil {
		t.Fatal(err)
	}
	adminActor := actorFromUser(adminUser, "jwt", "web-fam-1", nil)
	viewerActor := actorFromUser(viewerUser, "jwt", "web-fam-2", nil)

	// 1. Start loopback CLI auth.
	verifier := "cli-verifier-0123456789abcdefghijklmnopqrstuvwxyz"
	challenge := ComputePKCES256Challenge(verifier)
	startRes, err := svc.StartCLIAuth(ctx, CLIAuthStartInput{
		ClientName:          "mergerail CLI (devbox)",
		Mode:                "loopback",
		LoopbackURI:         "http://127.0.0.1:43210/callback",
		CodeChallenge:       challenge,
		CodeChallengeMethod: "S256",
		RequestedPreset:     "operator",
		RequestedIP:         "127.0.0.1",
	}, nil)
	if err != nil {
		t.Fatalf("StartCLIAuth: %v", err)
	}
	if !strings.HasPrefix(startRes.AuthorizeURL, "https://mq.example.com/cli/authorize/") {
		t.Fatalf("unexpected authorize_url: %s", startRes.AuthorizeURL)
	}

	// Anti-privilege-escalation: viewer cannot approve operator/admin.
	if _, err := svc.ApproveCLIAuthRequest(ctx, startRes.RequestID, viewerActor, RoleOperator, nil, 7); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("viewer must not approve operator session, got %v", err)
	}
	// Unknown capability scope rejected.
	if _, err := svc.ApproveCLIAuthRequest(ctx, startRes.RequestID, adminActor, RoleOperator, []string{"bogus.cap"}, 7); !errors.Is(err, domain.ErrInvalidPolicy) {
		t.Fatalf("unknown capability scope must return ErrInvalidPolicy, got %v", err)
	}
	// Scoped actor cannot grant capabilities it doesn't hold.
	scopedAdmin := Actor{
		UserID:       adminUser.ID,
		Username:     adminUser.Username,
		Role:         RoleOperator,
		Capabilities: []Capability{CapDashboardRead, CapQueuesRead},
	}
	if _, err := svc.ApproveCLIAuthRequest(ctx, startRes.RequestID, scopedAdmin, RoleOperator, []string{"queues.operate"}, 7); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("scoped actor must not grant unheld capability, got %v", err)
	}

	// Approve as admin capped to operator + narrow scopes for 7 days.
	approveRes, err := svc.ApproveCLIAuthRequest(ctx, startRes.RequestID, adminActor, RoleOperator, []string{"dashboard.read", "queues.read"}, 7)
	if err != nil {
		t.Fatalf("ApproveCLIAuthRequest: %v", err)
	}
	if approveRes.Mode != "loopback" || !strings.HasPrefix(approveRes.CallbackURL, "http://127.0.0.1:43210/callback?") {
		t.Fatalf("unexpected approveRes: %+v", approveRes)
	}
	cbURL, _ := url.Parse(approveRes.CallbackURL)
	code := cbURL.Query().Get("code")
	state := cbURL.Query().Get("state")
	if code == "" || state != startRes.RequestID {
		t.Fatalf("expected code and state=%s, got code=%q state=%q", startRes.RequestID, code, state)
	}

	// Exchange with wrong PKCE verifier fails without consuming!
	if _, err := svc.ExchangeCLIAuthCode(ctx, code, "wrong-verifier-0123456789abcdefghijklmnopqrstuvwxyz", "CLI", "127.0.0.1"); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized on wrong verifier, got %v", err)
	}

	// Exchange with valid verifier succeeds.
	pair1, err := svc.ExchangeCLIAuthCode(ctx, code, verifier, "mergerail-cli/1.0", "127.0.0.1")
	if err != nil {
		t.Fatalf("ExchangeCLIAuthCode: %v", err)
	}
	if pair1.Actor.Role != RoleOperator || len(pair1.Actor.Capabilities) != 2 {
		t.Fatalf("expected capped operator actor with 2 caps, got %+v", pair1.Actor)
	}

	// Second exchange of same code MUST fail (one-time code).
	if _, err := svc.ExchangeCLIAuthCode(ctx, code, verifier, "CLI", "127.0.0.1"); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("expected second code exchange rejected, got %v", err)
	}

	// AuthenticateRequest enforces CLI role_cap & scopes on every request!
	authWithJWT := func(jwtTok string) (*Actor, error) {
		rec := httptest.NewRecorder()
		gc, _ := gin.CreateTestContext(rec)
		gc.Request = httptest.NewRequest(http.MethodGet, "/api/v1/queues", nil)
		gc.Request.Header.Set("Authorization", "Bearer "+jwtTok)
		return svc.AuthenticateRequest(gc)
	}
	cliActor, err := authWithJWT(pair1.AccessToken)
	if err != nil {
		t.Fatalf("AuthenticateRequest with CLI JWT failed: %v", err)
	}
	if cliActor.Role != RoleOperator {
		t.Fatalf("expected effective role=operator, got %s", cliActor.Role)
	}
	if err := Authorize(cliActor, CapQueuesRead); err != nil {
		t.Fatalf("expected queues.read allowed: %v", err)
	}
	if err := Authorize(cliActor, CapQueuesOperate); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected queues.operate denied by scope cap, got %v", err)
	}
	if err := Authorize(cliActor, CapUsersManage); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected users.manage denied by role cap, got %v", err)
	}

	// Web vs CLI refresh isolation: CLI refresh token rejected on web Refresh WITHOUT consuming it!
	if _, err := svc.Refresh(ctx, pair1.RefreshToken, "WebUA", "127.0.0.1"); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("web Refresh must reject CLI refresh token, got %v", err)
	}
	// Web refresh token rejected on RefreshCLI WITHOUT consuming it!
	webPair, err := svc.LoginWithAdminToken(ctx, "admin-secret", "WebUA", "127.0.0.1")
	if err != nil {
		t.Fatalf("LoginWithAdminToken: %v", err)
	}
	if _, err := svc.RefreshCLI(ctx, webPair.RefreshToken, "CLI", "127.0.0.1"); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("RefreshCLI must reject web refresh token, got %v", err)
	}
	// Verify webPair.RefreshToken was NOT consumed by the rejected RefreshCLI call.
	if _, err := svc.Refresh(ctx, webPair.RefreshToken, "WebUA", "127.0.0.1"); err != nil {
		t.Fatalf("web refresh token should remain usable after rejected RefreshCLI: %v", err)
	}

	// Rotate CLI refresh token twice and verify session_kind, client_name, role_cap, scopes survive rotation!
	pair2, err := svc.RefreshCLI(ctx, pair1.RefreshToken, "mergerail-cli/1.0", "127.0.0.1")
	if err != nil {
		t.Fatalf("RefreshCLI #1: %v", err)
	}
	if pair2.RefreshToken == pair1.RefreshToken {
		t.Fatal("expected rotated refresh token")
	}
	pair3, err := svc.RefreshCLI(ctx, pair2.RefreshToken, "mergerail-cli/1.0", "127.0.0.1")
	if err != nil {
		t.Fatalf("RefreshCLI #2: %v", err)
	}
	if pair3.Actor.Role != RoleOperator || len(pair3.Actor.Capabilities) != 2 {
		t.Fatalf("expected scopes preserved after 2 rotations, got %+v", pair3.Actor)
	}

	// Verify active session metadata in SQLite still has session_kind="cli", client_name, role_cap, scopes.
	sessions, err := st.ListActiveAuthSessions(ctx, adminUser.ID)
	if err != nil || len(sessions) != 1 {
		t.Fatalf("expected 1 active CLI session for alice, got %d err=%v", len(sessions), err)
	}
	if sessions[0].SessionKind != "cli" || sessions[0].ClientName != "mergerail CLI (devbox)" || sessions[0].RoleCap != "operator" || len(sessions[0].Scopes) != 2 {
		t.Fatalf("rotated session lost CLI metadata: %+v", sessions[0])
	}

	// Immediate JWT invalidation after session family revocation!
	if err := st.RevokeAuthSessionFamily(ctx, pair3.Actor.SessionFamilyID); err != nil {
		t.Fatalf("RevokeAuthSessionFamily: %v", err)
	}
	if _, err := authWithJWT(pair3.AccessToken); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("expected active Access JWT immediately rejected after family revoke, got %v", err)
	}

	// 2. Device mode polling flow + replay detection + deny flow.
	devVerifier := "device-verifier-0123456789abcdefghijklmnopqrstuvwxyz"
	devStart, err := svc.StartCLIAuth(ctx, CLIAuthStartInput{
		ClientName:    "ssh-box",
		Mode:          "device",
		CodeChallenge: ComputePKCES256Challenge(devVerifier),
		RequestedIP:   "10.0.0.5",
	}, nil)
	if err != nil {
		t.Fatalf("StartCLIAuth device: %v", err)
	}

	// Wrong verifier on poll -> ErrUnauthorized.
	if _, err := svc.PollCLIAuth(ctx, devStart.DeviceCode, "bad-verifier-0123456789abcdefghijklmnopqrstuvwxyz", "CLI", "10.0.0.5"); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized on wrong poll verifier, got %v", err)
	}
	// Pending poll -> authorization_pending.
	p1, err := svc.PollCLIAuth(ctx, devStart.DeviceCode, devVerifier, "CLI", "10.0.0.5")
	if err != nil || p1.Status != "authorization_pending" {
		t.Fatalf("expected authorization_pending, got %+v err=%v", p1, err)
	}
	// Approve device request.
	devApprove, err := svc.ApproveCLIAuthRequest(ctx, devStart.RequestID, adminActor, RoleViewer, nil, 0)
	if err != nil || devApprove.Mode != "device" || devApprove.CallbackURL != "" {
		t.Fatalf("unexpected device approve result: %+v err=%v", devApprove, err)
	}
	// Poll returns approved + token pair.
	p2, err := svc.PollCLIAuth(ctx, devStart.DeviceCode, devVerifier, "CLI", "10.0.0.5")
	if err != nil || p2.Status != "approved" || p2.Token == nil || p2.Token.Actor.Role != RoleViewer {
		t.Fatalf("expected approved device token, got %+v err=%v", p2, err)
	}
	// Replay of CLI refresh token triggers ErrTokenReused and revokes family!
	devRot, err := svc.RefreshCLI(ctx, p2.Token.RefreshToken, "CLI", "10.0.0.5")
	if err != nil {
		t.Fatalf("device RefreshCLI: %v", err)
	}
	if _, err := svc.RefreshCLI(ctx, p2.Token.RefreshToken, "Attacker", "10.0.0.9"); !errors.Is(err, domain.ErrTokenReused) {
		t.Fatalf("expected ErrTokenReused on CLI refresh replay, got %v", err)
	}
	if _, err := authWithJWT(devRot.AccessToken); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("expected devRot Access JWT revoked after replay, got %v", err)
	}

	// Deny flow.
	denyStart, err := svc.StartCLIAuth(ctx, CLIAuthStartInput{
		ClientName:    "untrusted-box",
		Mode:          "device",
		CodeChallenge: ComputePKCES256Challenge(devVerifier),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.DenyCLIAuthRequest(ctx, denyStart.RequestID, adminActor); err != nil {
		t.Fatalf("DenyCLIAuthRequest: %v", err)
	}
	pDenied, err := svc.PollCLIAuth(ctx, denyStart.DeviceCode, devVerifier, "CLI", "10.0.0.6")
	if err != nil || pDenied.Status != "access_denied" {
		t.Fatalf("expected access_denied, got %+v err=%v", pDenied, err)
	}

	// Security audit trail check (isolated from queue audit_events).
	audits, _, err := st.ListSecurityAudits(ctx, domain.SecurityAuditFilter{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	actions := map[domain.SecurityAuditAction]bool{}
	for _, rec := range audits {
		actions[rec.Action] = true
	}
	for _, want := range []domain.SecurityAuditAction{
		domain.AuditActionCLIApproved,
		domain.AuditActionCLIDenied,
		domain.AuditActionCLIExchanged,
		domain.AuditActionTokenReplayRevoked,
	} {
		if !actions[want] {
			t.Fatalf("expected security audit action %q in %+v", want, actions)
		}
	}
	if queueEvents, total, err := st.ListEvents(ctx, store.EventFilter{Limit: 50}); err != nil || total != 0 || len(queueEvents) != 0 {
		t.Fatalf("expected zero queue audit_events from CLI auth flows, got total=%d err=%v", total, err)
	}

	// PruneExpiredCLIAuthRequests removes expired records only.
	if err := st.PruneExpiredCLIAuthRequests(ctx, time.Now().UTC().Add(10*time.Minute)); err != nil {
		t.Fatalf("PruneExpiredCLIAuthRequests: %v", err)
	}
	if got, err := st.GetCLIAuthRequestByID(ctx, startRes.RequestID); err != nil || got != nil {
		t.Fatalf("expected pruned request gone, got %+v err=%v", got, err)
	}
}

func TestCLIAuthCrossModeBypassRejected(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "cli_cross_mode.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	svc, err := NewService(ctx, st, Options{AdminToken: "admin-secret"})
	if err != nil {
		t.Fatal(err)
	}
	adminUser, err := st.EnsureBreakGlassUser(ctx)
	if err != nil {
		t.Fatal(err)
	}
	webAdmin := actorFromUserWithCap(adminUser, "jwt", "web-fam", "web", "", nil)

	verifier := "cross-mode-verifier-0123456789abcdefghijklm"
	challenge := ComputePKCES256Challenge(verifier)

	// 1. Loopback StartCLIAuth must NOT disclose a device_code.
	lbStart, err := svc.StartCLIAuth(ctx, CLIAuthStartInput{
		ClientName:    "loopback-cli",
		Mode:          "loopback",
		LoopbackURI:   "http://127.0.0.1:45123/callback",
		CodeChallenge: challenge,
	}, nil)
	if err != nil {
		t.Fatalf("StartCLIAuth loopback: %v", err)
	}
	if lbStart.DeviceCode != "" {
		t.Fatalf("loopback StartCLIAuth must return empty device_code, got %q", lbStart.DeviceCode)
	}

	// Even if a loopback request has a known device_code in SQLite, PollCLIAuth MUST reject it!
	knownDeviceCode := "known-loopback-device-code-secret"
	lbReqID := "0195b4e2-3d9a-7000-8000-000000000101"
	if _, err := st.CreateCLIAuthRequest(ctx, domain.CLIAuthRequest{
		ID:             lbReqID,
		UserCode:       "LBAA-2222",
		DeviceCodeHash: hashSecret(knownDeviceCode),
		CodeChallenge:  challenge,
		LoopbackURI:    "http://127.0.0.1:45124/callback",
		ClientName:     "loopback-cli",
		Status:         domain.CLIAuthStatusPending,
		ExpiresAt:      time.Now().UTC().Add(5 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PollCLIAuth(ctx, knownDeviceCode, verifier, "CLI", "127.0.0.1"); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("PollCLIAuth on pending loopback request expected ErrUnauthorized, got %v", err)
	}
	if _, err := svc.ApproveCLIAuthRequest(ctx, lbReqID, webAdmin, RoleViewer, nil, 7); err != nil {
		t.Fatalf("ApproveCLIAuthRequest loopback: %v", err)
	}
	if _, err := svc.PollCLIAuth(ctx, knownDeviceCode, verifier, "CLI", "127.0.0.1"); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("PollCLIAuth on approved loopback request expected ErrUnauthorized, got %v", err)
	}

	// 2. Device request must NOT be exchangeable via ExchangeCLIAuthCode, even if auth_code_hash were populated!
	knownAuthCode := "known-device-auth-code-secret"
	if _, err := st.CreateCLIAuthRequest(ctx, domain.CLIAuthRequest{
		ID:                "0195b4e2-3d9a-7000-8000-000000000102",
		UserCode:          "DVAA-3333",
		DeviceCodeHash:    hashSecret("dev-known-code-device"),
		CodeChallenge:     challenge,
		LoopbackURI:       "", // device mode
		ClientName:        "device-cli",
		Status:            domain.CLIAuthStatusApproved,
		ApprovedUserID:    adminUser.ID,
		ApprovedRole:      "viewer",
		AuthCodeHash:      hashSecret(knownAuthCode),
		AuthCodeExpiresAt: time.Now().UTC().Add(time.Minute),
		ExpiresAt:         time.Now().UTC().Add(5 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ExchangeCLIAuthCode(ctx, knownAuthCode, verifier, "CLI", "127.0.0.1"); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("ExchangeCLIAuthCode on device request expected ErrUnauthorized, got %v", err)
	}
}

func TestCLIAuthNonInteractiveActorsCannotApproveOrDeny(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "cli_non_interactive.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	svc, err := NewService(ctx, st, Options{AdminToken: "admin-secret"})
	if err != nil {
		t.Fatal(err)
	}
	adminUser, err := st.EnsureBreakGlassUser(ctx)
	if err != nil {
		t.Fatal(err)
	}
	webAdmin := actorFromUserWithCap(adminUser, "jwt", "web-fam", "web", "", nil)

	// Mint an admin mrk_... Service API token and authenticate via AuthenticateRequest.
	_, apiPlain, err := svc.CreateServiceAPIToken(ctx, webAdmin, "automation-admin", RoleAdmin, nil, 30)
	if err != nil {
		t.Fatalf("CreateServiceAPIToken: %v", err)
	}
	authBearer := func(tok string) *Actor {
		rec := httptest.NewRecorder()
		gc, _ := gin.CreateTestContext(rec)
		gc.Request = httptest.NewRequest(http.MethodPost, "/api/v1/auth/cli/requests/x/approve", nil)
		gc.Request.Header.Set("Authorization", "Bearer "+tok)
		a, err := svc.AuthenticateRequest(gc)
		if err != nil {
			t.Fatalf("AuthenticateRequest failed: %v", err)
		}
		return a
	}
	apiActor := authBearer(apiPlain)

	// Issue a CLI admin session via device flow and authenticate its CLI JWT.
	verifier := "non-interactive-verifier-0123456789abcdefgh"
	devStart, err := svc.StartCLIAuth(ctx, CLIAuthStartInput{
		ClientName:    "existing-cli",
		Mode:          "device",
		CodeChallenge: ComputePKCES256Challenge(verifier),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ApproveCLIAuthRequest(ctx, devStart.RequestID, webAdmin, RoleAdmin, nil, 7); err != nil {
		t.Fatal(err)
	}
	pollRes, err := svc.PollCLIAuth(ctx, devStart.DeviceCode, verifier, "CLI", "127.0.0.1")
	if err != nil || pollRes.Token == nil {
		t.Fatalf("PollCLIAuth: %+v err=%v", pollRes, err)
	}
	cliActor := authBearer(pollRes.Token.AccessToken)
	if cliActor.SessionKind != "cli" {
		t.Fatalf("expected CLI JWT actor SessionKind=cli, got %q", cliActor.SessionKind)
	}

	// Create a fresh pending request that neither api_token nor cli JWT may approve or deny.
	target, err := svc.StartCLIAuth(ctx, CLIAuthStartInput{
		ClientName:    "second-cli",
		Mode:          "device",
		CodeChallenge: ComputePKCES256Challenge(verifier),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := svc.ApproveCLIAuthRequest(ctx, target.RequestID, *apiActor, RoleViewer, nil, 7); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("api_token ApproveCLIAuthRequest expected ErrForbidden, got %v", err)
	}
	if err := svc.DenyCLIAuthRequest(ctx, target.RequestID, *apiActor); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("api_token DenyCLIAuthRequest expected ErrForbidden, got %v", err)
	}
	if _, err := svc.ApproveCLIAuthRequest(ctx, target.RequestID, *cliActor, RoleViewer, nil, 7); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("cli JWT ApproveCLIAuthRequest expected ErrForbidden, got %v", err)
	}
	if err := svc.DenyCLIAuthRequest(ctx, target.RequestID, *cliActor); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("cli JWT DenyCLIAuthRequest expected ErrForbidden, got %v", err)
	}
}
