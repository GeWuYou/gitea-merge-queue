package handler_test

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
	"testing"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/handler"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/router"
	"github.com/GeWuYou/mergerail/internal/scheduler"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
	"github.com/gin-gonic/gin"
)

type cliAuthTestHarness struct {
	t *testing.T
	r http.Handler
}

func (h cliAuthTestHarness) doJSON(method, target, bearer string, body any, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, target, &buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	for _, ck := range cookies {
		req.AddCookie(ck)
	}
	rec := httptest.NewRecorder()
	h.r.ServeHTTP(rec, req)
	return rec
}

func TestCLIAuthHTTPFlowsScopeEnforcementRevocationAndIsolation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "cli_http.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	fc := stubForge{}
	pm, err := policy.NewManager(ctx, st, fc, nil)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := scheduler.NewEngine(st, fc, pm, nil, logger)
	srv := handler.NewServer("test", "http://gitea:3000", "admin-secret", st, pm, eng, nil)
	r := router.New(srv, nil, httpresponse.NewWriter(logger), router.Options{WebEnabled: false})
	h := cliAuthTestHarness{t: t, r: r}

	webLogin, webRefreshCookie := loginCLIAuthTestAdmin(h)
	verifier := "http-loopback-verifier-0123456789abcdefghijk"
	challenge := auth.ComputePKCES256Challenge(verifier)

	cliTok := runCLILoopbackFlow(h, webLogin.AccessToken, verifier, challenge)
	cliFamilyID := assertCLIScopeAndSessionMetadata(h, webLogin.AccessToken, cliTok.AccessToken)
	assertCLITokenIsolationRefreshAndRevoke(h, webLogin.AccessToken, webRefreshCookie, cliTok, cliFamilyID)
	deviceToken := runCLIDeviceFlow(h, webLogin.AccessToken, verifier, challenge)
	assertNonInteractiveActorsDeniedConsent(h, webLogin.AccessToken, deviceToken, challenge)
}

func loginCLIAuthTestAdmin(h cliAuthTestHarness) (generated.LoginResponse, *http.Cookie) {
	t := h.t
	t.Helper()
	loginRec := h.doJSON(http.MethodPost, "/api/v1/auth/login", "", map[string]string{"token": "admin-secret"})
	if loginRec.Code != http.StatusOK {
		t.Fatalf("web login failed: %d %s", loginRec.Code, loginRec.Body.String())
	}
	var webLogin generated.LoginResponse
	_ = json.Unmarshal(loginRec.Body.Bytes(), &webLogin)
	webRefreshCookie := findCookie(loginRec.Result().Cookies(), auth.RefreshCookieName)
	if webRefreshCookie == nil {
		t.Fatal("missing web refresh cookie")
	}
	return webLogin, webRefreshCookie
}

func runCLILoopbackFlow(h cliAuthTestHarness, adminToken, verifier, challenge string) generated.CLITokenResponse {
	t := h.t
	t.Helper()
	startRec := h.doJSON(http.MethodPost, "/api/v1/auth/cli/start", "", map[string]any{
		"client_name":           "mergerail CLI (test)",
		"mode":                  "loopback",
		"loopback_uri":          "http://127.0.0.1:45678/callback",
		"code_challenge":        challenge,
		"code_challenge_method": "S256",
		"requested_preset":      "analyst",
	})
	if startRec.Code != http.StatusCreated {
		t.Fatalf("start CLI auth expected 201, got %d body=%s", startRec.Code, startRec.Body.String())
	}
	var startResp generated.CLIAuthStartResponse
	_ = json.Unmarshal(startRec.Body.Bytes(), &startResp)
	if startResp.DeviceCode != "" {
		t.Fatalf("loopback start must not return device_code, got %q", startResp.DeviceCode)
	}

	if badStart := h.doJSON(http.MethodPost, "/api/v1/auth/cli/start", "", map[string]any{
		"client_name":    "evil",
		"mode":           "loopback",
		"loopback_uri":   "https://evil.example.com/callback",
		"code_challenge": challenge,
	}); badStart.Code != http.StatusBadRequest {
		t.Fatalf("bad loopback URI expected 400, got %d body=%s", badStart.Code, badStart.Body.String())
	}

	if unauthReq := h.doJSON(http.MethodGet, "/api/v1/auth/cli/requests/"+startResp.RequestID, "", nil); unauthReq.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET cli request expected 401, got %d", unauthReq.Code)
	}
	if unauthApprove := h.doJSON(http.MethodPost, "/api/v1/auth/cli/requests/"+startResp.RequestID+"/approve", "", map[string]any{"role": "viewer"}); unauthApprove.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated approve expected 401, got %d", unauthApprove.Code)
	}

	getReqRec := h.doJSON(http.MethodGet, "/api/v1/auth/cli/requests/"+startResp.RequestID, adminToken, nil)
	if getReqRec.Code != http.StatusOK {
		t.Fatalf("GET cli request expected 200, got %d body=%s", getReqRec.Code, getReqRec.Body.String())
	}
	var reqView generated.CLIAuthRequestView
	_ = json.Unmarshal(getReqRec.Body.Bytes(), &reqView)
	if reqView.UserCode != startResp.UserCode || reqView.Status != generated.CLIAuthRequestViewStatusPending || reqView.Mode != generated.Loopback {
		t.Fatalf("unexpected CLIAuthRequestView: %+v", reqView)
	}

	approveRec := h.doJSON(http.MethodPost, "/api/v1/auth/cli/requests/"+startResp.RequestID+"/approve", adminToken, map[string]any{
		"role":            "viewer",
		"scopes":          []string{"dashboard.read", "queues.read"},
		"expires_in_days": 14,
	})
	if approveRec.Code != http.StatusOK {
		t.Fatalf("approve expected 200, got %d body=%s", approveRec.Code, approveRec.Body.String())
	}
	var approveResp generated.CLIAuthApproveResponse
	_ = json.Unmarshal(approveRec.Body.Bytes(), &approveResp)
	if !approveResp.Ok || approveResp.CallbackURL == nil {
		t.Fatalf("unexpected approveResp: %+v", approveResp)
	}
	cbURL, _ := url.Parse(*approveResp.CallbackURL)
	exchRec := h.doJSON(http.MethodPost, "/api/v1/auth/cli/exchange", "", map[string]string{
		"code":          cbURL.Query().Get("code"),
		"code_verifier": verifier,
	})
	if exchRec.Code != http.StatusOK {
		t.Fatalf("exchange expected 200, got %d body=%s", exchRec.Code, exchRec.Body.String())
	}
	var cliTok generated.CLITokenResponse
	_ = json.Unmarshal(exchRec.Body.Bytes(), &cliTok)
	if cliTok.Role != generated.UserRoleViewer || len(cliTok.Capabilities) != 2 {
		t.Fatalf("unexpected CLITokenResponse: %+v", cliTok)
	}
	return cliTok
}

func assertCLIScopeAndSessionMetadata(h cliAuthTestHarness, adminToken, cliAccessToken string) string {
	t := h.t
	t.Helper()
	if qRec := h.doJSON(http.MethodGet, "/api/v1/queues", cliAccessToken, nil); qRec.Code != http.StatusOK {
		t.Fatalf("CLI queues.read expected 200, got %d body=%s", qRec.Code, qRec.Body.String())
	}
	if uRec := h.doJSON(http.MethodGet, "/api/v1/users", cliAccessToken, nil); uRec.Code != http.StatusForbidden {
		t.Fatalf("CLI users.manage expected 403, got %d body=%s", uRec.Code, uRec.Body.String())
	}

	sessRec := h.doJSON(http.MethodGet, "/api/v1/auth/sessions", adminToken, nil)
	if sessRec.Code != http.StatusOK {
		t.Fatalf("ListAuthSessions expected 200, got %d", sessRec.Code)
	}
	var sessList generated.AuthSessionListResponse
	_ = json.Unmarshal(sessRec.Body.Bytes(), &sessList)
	for _, s := range sessList.Sessions {
		if s.SessionKind == nil || *s.SessionKind != "cli" {
			continue
		}
		if s.ClientName == nil || *s.ClientName != "mergerail CLI (test)" {
			t.Fatalf("unexpected CLI session client_name: %+v", s)
		}
		if s.RoleCap == nil || *s.RoleCap != generated.UserRoleViewer || s.Scopes == nil || len(*s.Scopes) != 2 {
			t.Fatalf("unexpected CLI session caps: %+v", s)
		}
		return s.FamilyID
	}
	t.Fatalf("expected CLI session in ListAuthSessions, got %+v", sessList.Sessions)
	return ""
}

func assertCLITokenIsolationRefreshAndRevoke(
	h cliAuthTestHarness,
	adminToken string,
	webRefreshCookie *http.Cookie,
	cliTok generated.CLITokenResponse,
	cliFamilyID string,
) {
	t := h.t
	t.Helper()
	if crossCLI := h.doJSON(http.MethodPost, "/api/v1/auth/cli/refresh", "", map[string]string{"refresh_token": webRefreshCookie.Value}); crossCLI.Code != http.StatusUnauthorized {
		t.Fatalf("web token on /auth/cli/refresh expected 401, got %d", crossCLI.Code)
	}
	if crossWeb := h.doJSON(http.MethodPost, "/api/v1/auth/refresh", "", nil, &http.Cookie{Name: auth.RefreshCookieName, Value: cliTok.RefreshToken}); crossWeb.Code != http.StatusUnauthorized {
		t.Fatalf("CLI token on /auth/refresh expected 401, got %d", crossWeb.Code)
	}

	refRec := h.doJSON(http.MethodPost, "/api/v1/auth/cli/refresh", "", map[string]string{"refresh_token": cliTok.RefreshToken})
	if refRec.Code != http.StatusOK {
		t.Fatalf("CLI refresh expected 200, got %d body=%s", refRec.Code, refRec.Body.String())
	}
	var cliTok2 generated.CLITokenResponse
	_ = json.Unmarshal(refRec.Body.Bytes(), &cliTok2)
	if cliTok2.RefreshToken == cliTok.RefreshToken || cliTok2.Role != generated.UserRoleViewer || len(cliTok2.Capabilities) != 2 {
		t.Fatalf("unexpected refreshed CLITokenResponse: %+v", cliTok2)
	}

	revRec := h.doJSON(http.MethodDelete, "/api/v1/auth/sessions/"+cliFamilyID, adminToken, nil)
	if revRec.Code != http.StatusOK {
		t.Fatalf("revoke session expected 200, got %d", revRec.Code)
	}
	if afterRev := h.doJSON(http.MethodGet, "/api/v1/queues", cliTok2.AccessToken, nil); afterRev.Code != http.StatusUnauthorized {
		t.Fatalf("revoked CLI JWT expected immediate 401, got %d", afterRev.Code)
	}
}

func runCLIDeviceFlow(h cliAuthTestHarness, adminToken, verifier, challenge string) string {
	t := h.t
	t.Helper()
	devStartRec := h.doJSON(http.MethodPost, "/api/v1/auth/cli/start", "", map[string]any{
		"client_name":    "headless-cli",
		"mode":           "device",
		"code_challenge": challenge,
	})
	if devStartRec.Code != http.StatusCreated {
		t.Fatalf("device start expected 201, got %d body=%s", devStartRec.Code, devStartRec.Body.String())
	}
	var devStart generated.CLIAuthStartResponse
	_ = json.Unmarshal(devStartRec.Body.Bytes(), &devStart)

	poll1 := h.doJSON(http.MethodPost, "/api/v1/auth/cli/poll", "", map[string]string{
		"device_code":   devStart.DeviceCode,
		"code_verifier": verifier,
	})
	if poll1.Code != http.StatusOK {
		t.Fatalf("device poll1 expected 200, got %d", poll1.Code)
	}
	var p1 generated.CLIAuthPollResponse
	_ = json.Unmarshal(poll1.Body.Bytes(), &p1)
	if p1.Status != generated.CLIAuthPollResponseStatusAuthorizationPending {
		t.Fatalf("expected authorization_pending, got %+v", p1)
	}

	devApproveRec := h.doJSON(http.MethodPost, "/api/v1/auth/cli/requests/"+devStart.RequestID+"/approve", adminToken, map[string]any{
		"role": "operator",
	})
	if devApproveRec.Code != http.StatusOK {
		t.Fatalf("device approve expected 200, got %d body=%s", devApproveRec.Code, devApproveRec.Body.String())
	}

	poll2 := h.doJSON(http.MethodPost, "/api/v1/auth/cli/poll", "", map[string]string{
		"device_code":   devStart.DeviceCode,
		"code_verifier": verifier,
	})
	if poll2.Code != http.StatusOK {
		t.Fatalf("device poll2 expected 200, got %d body=%s", poll2.Code, poll2.Body.String())
	}
	var p2 generated.CLIAuthPollResponse
	_ = json.Unmarshal(poll2.Body.Bytes(), &p2)
	if p2.Status != generated.CLIAuthPollResponseStatusApproved || p2.Token == nil || p2.Token.Role != generated.UserRoleOperator {
		t.Fatalf("expected approved device poll token, got %+v", p2)
	}
	return p2.Token.AccessToken
}

func assertNonInteractiveActorsDeniedConsent(h cliAuthTestHarness, adminToken, cliJWT, challenge string) {
	t := h.t
	t.Helper()
	apiTokRec := h.doJSON(http.MethodPost, "/api/v1/auth/tokens", adminToken, map[string]any{
		"name": "ci-admin-token",
		"role": "admin",
	})
	if apiTokRec.Code != http.StatusCreated {
		t.Fatalf("create api token expected 201, got %d body=%s", apiTokRec.Code, apiTokRec.Body.String())
	}
	var apiTokResp generated.CreateAPITokenResponse
	_ = json.Unmarshal(apiTokRec.Body.Bytes(), &apiTokResp)

	pendingRec := h.doJSON(http.MethodPost, "/api/v1/auth/cli/start", "", map[string]any{
		"client_name":    "nested-cli",
		"mode":           "device",
		"code_challenge": challenge,
	})
	if pendingRec.Code != http.StatusCreated {
		t.Fatalf("nested start expected 201, got %d", pendingRec.Code)
	}
	var pendingResp generated.CLIAuthStartResponse
	_ = json.Unmarshal(pendingRec.Body.Bytes(), &pendingResp)

	for _, tc := range []struct {
		name   string
		bearer string
	}{
		{name: "api_token", bearer: apiTokResp.PlainToken},
		{name: "cli_jwt", bearer: cliJWT},
	} {
		appRec := h.doJSON(http.MethodPost, "/api/v1/auth/cli/requests/"+pendingResp.RequestID+"/approve", tc.bearer, map[string]any{"role": "viewer"})
		if appRec.Code != http.StatusForbidden {
			t.Fatalf("%s approve expected 403, got %d body=%s", tc.name, appRec.Code, appRec.Body.String())
		}
		denyRec := h.doJSON(http.MethodPost, "/api/v1/auth/cli/requests/"+pendingResp.RequestID+"/deny", tc.bearer, nil)
		if denyRec.Code != http.StatusForbidden {
			t.Fatalf("%s deny expected 403, got %d body=%s", tc.name, denyRec.Code, denyRec.Body.String())
		}
	}
}
