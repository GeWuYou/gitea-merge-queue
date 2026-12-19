package settings_test

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/diagnostics"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/settings"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
)

func TestManagerSecretPreservationClearAndSubscribers(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "mgr.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = st.Close() }()

	mgr, err := settings.NewManager(ctx, st, domain.DefaultSystemSettings())
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}

	var observedLevel string
	mgr.OnChange(func(s domain.SystemSettings) {
		observedLevel = s.LogLevel
		diagnostics.SetLevel(s.LogLevel)
	})

	rec := mgr.Get(ctx)
	if rec.Version != 1 {
		t.Fatalf("expected initial version 1, got %d", rec.Version)
	}

	// Mutating caller copy does not affect manager state.
	rec.Settings.NotifyEvents = append(rec.Settings.NotifyEvents, "tampered")
	if len(mgr.Current().NotifyEvents) == len(rec.Settings.NotifyEvents) {
		t.Fatal("manager returned non-defensive copy")
	}

	// Save with initial webhook secret.
	next := mgr.Current()
	next.LogLevel = "debug"
	next.NotifyWebhookURL = "https://hooks.example.invalid/mr"
	next.NotifyWebhookSecret = "test-hmac-key"
	saved, err := mgr.Update(ctx, 1, next, false)
	if err != nil {
		t.Fatalf("update v1->v2: %v", err)
	}
	if saved.Version != 2 || saved.Settings.NotifyWebhookSecret != "test-hmac-key" {
		t.Fatalf("unexpected v2: %+v", saved)
	}
	if observedLevel != "debug" || diagnostics.CurrentLevel() != "debug" {
		t.Fatalf("expected live log level debug, got observed=%q current=%q", observedLevel, diagnostics.CurrentLevel())
	}

	// Update with empty secret and clearSecret=false preserves existing secret.
	next2 := saved.Settings
	next2.NotifyWebhookSecret = ""
	next2.LogLevel = "warn"
	saved2, err := mgr.Update(ctx, 2, next2, false)
	if err != nil {
		t.Fatalf("update v2->v3: %v", err)
	}
	if saved2.Settings.NotifyWebhookSecret != "test-hmac-key" {
		t.Fatalf("expected existing secret preserved, got %q", saved2.Settings.NotifyWebhookSecret)
	}
	if diagnostics.CurrentLevel() != "warn" {
		t.Fatalf("expected live log level warn, got %q", diagnostics.CurrentLevel())
	}

	// Update with clearSecret=true removes secret.
	next3 := saved2.Settings
	next3.NotifyWebhookSecret = ""
	saved3, err := mgr.Update(ctx, 3, next3, true)
	if err != nil {
		t.Fatalf("update v3->v4: %v", err)
	}
	if saved3.Settings.NotifyWebhookSecret != "" {
		t.Fatalf("expected secret cleared, got %q", saved3.Settings.NotifyWebhookSecret)
	}

	// Stale version fails with ErrVersionConflict.
	if _, err := mgr.Update(ctx, 2, next3, false); !errors.Is(err, domain.ErrVersionConflict) {
		t.Fatalf("expected ErrVersionConflict, got %v", err)
	}

	// Verify isolated dynamic logger respects live slog.LevelVar changes.
	var buf bytes.Buffer
	dynLogger, lv := diagnostics.NewDynamicLogger(&buf, "error")
	dynLogger.Info("suppressed-info")
	if strings.Contains(buf.String(), "suppressed-info") {
		t.Fatal("info message should be suppressed at error level")
	}
	lvl, ok := diagnostics.ParseLevel("debug")
	if !ok {
		t.Fatal("ParseLevel(debug) failed")
	}
	lv.Set(lvl)
	dynLogger.Debug("visible-debug")
	if !strings.Contains(buf.String(), "visible-debug") {
		t.Fatal("debug message should be emitted after live level switch")
	}
}

func TestAuthServiceReadsDynamicSettingsLive(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "auth-dyn.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = st.Close() }()

	mgr, err := settings.NewManager(ctx, st, domain.DefaultSystemSettings())
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}

	webAuthn := true
	authSvc, err := auth.NewService(ctx, st, auth.Options{
		AdminToken:      "test-admin-key",
		ForgeURL:        "http://forge.example.invalid",
		WebAuthnEnabled: &webAuthn,
		AccessTokenTTL:  15 * time.Minute,
		RefreshTokenTTL: 7 * 24 * time.Hour,
	})
	if err != nil {
		t.Fatalf("new auth service: %v", err)
	}
	authSvc.WithSettingsProvider(mgr)

	// Default dynamic settings: 15m access, 14d refresh, webauthn=true.
	pair1, err := authSvc.LoginWithAdminToken(ctx, "test-admin-key", "test-agent", "127.0.0.1")
	if err != nil {
		t.Fatalf("login 1: %v", err)
	}
	if pair1.ExpiresInSec != 15*60 {
		t.Fatalf("expected 900s access TTL, got %d", pair1.ExpiresInSec)
	}
	if authSvc.RefreshTTLSeconds() != 14*86400 {
		t.Fatalf("expected 14d refresh TTL, got %d", authSvc.RefreshTTLSeconds())
	}
	if !authSvc.PasskeyEnabled() {
		t.Fatal("expected passkey enabled initially")
	}

	// Update settings live -> auth service picks up new TTLs and disabled WebAuthn immediately.
	next := mgr.Current()
	next.AccessTokenTTLMin = 45
	next.RefreshTokenTTLDays = 21
	next.CLIRefreshTokenTTLDays = 60
	next.DefaultOAuthRole = domain.UserRoleOperator
	next.WebAuthnEnabled = false
	if _, err := mgr.Update(ctx, 1, next, false); err != nil {
		t.Fatalf("update settings: %v", err)
	}

	pair2, err := authSvc.LoginWithAdminToken(ctx, "test-admin-key", "test-agent", "127.0.0.1")
	if err != nil {
		t.Fatalf("login 2: %v", err)
	}
	if pair2.ExpiresInSec != 45*60 {
		t.Fatalf("expected 2700s live access TTL, got %d", pair2.ExpiresInSec)
	}
	if authSvc.RefreshTTLSeconds() != 21*86400 {
		t.Fatalf("expected 21d live refresh TTL, got %d", authSvc.RefreshTTLSeconds())
	}
	if authSvc.PasskeyEnabled() {
		t.Fatal("expected passkey disabled after live settings update")
	}
}
