package mcphttp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/handler"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
	"github.com/GeWuYou/mergerail/internal/mcphttp"
	"github.com/GeWuYou/mergerail/internal/mcpserver"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/router"
	"github.com/GeWuYou/mergerail/internal/scheduler"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
	"github.com/gin-gonic/gin"
)

type stubForge struct {
	forge.Client
}

func (stubForge) GetCurrentUser(context.Context) (forge.User, error) {
	return forge.User{ID: 1, Login: "merge-queue-bot"}, nil
}
func (stubForge) ListAccessibleRepos(context.Context) ([]forge.Repository, error) {
	return nil, nil
}
func (stubForge) GetFileContent(context.Context, string, string, string, string) ([]byte, bool, error) {
	return nil, false, nil
}

func newTestStack(t *testing.T) (*gin.Engine, *auth.Service) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "mcphttp.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	fc := stubForge{}
	pm, err := policy.NewManager(ctx, st, fc, nil)
	if err != nil {
		t.Fatalf("policy manager: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := scheduler.NewEngine(st, fc, pm, nil, logger)
	_, _ = eng.ProbeForge(ctx)

	authSvc, err := auth.NewService(ctx, st, auth.Options{
		AdminToken:     "admin-secret",
		PublicURL:      "https://mq.example.com",
		TrustedOrigins: []string{"https://trusted-client.example.com"},
		ForgeURL:       "http://gitea:3000",
	})
	if err != nil {
		t.Fatalf("auth service: %v", err)
	}

	apiSrv := handler.NewServer("v0.9.0-test", "http://gitea:3000", "admin-secret", st, pm, eng, nil).WithAuthService(authSvc)
	mcpSrv := mcpserver.New(handler.NewMCPBackend(apiSrv), "v0.9.0-test")
	mcpHandler := mcphttp.NewHandler(mcpSrv, authSvc, logger)

	spaFallback := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html>SPA</html>"))
	})
	engine := router.New(apiSrv, nil, httpresponse.NewWriter(logger), router.Options{
		WebEnabled: true,
		WebHandler: spaFallback,
		MCPHandler: mcpHandler,
	})
	return engine, authSvc
}

func TestMCPOAuthDiscoveryDCRConsentAndStreamableHTTP(t *testing.T) {
	engine, _ := newTestStack(t)

	doReq := func(method, target string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
		var rdr io.Reader
		if body != nil {
			rdr = bytes.NewReader(body)
		}
		req := httptest.NewRequest(method, target, rdr)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec
	}

	// 1. Unauthenticated POST /mcp and GET /mcp return 401 with WWW-Authenticate resource_metadata.
	for _, method := range []string{http.MethodPost, http.MethodGet} {
		rec := doReq(method, "https://mq.example.com/mcp", []byte(`{"jsonrpc":"2.0","id":1,"method":"ping"}`), nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s /mcp unauth expected 401, got %d body=%s", method, rec.Code, rec.Body.String())
		}
		wa := rec.Header().Get("WWW-Authenticate")
		if !strings.Contains(wa, `resource_metadata="https://mq.example.com/.well-known/oauth-protected-resource/mcp"`) {
			t.Fatalf("%s /mcp unexpected WWW-Authenticate: %q", method, wa)
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s /mcp expected Cache-Control: no-store, got %q", method, rec.Header().Get("Cache-Control"))
		}
	}

	// 2. Discovery metadata endpoints.
	for _, p := range []string{"/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp"} {
		rec := doReq(http.MethodGet, "https://mq.example.com"+p, nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s expected 200, got %d", p, rec.Code)
		}
		var meta map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &meta)
		if meta["resource"] != "https://mq.example.com/mcp" {
			t.Fatalf("GET %s unexpected resource: %+v", p, meta)
		}
	}
	asRec := doReq(http.MethodGet, "https://mq.example.com/.well-known/oauth-authorization-server", nil, nil)
	if asRec.Code != http.StatusOK {
		t.Fatalf("AS metadata expected 200, got %d", asRec.Code)
	}
	var asMeta map[string]any
	_ = json.Unmarshal(asRec.Body.Bytes(), &asMeta)
	if asMeta["issuer"] != "https://mq.example.com" || asMeta["registration_endpoint"] != "https://mq.example.com/oauth/register" {
		t.Fatalf("unexpected AS metadata: %+v", asMeta)
	}

	// 3. Unknown /oauth/* and /.well-known/* routes return JSON 404 (never SPA HTML).
	for _, p := range []string{"/oauth/unknown", "/.well-known/unknown", "/mcp/subpath"} {
		rec := doReq(http.MethodGet, "https://mq.example.com"+p, nil, nil)
		if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "<html>") {
			t.Fatalf("GET %s expected JSON 404, got %d body=%s", p, rec.Code, rec.Body.String())
		}
	}

	// 4. Dynamic client registration (POST /oauth/register).
	regRec := doReq(http.MethodPost, "https://mq.example.com/oauth/register", []byte(`{
		"client_name": "Antigravity MCP",
		"redirect_uris": ["http://127.0.0.1:49152/callback"]
	}`), map[string]string{"Content-Type": "application/json"})
	if regRec.Code != http.StatusCreated {
		t.Fatalf("POST /oauth/register expected 201, got %d body=%s", regRec.Code, regRec.Body.String())
	}
	var regResp struct {
		ClientID     string   `json:"client_id"`
		RedirectURIs []string `json:"redirect_uris"`
	}
	_ = json.Unmarshal(regRec.Body.Bytes(), &regResp)
	if !strings.HasPrefix(regResp.ClientID, "mr_mcp_") {
		t.Fatalf("unexpected client_id: %q", regResp.ClientID)
	}

	// 5. GET /oauth/authorize rejects unregistered redirect_uri directly with 400 (no redirect!).
	badAuth := doReq(http.MethodGet, "https://mq.example.com/oauth/authorize?client_id="+url.QueryEscape(regResp.ClientID)+"&redirect_uri=https://evil.example.com/cb&response_type=code", nil, nil)
	if badAuth.Code != http.StatusBadRequest || badAuth.Header().Get("Location") != "" {
		t.Fatalf("unregistered redirect expected 400 with no Location, got %d loc=%q", badAuth.Code, badAuth.Header().Get("Location"))
	}

	// Valid client+redirect with bad response_type redirects with error=unsupported_response_type&state=...
	badRT := doReq(http.MethodGet, "https://mq.example.com/oauth/authorize?client_id="+url.QueryEscape(regResp.ClientID)+"&redirect_uri="+url.QueryEscape(regResp.RedirectURIs[0])+"&response_type=token&state=s1", nil, nil)
	if badRT.Code != http.StatusFound {
		t.Fatalf("bad response_type expected 302, got %d", badRT.Code)
	}
	badRTLoc, _ := url.Parse(badRT.Header().Get("Location"))
	if badRTLoc.Query().Get("error") != "unsupported_response_type" || badRTLoc.Query().Get("state") != "s1" {
		t.Fatalf("unexpected error redirect: %s", badRT.Header().Get("Location"))
	}

	// 6. Full OAuth 2.1 authorization -> web admin consent -> token exchange -> /mcp tool call.
	verifier := "e2e-mcp-http-verifier-0123456789abcdefghijklm"
	challenge := auth.ComputePKCES256Challenge(verifier)
	authQuery := url.Values{
		"client_id":             {regResp.ClientID},
		"redirect_uri":          {regResp.RedirectURIs[0]},
		"response_type":         {"code"},
		"scope":                 {"dashboard.read queues.read"},
		"state":                 {"state-e2e"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"resource":              {"https://mq.example.com/mcp"},
	}
	authRec := doReq(http.MethodGet, "https://mq.example.com/oauth/authorize?"+authQuery.Encode(), nil, nil)
	if authRec.Code != http.StatusFound {
		t.Fatalf("GET /oauth/authorize expected 302, got %d body=%s", authRec.Code, authRec.Body.String())
	}
	consentLoc := authRec.Header().Get("Location")
	if !strings.HasPrefix(consentLoc, "https://mq.example.com/cli/authorize/") {
		t.Fatalf("unexpected authorize redirect: %q", consentLoc)
	}
	reqID := strings.TrimPrefix(consentLoc, "https://mq.example.com/cli/authorize/")

	// Log in as web admin to inspect and approve the consent request.
	loginRec := doReq(http.MethodPost, "https://mq.example.com/api/v1/auth/login", []byte(`{"token":"admin-secret"}`), map[string]string{"Content-Type": "application/json"})
	if loginRec.Code != http.StatusOK {
		t.Fatalf("web login failed: %d %s", loginRec.Code, loginRec.Body.String())
	}
	var loginResp generated.LoginResponse
	_ = json.Unmarshal(loginRec.Body.Bytes(), &loginResp)

	getReqRec := doReq(http.MethodGet, "https://mq.example.com/api/v1/auth/cli/requests/"+reqID, nil, map[string]string{
		"Authorization": "Bearer " + loginResp.AccessToken,
	})
	if getReqRec.Code != http.StatusOK {
		t.Fatalf("GET cli request expected 200, got %d body=%s", getReqRec.Code, getReqRec.Body.String())
	}
	var reqView generated.CLIAuthRequestView
	_ = json.Unmarshal(getReqRec.Body.Bytes(), &reqView)
	if reqView.Mode != generated.OauthRedirect || reqView.RedirectURI == nil || *reqView.RedirectURI != regResp.RedirectURIs[0] || reqView.OauthResource == nil || *reqView.OauthResource != "https://mq.example.com/mcp" {
		t.Fatalf("unexpected CLIAuthRequestView: %+v", reqView)
	}

	// Approve with viewer + narrow scopes (dashboard.read, policies.read — NO policies.write!).
	approveRec := doReq(http.MethodPost, "https://mq.example.com/api/v1/auth/cli/requests/"+reqID+"/approve", []byte(`{
		"role": "viewer",
		"scopes": ["dashboard.read", "policies.read"],
		"expires_in_days": 7
	}`), map[string]string{
		"Content-Type":  "application/json",
		"Authorization": "Bearer " + loginResp.AccessToken,
	})
	if approveRec.Code != http.StatusOK {
		t.Fatalf("approve expected 200, got %d body=%s", approveRec.Code, approveRec.Body.String())
	}
	var approveResp generated.CLIAuthApproveResponse
	_ = json.Unmarshal(approveRec.Body.Bytes(), &approveResp)
	if approveResp.CallbackURL == nil {
		t.Fatal("missing callback_url on oauth_redirect approve")
	}
	cbParsed, _ := url.Parse(*approveResp.CallbackURL)
	authCode := cbParsed.Query().Get("code")

	// Exchange code at POST /oauth/token (application/x-www-form-urlencoded).
	tokForm := url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {regResp.ClientID},
		"code":          {authCode},
		"code_verifier": {verifier},
		"redirect_uri":  {regResp.RedirectURIs[0]},
		"resource":      {"https://mq.example.com/mcp"},
	}
	tokRec := doReq(http.MethodPost, "https://mq.example.com/oauth/token", []byte(tokForm.Encode()), map[string]string{
		"Content-Type": "application/x-www-form-urlencoded",
	})
	if tokRec.Code != http.StatusOK {
		t.Fatalf("POST /oauth/token expected 200, got %d body=%s", tokRec.Code, tokRec.Body.String())
	}
	var tokResp struct {
		AccessToken  string `json:"access_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int    `json:"expires_in"`
		RefreshToken string `json:"refresh_token"`
	}
	_ = json.Unmarshal(tokRec.Body.Bytes(), &tokResp)
	if tokResp.AccessToken == "" || tokResp.RefreshToken == "" || tokResp.TokenType != "Bearer" {
		t.Fatalf("unexpected token response: %+v", tokResp)
	}

	// Verify ListAuthSessions surfaces session_kind="mcp".
	sessRec := doReq(http.MethodGet, "https://mq.example.com/api/v1/auth/sessions", nil, map[string]string{
		"Authorization": "Bearer " + loginResp.AccessToken,
	})
	if sessRec.Code != http.StatusOK {
		t.Fatalf("ListAuthSessions expected 200, got %d", sessRec.Code)
	}
	var sessList generated.AuthSessionListResponse
	_ = json.Unmarshal(sessRec.Body.Bytes(), &sessList)
	foundMCP := false
	for _, s := range sessList.Sessions {
		if s.SessionKind != nil && *s.SessionKind == generated.Mcp {
			foundMCP = true
		}
	}
	if !foundMCP {
		t.Fatalf("expected session_kind='mcp' in ListAuthSessions, got %+v", sessList.Sessions)
	}

	// RFC 8707 audience isolation: MCP token rejected on /api/v1/overview (401)!
	if apiRec := doReq(http.MethodGet, "https://mq.example.com/api/v1/overview", nil, map[string]string{
		"Authorization": "Bearer " + tokResp.AccessToken,
	}); apiRec.Code != http.StatusUnauthorized {
		t.Fatalf("MCP token on /api/v1/overview expected 401, got %d", apiRec.Code)
	}

	// 7. Streamable HTTP /mcp security & protocol checks.
	// Untrusted Origin -> 403.
	if badOrigin := doReq(http.MethodPost, "https://mq.example.com/mcp", []byte(`{"jsonrpc":"2.0","id":1,"method":"ping"}`), map[string]string{
		"Authorization": "Bearer " + tokResp.AccessToken,
		"Origin":        "https://evil.attacker.tld",
	}); badOrigin.Code != http.StatusForbidden {
		t.Fatalf("untrusted Origin expected 403, got %d", badOrigin.Code)
	}

	// Trusted Origin OPTIONS -> 204 + CORS headers.
	optRec := doReq(http.MethodOptions, "https://mq.example.com/mcp", nil, map[string]string{
		"Origin": "https://trusted-client.example.com",
	})
	if optRec.Code != http.StatusNoContent || optRec.Header().Get("Access-Control-Allow-Origin") != "https://trusted-client.example.com" {
		t.Fatalf("OPTIONS /mcp failed: code=%d allow-origin=%q", optRec.Code, optRec.Header().Get("Access-Control-Allow-Origin"))
	}

	// Authenticated GET /mcp -> 405 Method Not Allowed with Allow header.
	getRec := doReq(http.MethodGet, "https://mq.example.com/mcp", nil, map[string]string{
		"Authorization": "Bearer " + tokResp.AccessToken,
	})
	if getRec.Code != http.StatusMethodNotAllowed || !strings.Contains(getRec.Header().Get("Allow"), "POST") {
		t.Fatalf("authenticated GET /mcp expected 405, got %d allow=%q", getRec.Code, getRec.Header().Get("Allow"))
	}

	// Unsupported MCP-Protocol-Version header -> 400.
	if badVer := doReq(http.MethodPost, "https://mq.example.com/mcp", []byte(`{"jsonrpc":"2.0","id":1,"method":"ping"}`), map[string]string{
		"Authorization":        "Bearer " + tokResp.AccessToken,
		"MCP-Protocol-Version": "1999-01-01",
	}); badVer.Code != http.StatusBadRequest {
		t.Fatalf("unsupported MCP-Protocol-Version expected 400, got %d", badVer.Code)
	}

	// Initialize allocates Mcp-Session-Id & negotiates 2025-06-18.
	initRec := doReq(http.MethodPost, "https://mq.example.com/mcp", []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`), map[string]string{
		"Authorization": "Bearer " + tokResp.AccessToken,
		"Content-Type":  "application/json",
		"Accept":        "application/json, text/event-stream",
	})
	if initRec.Code != http.StatusOK {
		t.Fatalf("initialize expected 200, got %d body=%s", initRec.Code, initRec.Body.String())
	}
	sid := initRec.Header().Get("Mcp-Session-Id")
	if sid == "" || initRec.Header().Get("MCP-Protocol-Version") != "2025-06-18" {
		t.Fatalf("initialize missing session or protocol header: sid=%q ver=%q", sid, initRec.Header().Get("MCP-Protocol-Version"))
	}

	// Notification returns 202 Accepted.
	notifRec := doReq(http.MethodPost, "https://mq.example.com/mcp", []byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`), map[string]string{
		"Authorization":        "Bearer " + tokResp.AccessToken,
		"Mcp-Session-Id":       sid,
		"MCP-Protocol-Version": "2025-06-18",
	})
	if notifRec.Code != http.StatusAccepted {
		t.Fatalf("notification expected 202, got %d", notifRec.Code)
	}

	// Tool call allowed by viewer scope (mq_get_overview) succeeds via in-process handler backend!
	ovRec := doReq(http.MethodPost, "https://mq.example.com/mcp", []byte(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"mq_get_overview","arguments":{}}}`), map[string]string{
		"Authorization":        "Bearer " + tokResp.AccessToken,
		"Mcp-Session-Id":       sid,
		"MCP-Protocol-Version": "2025-06-18",
	})
	if ovRec.Code != http.StatusOK || !strings.Contains(ovRec.Body.String(), `\"v0.9.0-test\"`) || strings.Contains(ovRec.Body.String(), `"isError":true`) {
		t.Fatalf("mq_get_overview failed: code=%d body=%s", ovRec.Code, ovRec.Body.String())
	}

	// Tool call denied by RBAC scope (mq_patch_policy requires policies.write) returns isError=true with 403 forbidden!
	patchRec := doReq(http.MethodPost, "https://mq.example.com/mcp", []byte(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"mq_patch_policy","arguments":{"dry_run":true}}}`), map[string]string{
		"Authorization":  "Bearer " + tokResp.AccessToken,
		"Mcp-Session-Id": sid,
	})
	if patchRec.Code != http.StatusOK || !strings.Contains(patchRec.Body.String(), `"isError":true`) || !strings.Contains(patchRec.Body.String(), "403 forbidden") {
		t.Fatalf("mq_patch_policy expected 403 forbidden tool error, got code=%d body=%s", patchRec.Code, patchRec.Body.String())
	}

	// Revocable mrk_... Service API Token works on /mcp with exact RBAC enforcement!
	apiTokRec := doReq(http.MethodPost, "https://mq.example.com/api/v1/auth/tokens", []byte(`{
		"name": "mcp-readonly",
		"role": "viewer",
		"scopes": ["dashboard.read"]
	}`), map[string]string{
		"Content-Type":  "application/json",
		"Authorization": "Bearer " + loginResp.AccessToken,
	})
	if apiTokRec.Code != http.StatusCreated {
		t.Fatalf("create api token expected 201, got %d body=%s", apiTokRec.Code, apiTokRec.Body.String())
	}
	var apiTokResp generated.CreateAPITokenResponse
	_ = json.Unmarshal(apiTokRec.Body.Bytes(), &apiTokResp)

	mrkOv := doReq(http.MethodPost, "https://mq.example.com/mcp", []byte(`{"jsonrpc":"2.0","id":30,"method":"tools/call","params":{"name":"mq_get_overview","arguments":{}}}`), map[string]string{
		"Authorization": "Bearer " + apiTokResp.PlainToken,
	})
	if mrkOv.Code != http.StatusOK || !strings.Contains(mrkOv.Body.String(), `\"v0.9.0-test\"`) || strings.Contains(mrkOv.Body.String(), `"isError":true`) {
		t.Fatalf("mrk_ token mq_get_overview failed: code=%d body=%s", mrkOv.Code, mrkOv.Body.String())
	}
	mrkDenied := doReq(http.MethodPost, "https://mq.example.com/mcp", []byte(`{"jsonrpc":"2.0","id":31,"method":"tools/call","params":{"name":"mq_list_queues","arguments":{}}}`), map[string]string{
		"Authorization": "Bearer " + apiTokResp.PlainToken,
	})
	if mrkDenied.Code != http.StatusOK || !strings.Contains(mrkDenied.Body.String(), `"isError":true`) || !strings.Contains(mrkDenied.Body.String(), "403 forbidden") {
		t.Fatalf("mrk_ token without queues.read expected 403 forbidden, got code=%d body=%s", mrkDenied.Code, mrkDenied.Body.String())
	}

	// SSE response when Accept requests text/event-stream exclusively.
	sseRec := doReq(http.MethodPost, "https://mq.example.com/mcp", []byte(`{"jsonrpc":"2.0","id":4,"method":"ping"}`), map[string]string{
		"Authorization":  "Bearer " + tokResp.AccessToken,
		"Mcp-Session-Id": sid,
		"Accept":         "text/event-stream",
	})
	if sseRec.Code != http.StatusOK || !strings.HasPrefix(sseRec.Header().Get("Content-Type"), "text/event-stream") || !strings.HasPrefix(sseRec.Body.String(), "event: message\ndata: ") {
		t.Fatalf("SSE response unexpected: code=%d ct=%q body=%q", sseRec.Code, sseRec.Header().Get("Content-Type"), sseRec.Body.String())
	}

	// Cross-owner Mcp-Session-Id (using MERGERAIL_ADMIN_TOKEN with the OAuth session's sid) -> 404!
	if crossSID := doReq(http.MethodPost, "https://mq.example.com/mcp", []byte(`{"jsonrpc":"2.0","id":5,"method":"ping"}`), map[string]string{
		"Authorization":  "Bearer admin-secret",
		"Mcp-Session-Id": sid,
	}); crossSID.Code != http.StatusNotFound {
		t.Fatalf("mismatched session owner expected 404, got %d", crossSID.Code)
	}

	// Static MERGERAIL_ADMIN_TOKEN works on /mcp with admin RBAC (can patch global policy!).
	adminPatch := doReq(http.MethodPost, "https://mq.example.com/mcp", []byte(`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"mq_patch_policy","arguments":{"dry_run":true}}}`), map[string]string{
		"Authorization": "Bearer admin-secret",
	})
	if adminPatch.Code != http.StatusOK || strings.Contains(adminPatch.Body.String(), `"isError":true`) || !strings.Contains(adminPatch.Body.String(), `\"dry_run\": true`) {
		t.Fatalf("admin mq_patch_policy failed: code=%d body=%s", adminPatch.Code, adminPatch.Body.String())
	}

	// DELETE /mcp terminates session -> 204, and subsequent reuse returns 404.
	delRec := doReq(http.MethodDelete, "https://mq.example.com/mcp", nil, map[string]string{
		"Authorization":  "Bearer " + tokResp.AccessToken,
		"Mcp-Session-Id": sid,
	})
	if delRec.Code != http.StatusNoContent {
		t.Fatalf("DELETE /mcp expected 204, got %d", delRec.Code)
	}
	if afterDel := doReq(http.MethodPost, "https://mq.example.com/mcp", []byte(`{"jsonrpc":"2.0","id":7,"method":"ping"}`), map[string]string{
		"Authorization":  "Bearer " + tokResp.AccessToken,
		"Mcp-Session-Id": sid,
	}); afterDel.Code != http.StatusNotFound {
		t.Fatalf("reusing deleted session expected 404, got %d", afterDel.Code)
	}

	// Refresh token rotation via POST /oauth/token (grant_type=refresh_token).
	refForm := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {tokResp.RefreshToken},
		"resource":      {"https://mq.example.com/mcp"},
	}
	refRec := doReq(http.MethodPost, "https://mq.example.com/oauth/token", []byte(refForm.Encode()), map[string]string{
		"Content-Type": "application/x-www-form-urlencoded",
	})
	if refRec.Code != http.StatusOK {
		t.Fatalf("refresh_token grant expected 200, got %d body=%s", refRec.Code, refRec.Body.String())
	}

	// Deny consent endpoint returns callback_url for oauth_redirect flow.
	denyAuthRec := doReq(http.MethodGet, "https://mq.example.com/oauth/authorize?"+authQuery.Encode(), nil, nil)
	denyReqID := strings.TrimPrefix(denyAuthRec.Header().Get("Location"), "https://mq.example.com/cli/authorize/")
	denyRec := doReq(http.MethodPost, "https://mq.example.com/api/v1/auth/cli/requests/"+denyReqID+"/deny", nil, map[string]string{
		"Authorization": "Bearer " + loginResp.AccessToken,
	})
	if denyRec.Code != http.StatusOK {
		t.Fatalf("deny expected 200, got %d body=%s", denyRec.Code, denyRec.Body.String())
	}
	var denyResp generated.CLIAuthDenyResponse
	_ = json.Unmarshal(denyRec.Body.Bytes(), &denyResp)
	if !denyResp.Ok || denyResp.CallbackURL == nil || !strings.Contains(*denyResp.CallbackURL, "error=access_denied") {
		t.Fatalf("unexpected deny response: %+v", denyResp)
	}
}
