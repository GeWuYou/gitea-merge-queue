package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/handler"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
	"github.com/GeWuYou/mergerail/internal/notify"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/router"
	"github.com/GeWuYou/mergerail/internal/scheduler"
	"github.com/GeWuYou/mergerail/internal/settings"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
	"github.com/gin-gonic/gin"
)

func TestSystemSettingsEndpointsRBACCASSecretRedactionAndActions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "mergerail.db")
	st, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = st.Close() }()

	fc := stubForge{}
	pm, err := policy.NewManager(ctx, st, fc, nil)
	if err != nil {
		t.Fatalf("new policy manager: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := scheduler.NewEngine(st, fc, pm, nil, logger)

	settingsMgr, err := settings.NewManager(ctx, st, domain.DefaultSystemSettings())
	if err != nil {
		t.Fatalf("new settings manager: %v", err)
	}

	var gotSig string
	hookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotSig = r.Header.Get(notify.SignatureHeader)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer hookSrv.Close()

	notifier := notify.NewWebhookNotifier(logger, hookSrv.Client())
	notifier.ApplySettings(settingsMgr.Current())
	settingsMgr.OnChange(notifier.ApplySettings)

	srv := handler.NewServer("v0.9.0", "https://forge.example.invalid", "admin-token-val", st, pm, eng, nil).
		WithSettingsManager(settingsMgr).
		WithNotifier(notifier).
		WithRuntimeInfo(handler.RuntimeInfo{
			PublicURL:        "https://mr.example.invalid",
			ForgeURL:         "https://forge.example.invalid",
			ForgePublicURL:   "https://forge.example.invalid",
			SQLitePath:       dbPath,
			EnvPRStatusRepos: []string{"acme/app"},
		})
	r := router.New(srv, nil, httpresponse.NewWriter(logger), router.Options{WebEnabled: false})

	// Create viewer and operator API tokens to verify strict 403 RBAC enforcement.
	adminUser, err := st.EnsureBreakGlassUser(ctx)
	if err != nil {
		t.Fatal(err)
	}
	adminActor := auth.Actor{
		UserID:       adminUser.ID,
		Username:     adminUser.Username,
		Role:         auth.RoleAdmin,
		Capabilities: auth.CapabilitiesForRole(auth.RoleAdmin),
	}
	_, viewerToken, err := srv.AuthService().CreateServiceAPIToken(ctx, adminActor, "viewer-tok", auth.RoleViewer, nil, 7)
	if err != nil {
		t.Fatal(err)
	}
	_, operatorToken, err := srv.AuthService().CreateServiceAPIToken(ctx, adminActor, "op-tok", auth.RoleOperator, nil, 7)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name   string
		method string
		path   string
		token  string
	}{
		{"viewer GET settings", http.MethodGet, "/api/v1/system/settings", viewerToken},
		{"operator GET settings", http.MethodGet, "/api/v1/system/settings", operatorToken},
		{"operator PUT settings", http.MethodPut, "/api/v1/system/settings", operatorToken},
		{"operator probe forge", http.MethodPost, "/api/v1/system/settings/probe-forge", operatorToken},
		{"operator backup", http.MethodPost, "/api/v1/system/settings/backup", operatorToken},
		{"operator test notify", http.MethodPost, "/api/v1/system/settings/notify/test", operatorToken},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer "+tc.token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s: expected 403, got %d body=%s", tc.name, rec.Code, rec.Body.String())
		}
	}

	// Admin GET returns version 1 and diagnostics.
	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/system/settings", nil)
	getReq.Header.Set("Authorization", "Bearer admin-token-val")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, getReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin GET expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var got generated.SystemSettingsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode GET settings: %v", err)
	}
	if got.Version != 1 || got.NotifyWebhookSecretConfigured || got.WebhookURL != "https://mr.example.invalid/webhook" || !got.Settings.UpdateCleanupOldArtifacts {
		t.Fatalf("unexpected GET settings response: %+v", got)
	}

	// Notify test returns 400 before URL is configured.
	testNotifyReq := httptest.NewRequest(http.MethodPost, "/api/v1/system/settings/notify/test", nil)
	testNotifyReq.Header.Set("Authorization", "Bearer admin-token-val")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, testNotifyReq)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("notify test without URL expected 400, got %d", rec.Code)
	}

	// Admin PUT updates settings with secret -> secret is NEVER echoed in response or audit log.
	secretVal := "test-hmac-key"
	updBody := generated.SystemSettingsUpdateRequest{
		ExpectedVersion: 1,
		Settings: generated.SystemSettingsWrite{
			AccessTokenTTLMin:      30,
			RefreshTokenTTLDays:    20,
			CliRefreshTokenTTLDays: 45,
			DefaultOauthRole:       generated.UserRoleOperator,
			WebauthnEnabled:        true,
			LogLevel:               generated.SystemLogLevelDebug,
			WebhookRetentionDays:   14,
			AuditRetentionDays:     120,
			UpdateCheckEnabled:     true,
			UpdateChannel:          generated.SystemUpdateChannelPrerelease,
			NotifyWebhookURL:       hookSrv.URL,
			NotifyWebhookSecret:    &secretVal,
			NotifyEvents:           []generated.NotifyEventType{generated.PrEjected},
		},
	}
	rawPut, _ := json.Marshal(updBody)
	putReq := httptest.NewRequest(http.MethodPut, "/api/v1/system/settings", bytes.NewReader(rawPut))
	putReq.Header.Set("Authorization", "Bearer admin-token-val")
	putReq.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, putReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin PUT expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), secretVal) {
		t.Fatal("PUT response must never echo notify_webhook_secret")
	}
	var updated generated.SystemSettingsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if updated.Version != 2 || !updated.NotifyWebhookSecretConfigured || !updated.Settings.UpdateCleanupOldArtifacts {
		t.Fatalf("expected version 2, secret configured, and default cleanup=true preserved, got %+v", updated)
	}

	// Explicit PUT with update_cleanup_old_artifacts=false persists and appears in audit log.
	cleanupFalse := false
	updBody2 := updBody
	updBody2.ExpectedVersion = 2
	updBody2.Settings.NotifyWebhookSecret = nil
	updBody2.Settings.UpdateCleanupOldArtifacts = &cleanupFalse
	rawPut2, _ := json.Marshal(updBody2)
	putReq2 := httptest.NewRequest(http.MethodPut, "/api/v1/system/settings", bytes.NewReader(rawPut2))
	putReq2.Header.Set("Authorization", "Bearer admin-token-val")
	putReq2.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, putReq2)
	if rec.Code != http.StatusOK {
		t.Fatalf("second admin PUT expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var updated2 generated.SystemSettingsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &updated2); err != nil {
		t.Fatal(err)
	}
	if updated2.Version != 3 || updated2.Settings.UpdateCleanupOldArtifacts {
		t.Fatalf("expected version 3 with update_cleanup_old_artifacts=false, got %+v", updated2)
	}

	// Re-GET must also never contain the secret.
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, getReq)
	if strings.Contains(rec.Body.String(), secretVal) {
		t.Fatal("GET response must never echo notify_webhook_secret")
	}

	// Stale PUT returns 409 Conflict.
	staleReq := httptest.NewRequest(http.MethodPut, "/api/v1/system/settings", bytes.NewReader(rawPut))
	staleReq.Header.Set("Authorization", "Bearer admin-token-val")
	staleReq.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, staleReq)
	if rec.Code != http.StatusConflict {
		t.Fatalf("stale PUT expected 409, got %d body=%s", rec.Code, rec.Body.String())
	}

	// Security audit records logged without secret and include cleanup state.
	audits, _, err := st.ListSecurityAudits(ctx, domain.SecurityAuditFilter{Action: string(domain.AuditActionSystemSettingsUpdated), Limit: 5})
	if err != nil || len(audits) != 2 {
		t.Fatalf("expected 2 system.settings_updated security audits, got %d err=%v", len(audits), err)
	}
	for _, rec := range audits {
		if strings.Contains(rec.Summary, secretVal) || strings.Contains(rec.MetadataJSON, secretVal) {
			t.Fatal("security audit leaked notify_webhook_secret")
		}
	}
	if !strings.Contains(audits[0].Summary, "cleanup=false") {
		t.Fatalf("expected latest security audit to log cleanup=false, got %q", audits[0].Summary)
	}

	// SendTestNotification succeeds and includes HMAC signature.
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, testNotifyReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("notify test expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var testRes generated.NotifyTestResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &testRes); err != nil {
		t.Fatal(err)
	}
	if !testRes.Ok || testRes.StatusCode != http.StatusAccepted || !strings.HasPrefix(gotSig, "sha256=") {
		t.Fatalf("unexpected notify test result: %+v sig=%q", testRes, gotSig)
	}

	// ProbeForgeConnection returns 200 with bot_login.
	probeReq := httptest.NewRequest(http.MethodPost, "/api/v1/system/settings/probe-forge", nil)
	probeReq.Header.Set("Authorization", "Bearer admin-token-val")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, probeReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("probe forge expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var probeRes generated.ForgeProbeResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &probeRes); err != nil {
		t.Fatal(err)
	}
	if !probeRes.Ok || probeRes.BotLogin == nil || *probeRes.BotLogin != "merge-queue-bot" {
		t.Fatalf("unexpected probe response: %+v", probeRes)
	}

	// CreateSystemBackup creates file in <sqlite_dir>/backups/ and emits audit event.
	backupReq := httptest.NewRequest(http.MethodPost, "/api/v1/system/settings/backup", nil)
	backupReq.Header.Set("Authorization", "Bearer admin-token-val")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, backupReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("backup expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var backupRes generated.SystemBackupResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &backupRes); err != nil {
		t.Fatal(err)
	}
	expectedPath := filepath.Join(tmpDir, "backups", backupRes.Filename)
	if fi, err := os.Stat(expectedPath); err != nil || fi.Size() != backupRes.SizeBytes || backupRes.SizeBytes <= 0 {
		t.Fatalf("expected backup file at %s, err=%v res=%+v", expectedPath, err, backupRes)
	}
	backupAudits, _, err := st.ListSecurityAudits(ctx, domain.SecurityAuditFilter{Action: string(domain.AuditActionSystemBackupCreated), Limit: 5})
	if err != nil || len(backupAudits) != 1 {
		t.Fatalf("expected 1 system.backup_created security audit, got %d err=%v", len(backupAudits), err)
	}
}
