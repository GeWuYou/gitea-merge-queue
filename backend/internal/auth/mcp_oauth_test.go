package auth

import (
	"context"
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

func TestNormalizeResourceURI(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"https://MQ.Example.COM:443/mcp/", "https://mq.example.com/mcp"},
		{"HTTPS://mq.example.com/mcp", "https://mq.example.com/mcp"},
		{"http://localhost:80/mcp/", "http://localhost/mcp"},
		{"http://[::1]:80/mcp/", "http://[::1]/mcp"},
		{"http://127.0.0.1:8090/mcp/", "http://127.0.0.1:8090/mcp"},
		{"https://mq.example.com:8443/mcp", "https://mq.example.com:8443/mcp"},
		{"https://mq.example.com/", "https://mq.example.com/"},
		{"", ""},
		{"not-a-uri", ""},
	}
	for _, tc := range cases {
		if got := NormalizeResourceURI(tc.in); got != tc.want {
			t.Fatalf("NormalizeResourceURI(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestValidateOAuthRedirectURI(t *testing.T) {
	valid := []string{
		"http://127.0.0.1:49152/callback",
		"http://127.0.0.1:80/cb?foo=1",
		"http://localhost:3000/oauth/callback",
		"http://[::1]:54321",
		"https://claude.ai/api/mcp/auth_callback",
		"https://app.example.com:8443/cb?x=1",
		"cursor://anysphere.cursor-mcp/oauth/callback",
		"vscode://publisher.ext/callback",
		"vscode-insiders://publisher.ext/callback",
		"windsurf://mcp/callback",
		"antigravity://oauth/callback",
		"claude://mcp/callback",
	}
	for _, raw := range valid {
		got, err := ValidateOAuthRedirectURI(raw)
		if err != nil || got != raw {
			t.Fatalf("ValidateOAuthRedirectURI(%q) = (%q, %v), want (%q, nil)", raw, got, err, raw)
		}
	}

	invalid := []string{
		"",
		"   ",
		"http://127.0.0.1:49152/callback ",
		"http://127.0.0.1/callback",
		"http://localhost/callback",
		"http://example.com:8080/callback",
		"http://192.168.1.10:8080/callback",
		"http://127.0.0.1:0/callback",
		"http://127.0.0.1:70000/callback",
		"https:///no-host",
		"https://example.com/callback#frag",
		(&url.URL{Scheme: "https", User: url.UserPassword("test-user", "test-pass"), Host: "example.com", Path: "/callback"}).String(),
		"javascript:alert(1)",
		"data:text/html,<script>alert(1)</script>",
		"file:///etc/passwd",
		"evilscheme://callback",
		"cursor://",
	}
	for _, raw := range invalid {
		if got, err := ValidateOAuthRedirectURI(raw); !errors.Is(err, domain.ErrInvalidPolicy) {
			t.Fatalf("ValidateOAuthRedirectURI(%q) expected ErrInvalidPolicy, got (%q, %v)", raw, got, err)
		}
	}
}

func TestMCPOAuthFullFlowAudienceIsolationAndRefreshReuse(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "mcp_oauth.db"))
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
		ExternalID: "101",
	}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	webAdmin := actorFromUserWithCap(adminUser, "jwt", "web-fam", "web", "", nil)

	verifier := "mcp-pkce-verifier-0123456789abcdefghijklmnopqrstuvwxyz"
	challenge := ComputePKCES256Challenge(verifier)
	r := httptest.NewRequest(http.MethodGet, "https://mq.example.com/oauth/authorize", nil)

	client, anonClient := testMCPOAuthRegisterClients(ctx, t, svc)
	reqID := testMCPOAuthStartAuthorize(ctx, t, svc, client, challenge, r)
	pair1 := testMCPOAuthApproveAndExchange(ctx, t, svc, webAdmin, client, anonClient, reqID, verifier)
	testMCPOAuthAudienceAndRefresh(ctx, t, svc, pair1)
	testMCPOAuthDenyAndAudits(ctx, t, st, svc, webAdmin, client, challenge, r)
}

func testMCPOAuthRegisterClients(ctx context.Context, t *testing.T, svc *Service) (domain.OAuthClient, domain.OAuthClient) {
	t.Helper()
	client, err := svc.RegisterOAuthClient(ctx, OAuthClientRegistrationRequest{
		ClientName:   "Cursor MCP",
		RedirectURIs: []string{"cursor://anysphere.cursor-mcp/oauth/callback?from=mcp"},
	})
	if err != nil {
		t.Fatalf("RegisterOAuthClient: %v", err)
	}
	if !strings.HasPrefix(client.ClientID, "mr_mcp_") || len(client.ClientID) != len("mr_mcp_")+24 {
		t.Fatalf("unexpected client_id format: %q", client.ClientID)
	}

	anonClient, err := svc.RegisterOAuthClient(ctx, OAuthClientRegistrationRequest{
		RedirectURIs: []string{"http://127.0.0.1:41234/cb"},
	})
	if err != nil || anonClient.ClientName != "MCP Client" {
		t.Fatalf("expected default client_name 'MCP Client', got %+v err=%v", anonClient, err)
	}
	if _, err := svc.RegisterOAuthClient(ctx, OAuthClientRegistrationRequest{
		RedirectURIs: []string{"javascript:alert(1)"},
	}); !errors.Is(err, domain.ErrInvalidPolicy) {
		t.Fatalf("expected ErrInvalidPolicy for javascript redirect_uri, got %v", err)
	}
	return client, anonClient
}

func testMCPOAuthStartAuthorize(ctx context.Context, t *testing.T, svc *Service, client domain.OAuthClient, challenge string, r *http.Request) string {
	t.Helper()
	_, oauthErr, validRedir, err := svc.StartMCPOAuthAuthorize(ctx, MCPOAuthAuthorizeParams{
		ClientID:            "mr_mcp_unknown",
		RedirectURI:         "https://evil.example.com/cb",
		ResponseType:        "code",
		CodeChallenge:       challenge,
		CodeChallengeMethod: "S256",
	}, r)
	if !errors.Is(err, domain.ErrInvalidPolicy) || validRedir != "" || oauthErr == nil {
		t.Fatalf("unknown client must fail with empty validatedRedirectURI, got oauthErr=%v validRedir=%q err=%v", oauthErr, validRedir, err)
	}

	_, oauthErr, validRedir, err = svc.StartMCPOAuthAuthorize(ctx, MCPOAuthAuthorizeParams{
		ClientID:            client.ClientID,
		RedirectURI:         "https://evil.example.com/cb",
		ResponseType:        "code",
		CodeChallenge:       challenge,
		CodeChallengeMethod: "S256",
	}, r)
	if !errors.Is(err, domain.ErrInvalidPolicy) || validRedir != "" || oauthErr == nil {
		t.Fatalf("unregistered redirect_uri must fail with empty validatedRedirectURI, got oauthErr=%v validRedir=%q err=%v", oauthErr, validRedir, err)
	}

	_, oauthErr, validRedir, err = svc.StartMCPOAuthAuthorize(ctx, MCPOAuthAuthorizeParams{
		ClientID:            client.ClientID,
		RedirectURI:         client.RedirectURIs[0],
		ResponseType:        "code",
		CodeChallenge:       challenge,
		CodeChallengeMethod: "S256",
		Resource:            "https://other.example.com/mcp",
	}, r)
	if err != nil || validRedir != client.RedirectURIs[0] || oauthErr == nil || oauthErr.Code != "invalid_target" {
		t.Fatalf("wrong resource expected invalid_target with validated redirect, got oauthErr=%+v validRedir=%q err=%v", oauthErr, validRedir, err)
	}

	authPageURL, oauthErr, validRedir, err := svc.StartMCPOAuthAuthorize(ctx, MCPOAuthAuthorizeParams{
		ClientID:            client.ClientID,
		RedirectURI:         client.RedirectURIs[0],
		ResponseType:        "code",
		Scope:               "dashboard.read queues.read queues.operate",
		State:               "xyz-state-1",
		CodeChallenge:       challenge,
		CodeChallengeMethod: "S256",
		Resource:            "https://MQ.EXAMPLE.COM:443/mcp/",
		RequestedIP:         "10.0.0.5",
	}, r)
	if err != nil || oauthErr != nil || validRedir != client.RedirectURIs[0] {
		t.Fatalf("StartMCPOAuthAuthorize failed: url=%q oauthErr=%+v validRedir=%q err=%v", authPageURL, oauthErr, validRedir, err)
	}
	reqID := strings.TrimPrefix(authPageURL, "https://mq.example.com/cli/authorize/")
	pending, err := svc.GetCLIAuthRequest(ctx, reqID)
	if err != nil || pending.Mode() != "oauth_redirect" || pending.RequestedPreset != "operator" || pending.OAuthResource != "https://mq.example.com/mcp" {
		t.Fatalf("unexpected pending request: %+v err=%v", pending, err)
	}
	return reqID
}

func testMCPOAuthApproveAndExchange(
	ctx context.Context,
	t *testing.T,
	svc *Service,
	webAdmin Actor,
	client, anonClient domain.OAuthClient,
	reqID, verifier string,
) TokenPair {
	t.Helper()
	approveRes, err := svc.ApproveCLIAuthRequest(ctx, reqID, webAdmin, RoleOperator, []string{"dashboard.read", "queues.read"}, 14)
	if err != nil {
		t.Fatalf("ApproveCLIAuthRequest: %v", err)
	}
	if approveRes.Mode != "oauth_redirect" {
		t.Fatalf("expected mode=oauth_redirect, got %q", approveRes.Mode)
	}
	cbURL, err := url.Parse(approveRes.CallbackURL)
	if err != nil {
		t.Fatalf("parse callback url: %v", err)
	}
	if cbURL.Query().Get("from") != "mcp" || cbURL.Query().Get("state") != "xyz-state-1" || cbURL.Query().Get("code") == "" {
		t.Fatalf("callback URL missing expected params: %s", approveRes.CallbackURL)
	}
	code := cbURL.Query().Get("code")

	if _, err := svc.ExchangeCLIAuthCode(ctx, code, verifier, "CLI", "127.0.0.1"); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("ExchangeCLIAuthCode must reject mcp_oauth code, got %v", err)
	}
	if _, oErr, _ := svc.ExchangeMCPOAuthCode(ctx, anonClient.ClientID, code, verifier, client.RedirectURIs[0], "", "MCP", "10.0.0.5"); oErr == nil || oErr.Code != "invalid_grant" {
		t.Fatalf("wrong client_id expected invalid_grant, got %+v", oErr)
	}
	if _, oErr, _ := svc.ExchangeMCPOAuthCode(ctx, client.ClientID, code, "wrong-verifier-0123456789abcdefghijklmnopqrstuvwxyz", client.RedirectURIs[0], "", "MCP", "10.0.0.5"); oErr == nil || oErr.Code != "invalid_grant" {
		t.Fatalf("wrong verifier expected invalid_grant, got %+v", oErr)
	}

	pair1, oErr, err := svc.ExchangeMCPOAuthCode(ctx, client.ClientID, code, verifier, client.RedirectURIs[0], "https://mq.example.com/mcp", "Cursor/1.0", "10.0.0.5")
	if err != nil || oErr != nil {
		t.Fatalf("ExchangeMCPOAuthCode failed: oErr=%+v err=%v", oErr, err)
	}
	if pair1.Actor.SessionKind != "mcp" || pair1.Actor.Role != RoleOperator || len(pair1.Actor.Capabilities) != 2 {
		t.Fatalf("unexpected MCP actor: %+v", pair1.Actor)
	}
	if _, oErr, _ := svc.ExchangeMCPOAuthCode(ctx, client.ClientID, code, verifier, client.RedirectURIs[0], "", "Cursor/1.0", "10.0.0.5"); oErr == nil || oErr.Code != "invalid_grant" {
		t.Fatalf("second code exchange expected invalid_grant, got %+v", oErr)
	}
	return pair1
}

func testMCPOAuthAudienceAndRefresh(ctx context.Context, t *testing.T, svc *Service, pair1 TokenPair) {
	t.Helper()
	makeGinReq := func(tok string) *gin.Context {
		rec := httptest.NewRecorder()
		gc, _ := gin.CreateTestContext(rec)
		gc.Request = httptest.NewRequest(http.MethodPost, "https://mq.example.com/mcp", nil)
		gc.Request.Header.Set("Authorization", "Bearer "+tok)
		return gc
	}
	if _, err := svc.AuthenticateRequest(makeGinReq(pair1.AccessToken)); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("AuthenticateRequest (/api/v1/*) must reject MCP-audience JWT, got %v", err)
	}
	mcpActor, err := svc.AuthenticateMCPRequest(makeGinReq(pair1.AccessToken), "https://MQ.EXAMPLE.COM:443/mcp/")
	if err != nil || mcpActor.SessionKind != "mcp" || mcpActor.Role != RoleOperator {
		t.Fatalf("AuthenticateMCPRequest failed: actor=%+v err=%v", mcpActor, err)
	}
	if _, err := svc.AuthenticateMCPRequest(makeGinReq(pair1.AccessToken), "https://other.example.com/mcp"); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("AuthenticateMCPRequest must reject mismatched audience, got %v", err)
	}

	webPair, err := svc.LoginWithAdminToken(ctx, "admin-secret", "Browser", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AuthenticateMCPRequest(makeGinReq(webPair.AccessToken), "https://mq.example.com/mcp"); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("AuthenticateMCPRequest must reject non-MCP web JWT, got %v", err)
	}
	if err := requireInteractiveConsentActor(*mcpActor); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("MCP actor must not be allowed to approve/deny consent requests, got %v", err)
	}

	if _, oErr, _ := svc.RefreshMCPOAuthToken(ctx, webPair.RefreshToken, "https://mq.example.com/mcp", "MCP", "10.0.0.5"); oErr == nil || oErr.Code != "invalid_grant" {
		t.Fatalf("RefreshMCPOAuthToken must reject web refresh token, got %+v", oErr)
	}
	if _, err := svc.Refresh(ctx, webPair.RefreshToken, "Browser", "127.0.0.1"); err != nil {
		t.Fatalf("web refresh token should remain intact after rejected MCP refresh: %v", err)
	}
	if _, err := svc.Refresh(ctx, pair1.RefreshToken, "Browser", "127.0.0.1"); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("web Refresh must reject MCP refresh token, got %v", err)
	}
	if _, err := svc.RefreshCLI(ctx, pair1.RefreshToken, "CLI", "127.0.0.1"); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("RefreshCLI must reject MCP refresh token, got %v", err)
	}

	pair2, oErr, err := svc.RefreshMCPOAuthToken(ctx, pair1.RefreshToken, "https://mq.example.com/mcp", "Cursor/1.0", "10.0.0.5")
	if err != nil || oErr != nil || pair2.RefreshToken == pair1.RefreshToken {
		t.Fatalf("RefreshMCPOAuthToken failed: oErr=%+v err=%v", oErr, err)
	}
	if _, oErr, _ := svc.RefreshMCPOAuthToken(ctx, pair1.RefreshToken, "https://mq.example.com/mcp", "Attacker", "10.0.0.9"); oErr == nil || oErr.Code != "invalid_grant" {
		t.Fatalf("replayed MCP refresh token expected invalid_grant, got %+v", oErr)
	}
	if _, err := svc.AuthenticateMCPRequest(makeGinReq(pair2.AccessToken), "https://mq.example.com/mcp"); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("expected pair2 AccessToken immediately revoked after replay, got %v", err)
	}
}

func testMCPOAuthDenyAndAudits(
	ctx context.Context,
	t *testing.T,
	st store.Store,
	svc *Service,
	webAdmin Actor,
	client domain.OAuthClient,
	challenge string,
	r *http.Request,
) {
	t.Helper()
	denyPageURL, _, _, err := svc.StartMCPOAuthAuthorize(ctx, MCPOAuthAuthorizeParams{
		ClientID:            client.ClientID,
		RedirectURI:         client.RedirectURIs[0],
		ResponseType:        "code",
		State:               "deny-state-2",
		CodeChallenge:       challenge,
		CodeChallengeMethod: "S256",
	}, r)
	if err != nil {
		t.Fatal(err)
	}
	denyReqID := strings.TrimPrefix(denyPageURL, "https://mq.example.com/cli/authorize/")
	denyRes, err := svc.DenyCLIAuthRequestWithResult(ctx, denyReqID, webAdmin)
	if err != nil {
		t.Fatalf("DenyCLIAuthRequestWithResult: %v", err)
	}
	denyCB, err := url.Parse(denyRes.CallbackURL)
	if err != nil {
		t.Fatalf("parse deny callback URL: %v", err)
	}
	if denyCB.Query().Get("error") != "access_denied" || denyCB.Query().Get("state") != "deny-state-2" || denyCB.Query().Get("from") != "mcp" {
		t.Fatalf("unexpected deny callback URL: %s", denyRes.CallbackURL)
	}

	audits, _, err := st.ListSecurityAudits(ctx, domain.SecurityAuditFilter{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	actions := map[domain.SecurityAuditAction]bool{}
	for _, rec := range audits {
		actions[rec.Action] = true
	}
	for _, want := range []domain.SecurityAuditAction{
		domain.AuditActionMCPClientRegistered,
		domain.AuditActionMCPApproved,
		domain.AuditActionMCPDenied,
		domain.AuditActionMCPExchanged,
		domain.AuditActionTokenReplayRevoked,
	} {
		if !actions[want] {
			t.Fatalf("expected security audit action %q in %+v", want, actions)
		}
	}
	if queueEvents, total, err := st.ListEvents(ctx, store.EventFilter{Limit: 50}); err != nil || total != 0 || len(queueEvents) != 0 {
		t.Fatalf("expected zero queue audit_events from MCP OAuth flows, got total=%d err=%v", total, err)
	}
}

func TestOAuthRegisterGlobalAndPerIPRateLimit(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "oauth_dcr_rate.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	base := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	svc, err := NewService(ctx, st, Options{AdminToken: "admin-secret"})
	if err != nil {
		t.Fatal(err)
	}
	svc.now = func() time.Time { return base }

	// Single IP hits per-IP cap at 15/min; extra denied calls must not drain global 30/min budget.
	for i := range 15 {
		if ok, _ := svc.AllowOAuthRegisterRate("198.51.100.1"); !ok {
			t.Fatalf("IP1 call %d expected allowed", i+1)
		}
	}
	for range 20 {
		if ok, _ := svc.AllowOAuthRegisterRate("198.51.100.1"); ok {
			t.Fatal("IP1 above per-IP limit must be denied")
		}
	}

	// Second IP can still use the remaining 15 slots of the 30/min global cap.
	for i := range 15 {
		if ok, _ := svc.AllowOAuthRegisterRate("198.51.100.2"); !ok {
			t.Fatalf("IP2 call %d expected allowed", i+1)
		}
	}
	// Third fresh IP must be blocked by the 30/min global cap.
	if ok, retry := svc.AllowOAuthRegisterRate("198.51.100.3"); ok || retry < 1 {
		t.Fatalf("IP3 expected denied by global DCR rate limit, ok=%v retry=%d", ok, retry)
	}
}
