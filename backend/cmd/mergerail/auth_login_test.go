package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/railclient"
)

func newLoopbackAuthTestServer(logoutCalled *atomic.Bool) *httptest.Server {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/cli/start":
			handleTestLoopbackStart(w, r, srv.URL)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/cli/exchange":
			handleTestLoopbackExchange(w, r)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/auth/me":
			caps := []string{"dashboard.read", "queues.read"}
			_ = json.NewEncoder(w).Encode(generated.AuthStatusResponse{
				AuthRequired:  true,
				Authenticated: r.Header.Get("Authorization") == "Bearer cli-jwt-1",
				User:          &generated.UserProfile{ID: "0195b4e2-3d9a-7000-8000-000000000001", Username: "alice", DisplayName: "Alice", Source: "gitea_oauth", Role: generated.UserRoleAdmin, CreatedAt: time.Now().UTC()},
				Capabilities:  &caps,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/logout":
			if r.Header.Get("Authorization") == "Bearer cli-jwt-1" {
				logoutCalled.Store(true)
			}
			_ = json.NewEncoder(w).Encode(generated.ActionResult{Ok: true, Message: "logged out"})
		default:
			http.NotFound(w, r)
		}
	}))
	return srv
}

func handleTestLoopbackStart(w http.ResponseWriter, r *http.Request, baseURL string) {
	var req generated.CLIAuthStartRequest
	_ = json.NewDecoder(r.Body).Decode(&req)
	reqID := "req-loopback-1"
	resp := generated.CLIAuthStartResponse{
		RequestID:       reqID,
		UserCode:        "ABCD-2345",
		DeviceCode:      "dev-code-1",
		AuthorizeURL:    baseURL + "/cli/authorize/" + reqID,
		ExpiresIn:       30,
		PollIntervalSec: 1,
	}
	// Simulate browser user approving and hitting loopback callback asynchronously!
	if req.LoopbackURI != nil && *req.LoopbackURI != "" {
		cbBase := *req.LoopbackURI
		go func() {
			time.Sleep(30 * time.Millisecond)
			// First send mismatched state (must return 400 and keep waiting).
			if badResp, err := http.Get(cbBase + "?code=auth-code-1&state=wrong-state"); err == nil {
				_ = badResp.Body.Close()
			}
			q := url.Values{}
			q.Set("code", "auth-code-1")
			q.Set("state", reqID)
			if goodResp, err := http.Get(cbBase + "?" + q.Encode()); err == nil {
				_ = goodResp.Body.Close()
			}
		}()
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(resp)
}

func handleTestLoopbackExchange(w http.ResponseWriter, r *http.Request) {
	var req generated.CLIAuthExchangeRequest
	_ = json.NewDecoder(r.Body).Decode(&req)
	if req.Code != "auth-code-1" || len(req.CodeVerifier) < 43 {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	_ = json.NewEncoder(w).Encode(generated.CLITokenResponse{
		AccessToken:      "cli-jwt-1",
		TokenType:        "Bearer",
		ExpiresIn:        900,
		RefreshToken:     "cli-ref-1",
		RefreshExpiresAt: time.Now().UTC().Add(30 * 24 * time.Hour),
		User:             generated.UserProfile{ID: "0195b4e2-3d9a-7000-8000-000000000001", Username: "alice", DisplayName: "Alice", Source: "gitea_oauth", Role: generated.UserRoleAdmin, CreatedAt: time.Now().UTC()},
		Role:             generated.UserRoleOperator,
		Capabilities:     []string{"dashboard.read", "queues.read"},
	})
}

func TestCLIAuthLoginLoopbackStatusAndLogout(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	t.Setenv("MERGERAIL_URL", "")
	t.Setenv("MERGERAIL_TOKEN", "")

	origOpener := browserOpener
	defer func() { browserOpener = origOpener }()
	browserOpener = func(string) error { return nil }

	var logoutCalled atomic.Bool
	srv := newLoopbackAuthTestServer(&logoutCalled)
	defer srv.Close()

	var stdout, stderr bytes.Buffer
	err := run(context.Background(), []string{
		"auth", "login", "--url", srv.URL, "--name", "test-laptop", "--preset", "operator", "--no-browser",
	}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("auth login loopback failed: %v\nstdout=%s\nstderr=%s", err, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "ABCD-2345") || !strings.Contains(stdout.String(), "browser OAuth2") {
		t.Fatalf("unexpected login output: %s", stdout.String())
	}

	cfg, err := railclient.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.AuthMode != railclient.AuthModeOAuthCLI || cfg.AccessToken != "cli-jwt-1" || cfg.RefreshToken != "cli-ref-1" || cfg.Role != "operator" {
		t.Fatalf("unexpected saved config: %+v", cfg)
	}

	stdout.Reset()
	if err := run(context.Background(), []string{"auth", "status"}, &stdout, &stderr); err != nil {
		t.Fatalf("auth status failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "Auth Mode: oauth_cli") || !strings.Contains(stdout.String(), "role=operator") || !strings.Contains(stdout.String(), "Access Expires:") {
		t.Fatalf("unexpected auth status output:\n%s", stdout.String())
	}

	stdout.Reset()
	if err := run(context.Background(), []string{"auth", "logout"}, &stdout, &stderr); err != nil {
		t.Fatalf("auth logout failed: %v", err)
	}
	if !logoutCalled.Load() {
		t.Fatal("expected auth logout to revoke remote session before deleting local config")
	}
	cfgAfter, err := railclient.LoadConfig()
	if err != nil || cfgAfter.URL != "" || cfgAfter.RefreshToken != "" {
		t.Fatalf("expected config cleared after logout, got %+v err=%v", cfgAfter, err)
	}
}

func TestCLIAuthLoginDeviceMode(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	t.Setenv("MERGERAIL_URL", "")
	t.Setenv("MERGERAIL_TOKEN", "")

	var polls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/cli/start":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(generated.CLIAuthStartResponse{
				RequestID:       "req-device-1",
				UserCode:        "WXYZ-6789",
				DeviceCode:      "dev-code-2",
				AuthorizeURL:    "https://mq.example.com/cli/authorize/req-device-1",
				ExpiresIn:       30,
				PollIntervalSec: 1,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/cli/poll":
			n := polls.Add(1)
			if n == 1 {
				_ = json.NewEncoder(w).Encode(generated.CLIAuthPollResponse{
					Status: generated.CLIAuthPollResponseStatusAuthorizationPending,
				})
				return
			}
			_ = json.NewEncoder(w).Encode(generated.CLIAuthPollResponse{
				Status: generated.CLIAuthPollResponseStatusApproved,
				Token: &generated.CLITokenResponse{
					AccessToken:      "dev-jwt-1",
					TokenType:        "Bearer",
					ExpiresIn:        900,
					RefreshToken:     "dev-ref-1",
					RefreshExpiresAt: time.Now().UTC().Add(30 * 24 * time.Hour),
					User:             generated.UserProfile{ID: "0195b4e2-3d9a-7000-8000-000000000002", Username: "bob", DisplayName: "Bob", Source: "gitea_oauth", Role: generated.UserRoleViewer, CreatedAt: time.Now().UTC()},
					Role:             generated.UserRoleViewer,
					Capabilities:     []string{"dashboard.read"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var stdout, stderr bytes.Buffer
	err := run(context.Background(), []string{
		"auth", "login", "--url", srv.URL, "--device", "--no-browser", "--json",
	}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("device auth login failed: %v\nstdout=%s\nstderr=%s", err, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "WXYZ-6789") {
		t.Fatalf("expected user code prompt on stderr when --json is set, got %q", stderr.String())
	}
	var out map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("expected valid JSON stdout, got %q err=%v", stdout.String(), err)
	}
	if out["auth_mode"] != railclient.AuthModeOAuthCLI {
		t.Fatalf("unexpected JSON output: %+v", out)
	}
}

func TestValidateBrowserURL(t *testing.T) {
	valid := []string{
		"https://mq.example.com/cli/authorize/abc-123",
		"http://127.0.0.1:8090/cli/authorize/abc-123",
		"http://[::1]:8090/cli/authorize/abc-123",
	}
	for _, raw := range valid {
		if got, err := validateBrowserURL(raw); err != nil || got != raw {
			t.Fatalf("validateBrowserURL(%q) = (%q, %v), want (%q, nil)", raw, got, err, raw)
		}
	}

	invalid := []string{
		"",
		"file:///etc/passwd",
		"javascript:alert(1)",
		"ms-msdt:/id",
		"http:///missing-host",
		"https://mq.example.com/ok\r\ncalc.exe",
		"https://mq.example.com/ok\x00bad",
		"https://mq.example.com/ok|calc.exe",
		"https://mq.example.com/ok;whoami",
		`https://mq.example.com/ok"bad`,
	}
	for _, raw := range invalid {
		if got, err := validateBrowserURL(raw); err == nil {
			t.Fatalf("validateBrowserURL(%q) expected error, got %q", raw, got)
		}
	}
}
