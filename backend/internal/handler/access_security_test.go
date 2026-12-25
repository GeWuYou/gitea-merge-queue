package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/handler"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/router"
	"github.com/GeWuYou/mergerail/internal/scheduler"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
	"github.com/gin-gonic/gin"
)

func TestNonInteractiveTokenAndPasskeyGuards(t *testing.T) {
	ctx, st, authSvc, r := newAccessSecurityTestEnv(t)
	operatorUser := seedOperatorForSecurityTest(ctx, t, st)

	// Mint an admin API token via break-glass admin_token; it must NOT mint another API token (P0-1).
	adminAPITok := createAPITokenHTTP(t, r, "admin-secret", "ci-admin", "admin", http.StatusCreated)
	createAPITokenHTTP(t, r, adminAPITok.PlainToken, "escalated", "admin", http.StatusForbidden)

	opWebActor := auth.Actor{
		UserID: operatorUser.ID, Username: operatorUser.Username, Role: auth.RoleOperator,
		AuthMethod: "jwt", SessionKind: "web", Capabilities: auth.CapabilitiesForRole(auth.RoleOperator),
	}
	opTokMeta, opPlainTok, err := authSvc.CreateServiceAPIToken(ctx, opWebActor, "op-bot", auth.RoleOperator, nil, 7)
	if err != nil {
		t.Fatalf("create operator api token: %v", err)
	}
	opTargetTokMeta, _, err := authSvc.CreateServiceAPIToken(ctx, opWebActor, "op-other", auth.RoleViewer, nil, 7)
	if err != nil {
		t.Fatalf("create target operator api token: %v", err)
	}
	opPasskey, err := st.CreatePasskey(ctx, domain.PasskeyCredential{
		UserID: operatorUser.ID, Username: operatorUser.Username, Name: "Alice Key",
		CredentialID: "alice-cred-1", PublicKey: []byte{1, 2, 3},
	})
	if err != nil {
		t.Fatalf("create operator passkey: %v", err)
	}

	cliJWT, cliFamilyID := mintTestCLISession(ctx, t, authSvc, opWebActor)
	webPair, err := authSvc.LoginWithAdminToken(ctx, "admin-secret", "Browser", "127.0.0.1")
	if err != nil {
		t.Fatalf("LoginWithAdminToken: %v", err)
	}

	for _, tc := range []struct{ name, token string }{
		{"operator_api_token", opPlainTok},
		{"operator_cli_jwt", cliJWT},
	} {
		t.Run(tc.name, func(t *testing.T) {
			createAPITokenHTTP(t, r, tc.token, "self-mint", "viewer", http.StatusForbidden)
			assertHTTPStatus(t, r, http.MethodDelete, "/api/v1/auth/tokens/"+opTargetTokMeta.ID, tc.token, nil, http.StatusForbidden)
			assertHTTPStatus(t, r, http.MethodDelete, "/api/v1/auth/sessions/"+cliFamilyID, tc.token, nil, http.StatusForbidden)
			assertHTTPStatus(t, r, http.MethodPost, "https://mergerail.example.com/api/v1/auth/passkeys/register/begin", tc.token, nil, http.StatusForbidden)
			assertHTTPStatus(t, r, http.MethodPatch, "/api/v1/auth/passkeys/"+opPasskey.ID, tc.token, map[string]any{"name": "Renamed"}, http.StatusForbidden)
			assertHTTPStatus(t, r, http.MethodDelete, "/api/v1/auth/passkeys/"+opPasskey.ID, tc.token, nil, http.StatusForbidden)
		})
	}

	assertHTTPStatus(t, r, http.MethodPatch, "/api/v1/auth/passkeys/"+opPasskey.ID, webPair.AccessToken, map[string]any{"name": "Admin Renamed"}, http.StatusOK)
	assertHTTPStatus(t, r, http.MethodDelete, "/api/v1/auth/tokens/"+opTokMeta.ID, webPair.AccessToken, nil, http.StatusOK)
	assertHTTPStatus(t, r, http.MethodDelete, "/api/v1/auth/sessions/"+cliFamilyID, webPair.AccessToken, nil, http.StatusOK)
	assertHTTPStatus(t, r, http.MethodDelete, "/api/v1/auth/passkeys/"+opPasskey.ID, webPair.AccessToken, nil, http.StatusOK)
}

func newAccessSecurityTestEnv(t *testing.T) (context.Context, *sqlite.Store, *auth.Service, http.Handler) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "access-guards.db"))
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
	authSvc, err := auth.NewService(ctx, st, auth.Options{AdminToken: "admin-secret", PublicURL: "https://mergerail.example.com"})
	if err != nil {
		t.Fatalf("auth service: %v", err)
	}
	srv := handler.NewServer("test", "http://forge:3000", "admin-secret", st, pm, eng, nil).WithAuthService(authSvc)
	return ctx, st, authSvc, router.New(srv, nil, httpresponse.NewWriter(logger), router.Options{WebEnabled: false})
}

func seedOperatorForSecurityTest(ctx context.Context, t *testing.T, st *sqlite.Store) domain.User {
	t.Helper()
	if _, err := st.EnsureBreakGlassUser(ctx); err != nil {
		t.Fatalf("ensure break-glass user: %v", err)
	}
	u, err := st.UpsertUserByExternal(ctx, domain.User{
		Username: "op-alice", DisplayName: "Alice", Source: "gitea_oauth", ExternalID: "op-1", Role: string(auth.RoleOperator),
	}, string(auth.RoleOperator))
	if err != nil {
		t.Fatalf("upsert operator: %v", err)
	}
	return u
}

func mintTestCLISession(ctx context.Context, t *testing.T, authSvc *auth.Service, approver auth.Actor) (string, string) {
	t.Helper()
	verifier := "cli-guard-verifier-0123456789abcdefghijklmnopqrstuvwxyz"
	startRes, err := authSvc.StartCLIAuth(ctx, auth.CLIAuthStartInput{
		ClientName: "cli-guard-test", Mode: "device",
		CodeChallenge: auth.ComputePKCES256Challenge(verifier), CodeChallengeMethod: "S256",
	}, httptest.NewRequest(http.MethodPost, "https://mergerail.example.com/api/v1/auth/cli/start", nil))
	if err != nil {
		t.Fatalf("StartCLIAuth: %v", err)
	}
	if _, err := authSvc.ApproveCLIAuthRequest(ctx, startRes.RequestID, approver, auth.RoleOperator, nil, 7); err != nil {
		t.Fatalf("ApproveCLIAuthRequest: %v", err)
	}
	pollRes, err := authSvc.PollCLIAuth(ctx, startRes.DeviceCode, verifier, "CLI", "127.0.0.1")
	if err != nil || pollRes.Token == nil {
		t.Fatalf("PollCLIAuth: res=%+v err=%v", pollRes, err)
	}
	return pollRes.Token.AccessToken, pollRes.Token.Actor.SessionFamilyID
}

func createAPITokenHTTP(t *testing.T, r http.Handler, bearer, name, role string, wantStatus int) generated.CreateAPITokenResponse {
	t.Helper()
	rec := doAuthJSON(t, r, http.MethodPost, "/api/v1/auth/tokens", bearer, map[string]any{"name": name, "role": role})
	if rec.Code != wantStatus {
		t.Fatalf("POST /api/v1/auth/tokens (%s) expected %d, got %d body=%s", name, wantStatus, rec.Code, rec.Body.String())
	}
	var out generated.CreateAPITokenResponse
	if wantStatus == http.StatusCreated {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode create token response: %v", err)
		}
	}
	return out
}

func assertHTTPStatus(t *testing.T, r http.Handler, method, target, bearer string, body any, wantStatus int) {
	t.Helper()
	rec := doAuthJSON(t, r, method, target, bearer, body)
	if rec.Code != wantStatus {
		t.Fatalf("%s %s expected %d, got %d body=%s", method, target, wantStatus, rec.Code, rec.Body.String())
	}
}

func doAuthJSON(t *testing.T, r http.Handler, method, target, bearer string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, target, reader)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if req.URL.Scheme == "https" {
		req.Header.Set("Origin", "https://"+req.Host)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}
