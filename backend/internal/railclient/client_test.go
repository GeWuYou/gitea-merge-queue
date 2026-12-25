package railclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
)

type casPolicyMockState struct {
	putCount     atomic.Int32
	gotAuth      string
	gotRetryPath string
}

func newCASPolicyTestServer(state *casPolicyMockState) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		state.gotAuth = r.Header.Get("Authorization")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/diagnostics/brief":
			_ = json.NewEncoder(w).Encode(generated.DiagnosticBriefResponse{
				Version:   "v0.7.0",
				BotLogin:  "merge-queue-bot",
				ForgeType: "gitea",
				ForgeURL:  "https://forge.example.com",
				Window:    "7d",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/policies/global":
			v := int(state.putCount.Load()) + 1
			_ = json.NewEncoder(w).Encode(generated.GlobalPolicy{
				Version:        v,
				Enabled:        true,
				EnrollmentMode: generated.EnrollmentMode("auto_ready"),
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/policies/global":
			if state.putCount.Add(1) == 1 {
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(generated.ErrorResponse{Code: "version_conflict", Message: "stale version"})
				return
			}
			var body generated.GlobalPolicy
			_ = json.NewDecoder(r.Body).Decode(&body)
			body.Version++
			_ = json.NewEncoder(w).Encode(body)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/repos/acme/app/link":
			_ = json.NewEncoder(w).Encode(generated.LinkRepoResponse{Ok: true, RepoFullName: "acme/app", Managed: true})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/repos/acme/app/link":
			_ = json.NewEncoder(w).Encode(generated.ActionResult{Ok: true, Message: "unlinked"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/queues/acme/app/items/42/retry":
			state.gotRetryPath = r.URL.Path
			_ = json.NewEncoder(w).Encode(generated.ActionResult{Ok: true, Message: "retried"})
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestClientRequestsAndCASPolicyPatch(t *testing.T) {
	state := &casPolicyMockState{}
	srv := newCASPolicyTestServer(state)
	defer srv.Close()

	cli := New(srv.URL, "mrk_test_token_123", srv.Client())
	ctx := context.Background()

	brief, err := cli.DiagnosticBrief(ctx, "7d", "")
	if err != nil {
		t.Fatalf("DiagnosticBrief: %v", err)
	}
	if brief.Version != "v0.7.0" || state.gotAuth != "Bearer mrk_test_token_123" {
		t.Fatalf("unexpected brief=%+v auth=%q", brief, state.gotAuth)
	}

	batchOn := true
	maxSz := 3
	saved, err := cli.PatchGlobalPolicy(ctx, PolicyPatch{BatchEnabled: &batchOn, BatchMaxSize: &maxSz})
	if err != nil {
		t.Fatalf("PatchGlobalPolicy: %v", err)
	}
	if state.putCount.Load() != 2 || saved.BatchEnabled == nil || !*saved.BatchEnabled || saved.BatchMaxSize == nil || *saved.BatchMaxSize != 3 {
		t.Fatalf("expected CAS retry success, putCount=%d saved=%+v", state.putCount.Load(), saved)
	}

	linkRes, err := cli.LinkRepo(ctx, "acme", "app", generated.LinkRepoRequest{})
	if err != nil || !linkRes.Managed {
		t.Fatalf("LinkRepo: %+v err=%v", linkRes, err)
	}
	if _, err := cli.UnlinkRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("UnlinkRepo: %v", err)
	}
	if _, err := cli.RetryPR(ctx, "acme", "app", 42); err != nil || state.gotRetryPath != "/api/v1/queues/acme/app/items/42/retry" {
		t.Fatalf("RetryPR: path=%q err=%v", state.gotRetryPath, err)
	}
}

func TestConfigSaveLoadPermissions(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)

	if err := SaveConfig(Config{URL: "https://mq.example.com/", Token: "mrk_sample"}); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	p := filepath.Join(tmp, "mergerail", "config.json")
	info, err := os.Stat(p)
	if err != nil {
		t.Fatalf("stat config: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions, got %o", info.Mode().Perm())
	}
	cfg, err := LoadConfig()
	if err != nil || cfg.URL != "https://mq.example.com" || cfg.Token != "mrk_sample" {
		t.Fatalf("unexpected loaded config: %+v err=%v", cfg, err)
	}
	if err := DeleteConfig(); err != nil {
		t.Fatalf("DeleteConfig: %v", err)
	}
}

func TestRepoOverrideAndPasskeyClientMethods(t *testing.T) {
	existingTimeout := 40
	existingMerge := "merge"
	var lastPut generated.RepoOverride
	var deletedPasskey bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/policies/repos":
			_ = json.NewEncoder(w).Encode(generated.RepoOverrideListResponse{
				Overrides: []generated.RepoOverride{{
					RepoFullName: "acme/app",
					MergeMethod:  &existingMerge,
					CiTimeoutMin: &existingTimeout,
				}},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/policies/repos/acme/app":
			_ = json.NewDecoder(r.Body).Decode(&lastPut)
			_ = json.NewEncoder(w).Encode(lastPut)
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/policies/repos/acme/app":
			_ = json.NewEncoder(w).Encode(generated.ActionResult{Ok: true, Message: "deleted"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/auth/passkeys":
			_ = json.NewEncoder(w).Encode(generated.PasskeyListResponse{
				Passkeys: []generated.PasskeyView{{ID: "0195b4e2-3d9a-7000-8000-000000000003", Name: "MacBook", Username: "alice", BackupState: true, Transports: []string{"internal"}}},
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/auth/passkeys/0195b4e2-3d9a-7000-8000-000000000003":
			deletedPasskey = true
			_ = json.NewEncoder(w).Encode(generated.ActionResult{Ok: true, Message: "passkey deleted"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cli := New(srv.URL, "mrk_test", srv.Client())
	ctx := context.Background()

	newTimeout := 35
	delBranch := "true"
	saved, err := cli.PatchRepoOverride(ctx, "acme", "app", RepoOverridePatch{
		CITimeoutMin:           &newTimeout,
		DeleteBranchAfterMerge: &delBranch,
	})
	if err != nil {
		t.Fatalf("PatchRepoOverride: %v", err)
	}
	if saved.MergeMethod == nil || *saved.MergeMethod != "merge" || saved.CiTimeoutMin == nil || *saved.CiTimeoutMin != 35 {
		t.Fatalf("expected existing merge_method preserved and ci_timeout_min updated to 35, got %+v", saved)
	}
	if _, err := cli.DeleteRepoOverride(ctx, "acme", "app"); err != nil {
		t.Fatalf("DeleteRepoOverride: %v", err)
	}

	pks, err := cli.ListPasskeys(ctx)
	if err != nil || len(pks.Passkeys) != 1 || pks.Passkeys[0].Name != "MacBook" {
		t.Fatalf("ListPasskeys: %+v err=%v", pks, err)
	}
	if _, err := cli.DeletePasskey(ctx, "0195b4e2-3d9a-7000-8000-000000000003"); err != nil || !deletedPasskey {
		t.Fatalf("DeletePasskey: deleted=%v err=%v", deletedPasskey, err)
	}
}

type concurrentRefreshMock struct {
	mu                sync.Mutex
	activeAccess      string
	activeRefresh     string
	consumedRefreshes map[string]bool
	refreshCalls      atomic.Int32
	replayDetected    atomic.Bool
}

func newConcurrentRefreshTestServer(m *concurrentRefreshMock) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/cli/refresh":
			m.handleRefresh(w, r)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/health":
			m.handleHealth(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
}

func (m *concurrentRefreshMock) handleRefresh(w http.ResponseWriter, r *http.Request) {
	var req generated.CLIRefreshRequest
	_ = json.NewDecoder(r.Body).Decode(&req)
	// Simulate realistic server latency so concurrent goroutines collide on the lock.
	time.Sleep(25 * time.Millisecond)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.consumedRefreshes[req.RefreshToken] || req.RefreshToken != m.activeRefresh {
		m.replayDetected.Store(true)
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(generated.ErrorResponse{
			Code:    "token_reused",
			Message: "replay detected",
		})
		return
	}
	m.refreshCalls.Add(1)
	m.consumedRefreshes[m.activeRefresh] = true
	m.activeAccess = "access-v2"
	m.activeRefresh = "refresh-v2"
	_ = json.NewEncoder(w).Encode(generated.CLITokenResponse{
		AccessToken:      m.activeAccess,
		TokenType:        "Bearer",
		ExpiresIn:        900,
		RefreshToken:     m.activeRefresh,
		RefreshExpiresAt: time.Now().UTC().Add(30 * 24 * time.Hour),
		User:             generated.UserProfile{ID: "0195b4e2-3d9a-7000-8000-000000000001", Username: "alice", DisplayName: "Alice", Source: "gitea_oauth", Role: generated.UserRoleAdmin, CreatedAt: time.Now().UTC()},
		Role:             generated.UserRoleOperator,
		Capabilities:     []string{"dashboard.read", "queues.read"},
	})
}

func (m *concurrentRefreshMock) handleHealth(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	want := "Bearer " + m.activeAccess
	m.mu.Unlock()
	if r.Header.Get("Authorization") != want {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(generated.ErrorResponse{Code: "unauthorized", Message: "expired access token"})
		return
	}
	_ = json.NewEncoder(w).Encode(generated.HealthResponse{Status: "ok", Version: "test"})
}

func TestConcurrentClientRefreshFileLocking(t *testing.T) {
	mock := &concurrentRefreshMock{
		activeAccess:      "access-v1",
		activeRefresh:     "refresh-v1",
		consumedRefreshes: map[string]bool{},
	}
	srv := newConcurrentRefreshTestServer(mock)
	defer srv.Close()

	cfgPath := filepath.Join(t.TempDir(), "mergerail", "config.json")
	initialCfg := Config{
		URL:             srv.URL,
		AuthMode:        AuthModeOAuthCLI,
		AccessToken:     "access-v0-expired",
		AccessExpiresAt: time.Now().UTC().Add(-2 * time.Minute),
		RefreshToken:    "refresh-v1",
		Username:        "alice",
		Role:            "operator",
		Scopes:          []string{"dashboard.read", "queues.read"},
	}
	if err := SaveConfigToPath(cfgPath, initialCfg); err != nil {
		t.Fatalf("SaveConfigToPath: %v", err)
	}

	const workers = 12
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cli := NewWithConfig(initialCfg, cfgPath, srv.Client())
			if _, err := cli.Health(context.Background()); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent request failed: %v", err)
	}
	if mock.replayDetected.Load() {
		t.Fatal("refresh token replay was triggered under concurrent file-locked refresh")
	}
	if got := mock.refreshCalls.Load(); got != 1 {
		t.Fatalf("expected exactly 1 refresh call across %d concurrent clients, got %d", workers, got)
	}

	persisted, err := LoadConfigFromPath(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfigFromPath: %v", err)
	}
	if persisted.AccessToken != "access-v2" || persisted.RefreshToken != "refresh-v2" || persisted.AuthMode != AuthModeOAuthCLI {
		t.Fatalf("unexpected persisted config after rotation: %+v", persisted)
	}
	info, err := os.Stat(cfgPath)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions on config.json, got %v err=%v", info.Mode().Perm(), err)
	}
}

func TestClientReactive401RetryAndStaticTokenOverride(t *testing.T) {
	var refreshed atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/cli/refresh":
			refreshed.Add(1)
			_ = json.NewEncoder(w).Encode(generated.CLITokenResponse{
				AccessToken:      "fresh-jwt",
				TokenType:        "Bearer",
				ExpiresIn:        900,
				RefreshToken:     "fresh-refresh",
				RefreshExpiresAt: time.Now().UTC().Add(24 * time.Hour),
				User:             generated.UserProfile{ID: "0195b4e2-3d9a-7000-8000-000000000001", Username: "alice", DisplayName: "Alice", Source: "gitea_oauth", Role: generated.UserRoleAdmin, CreatedAt: time.Now().UTC()},
				Role:             generated.UserRoleViewer,
				Capabilities:     []string{"dashboard.read"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/auth/me":
			authz := r.Header.Get("Authorization")
			if authz == "Bearer stale-jwt" {
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(generated.ErrorResponse{Code: "unauthorized", Message: "stale"})
				return
			}
			_ = json.NewEncoder(w).Encode(generated.AuthStatusResponse{
				AuthRequired:  true,
				Authenticated: authz == "Bearer fresh-jwt" || authz == "Bearer mrk_env_override",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	cfgPath := filepath.Join(tmp, "mergerail", "config.json")
	cfg := Config{
		URL:             srv.URL,
		AuthMode:        AuthModeOAuthCLI,
		AccessToken:     "stale-jwt",
		AccessExpiresAt: time.Now().UTC().Add(10 * time.Minute), // Not expired locally, triggers reactive 401 retry
		RefreshToken:    "old-refresh",
	}
	if err := SaveConfigToPath(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}

	cli := NewWithConfig(cfg, cfgPath, srv.Client())
	st, err := cli.AuthStatus(context.Background())
	if err != nil || !st.Authenticated || refreshed.Load() != 1 {
		t.Fatalf("expected reactive 401 refresh and retry success, st=%+v refreshed=%d err=%v", st, refreshed.Load(), err)
	}

	// MERGERAIL_TOKEN env var must override oauth_cli config cleanly in static mode.
	t.Setenv("MERGERAIL_TOKEN", "mrk_env_override")
	envCli, err := ResolveClient("", "")
	if err != nil {
		t.Fatalf("ResolveClient with MERGERAIL_TOKEN: %v", err)
	}
	if envCli.AuthMode() != AuthModeStaticToken {
		t.Fatalf("expected static_token mode with MERGERAIL_TOKEN, got %s", envCli.AuthMode())
	}
}

func TestClientRefreshIgnoresDifferentServerDiskConfig(t *testing.T) {
	var usedAuth string
	var refreshUsed string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/cli/refresh":
			var req generated.CLIRefreshRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			refreshUsed = req.RefreshToken
			_ = json.NewEncoder(w).Encode(generated.CLITokenResponse{
				AccessToken:      "server-a-fresh-jwt",
				TokenType:        "Bearer",
				ExpiresIn:        900,
				RefreshToken:     "server-a-refresh-2",
				RefreshExpiresAt: time.Now().UTC().Add(24 * time.Hour),
				User:             generated.UserProfile{ID: "0195b4e2-3d9a-7000-8000-000000000001", Username: "alice", DisplayName: "Alice", Source: "gitea_oauth", Role: generated.UserRoleAdmin, CreatedAt: time.Now().UTC()},
				Role:             generated.UserRoleViewer,
				Capabilities:     []string{"dashboard.read"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/health":
			usedAuth = r.Header.Get("Authorization")
			_ = json.NewEncoder(w).Encode(generated.HealthResponse{Status: "ok", Version: "test"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfgPath := filepath.Join(t.TempDir(), "mergerail", "config.json")
	// Disk config belongs to a DIFFERENT server with fresh tokens.
	otherServerCfg := Config{
		URL:             "https://other.example.com",
		AuthMode:        AuthModeOAuthCLI,
		AccessToken:     "other-server-access-jwt",
		AccessExpiresAt: time.Now().UTC().Add(10 * time.Minute),
		RefreshToken:    "other-server-refresh",
	}
	if err := SaveConfigToPath(cfgPath, otherServerCfg); err != nil {
		t.Fatal(err)
	}

	// Client targeting srv.URL must NOT adopt other.example.com's tokens or clobber config.json!
	cli := NewWithConfig(Config{
		URL:             srv.URL,
		AuthMode:        AuthModeOAuthCLI,
		AccessToken:     "server-a-expired-jwt",
		AccessExpiresAt: time.Now().UTC().Add(-time.Minute),
		RefreshToken:    "server-a-refresh-1",
	}, cfgPath, srv.Client())

	if _, err := cli.Health(context.Background()); err != nil {
		t.Fatalf("Health failed: %v", err)
	}
	if refreshUsed != "server-a-refresh-1" {
		t.Fatalf("expected refresh with server-a-refresh-1, got %q", refreshUsed)
	}
	if usedAuth != "Bearer server-a-fresh-jwt" {
		t.Fatalf("expected Authorization Bearer server-a-fresh-jwt, got %q", usedAuth)
	}
	diskAfter, err := LoadConfigFromPath(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if diskAfter.URL != "https://other.example.com" || diskAfter.AccessToken != "other-server-access-jwt" {
		t.Fatalf("disk config for another server must not be overwritten, got %+v", diskAfter)
	}
}

func TestApplyRepoOverridePatchLanes(t *testing.T) {
	lanes := []generated.QueueLane{
		{Name: "web", Paths: []string{"frontend/**"}},
		{Name: "api", Paths: []string{"backend/**"}},
	}
	cur := generated.RepoOverride{RepoFullName: "acme/mono"}
	next := ApplyRepoOverridePatch(cur, RepoOverridePatch{Lanes: &lanes})
	if next.Lanes == nil || len(*next.Lanes) != 2 || (*next.Lanes)[0].Name != "web" {
		t.Fatalf("expected lanes patched onto RepoOverride, got %+v", next.Lanes)
	}
	// Mutating caller slice must not mutate patched copy.
	lanes[0].Paths[0] = "mutated/**"
	if (*next.Lanes)[0].Paths[0] != "frontend/**" {
		t.Fatalf("expected deep copy of lane paths, got %+v", (*next.Lanes)[0].Paths)
	}
}
