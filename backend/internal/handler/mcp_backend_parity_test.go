package handler_test

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/handler"
	"github.com/GeWuYou/mergerail/internal/mcpserver"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/railclient"
	"github.com/GeWuYou/mergerail/internal/scheduler"
	"github.com/GeWuYou/mergerail/internal/settings"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
)

func TestMCPBackendParityMethodsInProcess(t *testing.T) {
	actCtx, backend := newMCPBackendParityFixture(t)
	assertMCPBackendPoolsAndReconcile(actCtx, t, backend)
	assertMCPBackendAccessMethods(actCtx, t, backend)
	assertMCPBackendAuditAndSystemMethods(actCtx, t, backend)
}

func newMCPBackendParityFixture(t *testing.T) (context.Context, mcpserver.Backend) {
	t.Helper()
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "mcp-parity.db")
	st, err := sqlite.Open(ctx, dbPath)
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
	settingsMgr, err := settings.NewManager(ctx, st, domain.DefaultSystemSettings())
	if err != nil {
		t.Fatalf("settings manager: %v", err)
	}

	srv := handler.NewServer("test", "http://gitea:3000", "admin-secret", st, pm, eng, nil).
		WithSettingsManager(settingsMgr).
		WithRuntimeInfo(handler.RuntimeInfo{SQLitePath: dbPath})

	adminUser, err := st.EnsureBreakGlassUser(ctx)
	if err != nil {
		t.Fatal(err)
	}
	adminActor := &auth.Actor{
		UserID:       adminUser.ID,
		Username:     adminUser.Username,
		Role:         auth.RoleAdmin,
		Capabilities: auth.CapabilitiesForRole(auth.RoleAdmin),
	}
	return auth.WithActor(ctx, adminActor), handler.NewMCPBackend(srv)
}

func assertMCPBackendPoolsAndReconcile(actCtx context.Context, t *testing.T, backend mcpserver.Backend) {
	t.Helper()
	savedPool, err := backend.UpsertRunnerPool(actCtx, "fast", generated.RunnerPool{
		Name:         "fast",
		MaxActive:    2,
		Enabled:      true,
		RepoPatterns: []string{"acme/*"},
	})
	if err != nil || savedPool.Name != "fast" || savedPool.MaxActive != 2 {
		t.Fatalf("UpsertRunnerPool: %+v err=%v", savedPool, err)
	}
	pools, err := backend.ListRunnerPools(actCtx)
	if err != nil || len(pools.Pools) == 0 {
		t.Fatalf("ListRunnerPools: %+v err=%v", pools, err)
	}
	if res, err := backend.DeleteRunnerPool(actCtx, "fast"); err != nil || !res.Ok {
		t.Fatalf("DeleteRunnerPool: %+v err=%v", res, err)
	}
	if res, err := backend.ReconcileAll(actCtx); err != nil || !res.Ok {
		t.Fatalf("ReconcileAll: %+v err=%v", res, err)
	}
	if topo, err := backend.ListRunners(actCtx); err != nil || topo.ProbeScope == "" {
		t.Fatalf("ListRunners: %+v err=%v", topo, err)
	}
}

func assertMCPBackendAccessMethods(actCtx context.Context, t *testing.T, backend mcpserver.Backend) {
	t.Helper()
	users, err := backend.ListUsers(actCtx)
	if err != nil || len(users.Users) == 0 {
		t.Fatalf("ListUsers: %+v err=%v", users, err)
	}
	if _, err := backend.ListAuthSessions(actCtx); err != nil {
		t.Fatalf("ListAuthSessions: %v", err)
	}
	createdTok, err := backend.CreateAPIToken(actCtx, generated.CreateAPITokenRequest{
		Name: "mcp-parity-tok",
		Role: generated.UserRoleViewer,
	})
	if err != nil || createdTok.PlainToken == "" {
		t.Fatalf("CreateAPIToken: %+v err=%v", createdTok, err)
	}
	toks, err := backend.ListAPITokens(actCtx)
	if err != nil || len(toks.Tokens) == 0 {
		t.Fatalf("ListAPITokens: %+v err=%v", toks, err)
	}
	if res, err := backend.RevokeAPIToken(actCtx, createdTok.Token.ID); err != nil || !res.Ok {
		t.Fatalf("RevokeAPIToken: %+v err=%v", res, err)
	}
	if _, err := backend.ListPasskeys(actCtx); err != nil {
		t.Fatalf("ListPasskeys: %v", err)
	}
}

func assertMCPBackendAuditAndSystemMethods(actCtx context.Context, t *testing.T, backend mcpserver.Backend) {
	t.Helper()
	audits, err := backend.ListSecurityAuditLogs(actCtx, railclient.SecurityAuditQuery{Limit: 10})
	if err != nil || audits.Total == 0 {
		t.Fatalf("ListSecurityAuditLogs: %+v err=%v", audits, err)
	}
	if _, err := backend.ListEvents(actCtx, "", "", 0, 10, 0, ""); err != nil {
		t.Fatalf("ListEvents: %v", err)
	}

	curSettings, err := backend.GetSystemSettings(actCtx)
	if err != nil || curSettings.Version < 1 {
		t.Fatalf("GetSystemSettings: %+v err=%v", curSettings, err)
	}
	lvl := "debug"
	updSettings, err := backend.PatchSystemSettings(actCtx, railclient.SystemSettingsPatch{LogLevel: &lvl})
	if err != nil || updSettings.Settings.LogLevel != generated.SystemLogLevelDebug {
		t.Fatalf("PatchSystemSettings: %+v err=%v", updSettings, err)
	}
	bkp, err := backend.CreateSystemBackup(actCtx)
	if err != nil || bkp.SizeBytes == 0 {
		t.Fatalf("CreateSystemBackup: %+v err=%v", bkp, err)
	}
	if info, err := backend.GetSystemUpdate(actCtx); err != nil || info.CurrentVersion == "" {
		t.Fatalf("GetSystemUpdate: %+v err=%v", info, err)
	}
	if status, err := backend.GetSystemUpdateStatus(actCtx); err != nil || status.State == "" {
		t.Fatalf("GetSystemUpdateStatus: %+v err=%v", status, err)
	}
}
