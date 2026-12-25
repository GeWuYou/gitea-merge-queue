package handler

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/backupfile"
	"github.com/GeWuYou/mergerail/internal/diagnostics"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
	"github.com/gin-gonic/gin"
)

// GetSystemSettings returns runtime system settings, version, and read-only deployment info.
func (s *Server) GetSystemSettings(ctx context.Context, _ generated.GetSystemSettingsRequestObject) (generated.GetSystemSettingsResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapUsersManage); err != nil {
		return nil, err
	}
	reqCtx := requestContext(ctx)
	if s.settings == nil {
		return nil, fmt.Errorf("system settings manager unavailable")
	}
	rec := s.settings.Get(reqCtx)
	return generated.GetSystemSettings200JSONResponse(s.toSystemSettingsResponse(ctx, rec)), nil
}

// UpdateSystemSettings validates and persists runtime system settings with CAS version checking.
func (s *Server) UpdateSystemSettings(ctx context.Context, request generated.UpdateSystemSettingsRequestObject) (generated.UpdateSystemSettingsResponseObject, error) {
	actor, err := s.authorize(ctx, auth.CapUsersManage)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return generated.UpdateSystemSettings400JSONResponse{
			Code:      "bad_request",
			Message:   "missing request body",
			RequestID: strPtrOrNil(diagnostics.RequestID(ctx)),
		}, nil
	}
	if s.settings == nil {
		return nil, fmt.Errorf("system settings manager unavailable")
	}
	reqCtx := requestContext(ctx)
	clearSecret := request.Body.ClearNotifyWebhookSecret != nil && *request.Body.ClearNotifyWebhookSecret
	current := s.settings.Current()
	next := fromSystemSettingsWriteDTO(request.Body.Settings, current.UpdateCleanupOldArtifacts, current.SecurityAuditRetentionDays)
	secretProvided := strings.TrimSpace(next.NotifyWebhookSecret) != ""

	saved, err := s.settings.Update(reqCtx, request.Body.ExpectedVersion, next, clearSecret)
	if err != nil {
		reqID := strPtrOrNil(diagnostics.RequestID(ctx))
		if isErr(err, domain.ErrVersionConflict) {
			return generated.UpdateSystemSettings409JSONResponse{
				Code:      "version_conflict",
				Message:   "system settings were modified concurrently; refresh and retry",
				RequestID: reqID,
			}, nil
		}
		if isErr(err, domain.ErrInvalidPolicy) {
			httpresponse.RecordRejection(reqCtx, "invalid_settings", err)
			return generated.UpdateSystemSettings400JSONResponse{
				Code:      "invalid_settings",
				Message:   "invalid system settings configuration",
				RequestID: reqID,
			}, nil
		}
		return nil, err
	}

	secretStatus := "unchanged"
	if clearSecret {
		secretStatus = "cleared"
	} else if secretProvided {
		secretStatus = "rotated"
	}
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:   domain.AuditCategorySystem,
		Action:     domain.AuditActionSystemSettingsUpdated,
		TargetType: "system",
		TargetID:   "settings",
		Summary: fmt.Sprintf(
			"Updated system settings to v%d (log_level=%s, webauthn=%v, update_channel=%s, cleanup=%v, notify_secret=%s)",
			saved.Version,
			saved.Settings.LogLevel,
			saved.Settings.WebAuthnEnabled,
			saved.Settings.UpdateChannel,
			saved.Settings.UpdateCleanupOldArtifacts,
			secretStatus,
		),
		SummaryKey: "audit_summary.system_settings_updated",
		SummaryParams: map[string]string{
			"version":       fmt.Sprintf("%d", saved.Version),
			"log_level":     saved.Settings.LogLevel,
			"webauthn":      fmt.Sprintf("%t", saved.Settings.WebAuthnEnabled),
			"channel":       saved.Settings.UpdateChannel,
			"cleanup":       fmt.Sprintf("%t", saved.Settings.UpdateCleanupOldArtifacts),
			"notify_secret": secretStatus,
		},
		MetadataJSON: auth.MarshalAuditMetadata(map[string]any{
			"version":                       saved.Version,
			"log_level":                     saved.Settings.LogLevel,
			"webauthn_enabled":              saved.Settings.WebAuthnEnabled,
			"update_channel":                saved.Settings.UpdateChannel,
			"audit_retention_days":          saved.Settings.AuditRetentionDays,
			"security_audit_retention_days": saved.Settings.SecurityAuditRetentionDays,
			"notify_secret":                 secretStatus,
		}),
	})
	return generated.UpdateSystemSettings200JSONResponse(s.toSystemSettingsResponse(ctx, saved)), nil
}

// ProbeForgeConnection verifies connectivity to the configured Git forge.
func (s *Server) ProbeForgeConnection(ctx context.Context, _ generated.ProbeForgeConnectionRequestObject) (generated.ProbeForgeConnectionResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapUsersManage); err != nil {
		return nil, err
	}
	reqCtx := requestContext(ctx)
	start := time.Now()
	user, err := s.engine.ProbeForge(reqCtx)
	latencyMs := time.Since(start).Milliseconds()
	if err != nil {
		httpresponse.RecordRejection(reqCtx, "forge_probe_failed", err)
		msg := "forge connection probe failed"
		return generated.ProbeForgeConnection200JSONResponse{ //nolint:nilerr // probe endpoint intentionally returns HTTP 200 with ok=false and diagnostic message
			Ok:        false,
			ForgeType: s.forgeType,
			LatencyMs: latencyMs,
			Message:   &msg,
		}, nil
	}
	msg := "connected"
	return generated.ProbeForgeConnection200JSONResponse{
		Ok:        true,
		ForgeType: s.forgeType,
		LatencyMs: latencyMs,
		BotLogin:  strPtrOrNil(user.Login),
		Message:   &msg,
	}, nil
}

const maxManualBackupsToKeep = 10

// CreateSystemBackup creates an on-demand SQLite backup archive.
func (s *Server) CreateSystemBackup(ctx context.Context, _ generated.CreateSystemBackupRequestObject) (generated.CreateSystemBackupResponseObject, error) {
	actor, err := s.authorize(ctx, auth.CapUsersManage)
	if err != nil {
		return nil, err
	}
	reqCtx := requestContext(ctx)
	now := time.Now().UTC()
	backupDir := s.resolveSafeBackupDir()
	filename := fmt.Sprintf("mergerail-backup-%s.db", now.Format("20060102-150405.000"))
	destPath := filepath.Join(backupDir, filename)

	if err := s.store.Backup(reqCtx, destPath); err != nil {
		return nil, err
	}
	backupfile.PruneByPrefix(backupDir, "mergerail-backup-", maxManualBackupsToKeep)
	fi, err := os.Stat(destPath)
	if err != nil {
		return nil, fmt.Errorf("stat backup file: %w", err)
	}
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:   domain.AuditCategorySystem,
		Action:     domain.AuditActionSystemBackupCreated,
		TargetType: "backup",
		TargetID:   filename,
		Summary:    fmt.Sprintf("Created SQLite backup %s (%d bytes)", filename, fi.Size()),
		SummaryKey: "audit_summary.system_backup_created",
		SummaryParams: map[string]string{
			"filename": filename,
			"size":     fmt.Sprintf("%d", fi.Size()),
		},
		MetadataJSON: auth.MarshalAuditMetadata(map[string]any{"filename": filename, "size_bytes": fi.Size()}),
	})
	return generated.CreateSystemBackup200JSONResponse{
		Filename:  filename,
		SizeBytes: fi.Size(),
		CreatedAt: now,
	}, nil
}

// ListSystemBackups lists SQLite backup archives in the managed backups directory with optional integrity checks.
func (s *Server) ListSystemBackups(ctx context.Context, request generated.ListSystemBackupsRequestObject) (generated.ListSystemBackupsResponseObject, error) {
	ctx = requestContext(ctx)
	if _, err := s.authorize(ctx, auth.CapUsersManage); err != nil {
		if isErr(err, domain.ErrForbidden) {
			return generated.ListSystemBackups403JSONResponse(buildErrorResponse(ctx, "forbidden", err.Error())), nil
		}
		return nil, err
	}
	verify := request.Params.Verify != nil && *request.Params.Verify
	backupDir := s.resolveSafeBackupDir()
	items, err := backupfile.ListBackups(backupDir, verify)
	if err != nil {
		return nil, err
	}
	out := make([]generated.SystemBackupItem, 0, len(items))
	for _, b := range items {
		out = append(out, generated.SystemBackupItem{
			Name:        b.Name,
			Kind:        generated.SystemBackupItemKind(b.Kind),
			SizeBytes:   b.SizeBytes,
			ModifiedAt:  b.ModifiedAt,
			AgeSec:      b.AgeSec,
			QuickCheck:  generated.SystemBackupItemQuickCheck(b.QuickCheck),
			CheckDetail: strPtrOrNil(b.CheckDetail),
		})
	}
	return generated.ListSystemBackups200JSONResponse{
		BackupDir: backupDir,
		Backups:   out,
	}, nil
}

// SendTestNotification sends a test webhook notification using current settings.
func (s *Server) SendTestNotification(ctx context.Context, _ generated.SendTestNotificationRequestObject) (generated.SendTestNotificationResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapUsersManage); err != nil {
		return nil, err
	}
	reqCtx := requestContext(ctx)
	if s.notifier == nil {
		return generated.SendTestNotification400JSONResponse{
			Code:      "notifier_unavailable",
			Message:   "notification webhook service is not initialized",
			RequestID: strPtrOrNil(diagnostics.RequestID(ctx)),
		}, nil
	}
	res, err := s.notifier.SendTest(reqCtx)
	if err != nil {
		if isErr(err, domain.ErrInvalidPolicy) {
			httpresponse.RecordRejection(reqCtx, "webhook_not_configured", err)
			return generated.SendTestNotification400JSONResponse{
				Code:      "webhook_not_configured",
				Message:   "notification webhook URL is not configured",
				RequestID: strPtrOrNil(diagnostics.RequestID(ctx)),
			}, nil
		}
		return nil, err
	}
	return generated.SendTestNotification200JSONResponse{
		Ok:         res.OK,
		StatusCode: res.StatusCode,
		LatencyMs:  res.LatencyMs,
		Error:      strPtrOrNil(diagnostics.SafeText(res.Error)),
	}, nil
}

func (s *Server) resolveSafeBackupDir() string {
	p := strings.TrimSpace(s.runtimeInfo.SQLitePath)
	if p == "" || p == ":memory:" || strings.HasPrefix(p, "file:") {
		return filepath.Join(os.TempDir(), "mergerail-backups")
	}
	return filepath.Join(filepath.Dir(p), "backups")
}

func (s *Server) resolvePublicBaseURL(ctx context.Context) string {
	if base := strings.TrimRight(strings.TrimSpace(s.runtimeInfo.PublicURL), "/"); base != "" {
		return base
	}
	if gc, ok := ctx.(*gin.Context); ok && gc != nil && gc.Request != nil && strings.TrimSpace(gc.Request.Host) != "" {
		scheme := "http"
		if auth.IsRequestHTTPS(gc.Request) {
			scheme = "https"
		}
		return scheme + "://" + strings.TrimSpace(gc.Request.Host)
	}
	return ""
}

func (s *Server) resolveAuthMode() generated.SystemSettingsResponseAuthMode {
	if s.authSvc == nil || !s.authSvc.AuthRequired() {
		return generated.SystemSettingsResponseAuthModeDisabled
	}
	oauth := s.authSvc.ForgeOAuthEnabled()
	admin := s.authSvc.AdminTokenEnabled()
	switch {
	case oauth && admin:
		return generated.SystemSettingsResponseAuthModeOauthAndAdminToken
	case oauth:
		return generated.SystemSettingsResponseAuthModeOauth
	default:
		return generated.SystemSettingsResponseAuthModeAdminToken
	}
}

func (s *Server) toSystemSettingsResponse(ctx context.Context, rec domain.SystemSettingsRecord) generated.SystemSettingsResponse {
	baseURL := s.resolvePublicBaseURL(ctx)
	webhookURL := "/webhook"
	oauthCallbackURL := "/api/v1/auth/oauth/forge/callback"
	if baseURL != "" {
		webhookURL = baseURL + "/webhook"
		oauthCallbackURL = baseURL + "/api/v1/auth/oauth/forge/callback"
	}

	forgeURL := s.runtimeInfo.ForgePublicURL
	if strings.TrimSpace(forgeURL) == "" {
		forgeURL = s.rewritePublicURL(s.forgeURL)
	}
	sqlitePath := s.runtimeInfo.SQLitePath
	if strings.TrimSpace(sqlitePath) == "" {
		sqlitePath = ":memory:"
	}
	envRepos := append([]string(nil), s.runtimeInfo.EnvPRStatusRepos...)
	if envRepos == nil {
		envRepos = []string{}
	}

	events := make([]generated.NotifyEventType, 0, len(rec.Settings.NotifyEvents))
	for _, ev := range rec.Settings.NotifyEvents {
		events = append(events, generated.NotifyEventType(ev))
	}

	return generated.SystemSettingsResponse{
		Version:                       rec.Version,
		UpdatedAt:                     rec.UpdatedAt,
		NotifyWebhookSecretConfigured: strings.TrimSpace(rec.Settings.NotifyWebhookSecret) != "",
		ForgeType:                     s.forgeType,
		ForgeURL:                      forgeURL,
		WebhookURL:                    webhookURL,
		OauthCallbackURL:              oauthCallbackURL,
		AuthMode:                      s.resolveAuthMode(),
		SqlitePath:                    sqlitePath,
		EnvPrStatusRepos:              envRepos,
		Settings: generated.SystemSettings{
			AccessTokenTTLMin:          rec.Settings.AccessTokenTTLMin,
			RefreshTokenTTLDays:        rec.Settings.RefreshTokenTTLDays,
			CliRefreshTokenTTLDays:     rec.Settings.CLIRefreshTokenTTLDays,
			DefaultOauthRole:           generated.UserRole(rec.Settings.DefaultOAuthRole),
			WebauthnEnabled:            rec.Settings.WebAuthnEnabled,
			LogLevel:                   generated.SystemLogLevel(rec.Settings.LogLevel),
			WebhookRetentionDays:       rec.Settings.WebhookRetentionDays,
			AuditRetentionDays:         rec.Settings.AuditRetentionDays,
			SecurityAuditRetentionDays: rec.Settings.SecurityAuditRetentionDays,
			UpdateCheckEnabled:         rec.Settings.UpdateCheckEnabled,
			UpdateCleanupOldArtifacts:  rec.Settings.UpdateCleanupOldArtifacts,
			UpdateChannel:              generated.SystemUpdateChannel(rec.Settings.UpdateChannel),
			NotifyWebhookURL:           rec.Settings.NotifyWebhookURL,
			NotifyEvents:               events,
		},
	}
}

func fromSystemSettingsWriteDTO(dto generated.SystemSettingsWrite, currentCleanup bool, currentSecAuditDays int) domain.SystemSettings {
	secret := ""
	if dto.NotifyWebhookSecret != nil {
		secret = *dto.NotifyWebhookSecret
	}
	cleanupOldArtifacts := currentCleanup
	if dto.UpdateCleanupOldArtifacts != nil {
		cleanupOldArtifacts = *dto.UpdateCleanupOldArtifacts
	}
	secAuditDays := currentSecAuditDays
	if secAuditDays < 7 {
		secAuditDays = domain.DefaultSystemSettings().SecurityAuditRetentionDays
	}
	if dto.SecurityAuditRetentionDays != nil {
		secAuditDays = *dto.SecurityAuditRetentionDays
	}
	events := make([]string, 0, len(dto.NotifyEvents))
	for _, ev := range dto.NotifyEvents {
		events = append(events, string(ev))
	}
	return domain.SystemSettings{
		AccessTokenTTLMin:          dto.AccessTokenTTLMin,
		RefreshTokenTTLDays:        dto.RefreshTokenTTLDays,
		CLIRefreshTokenTTLDays:     dto.CliRefreshTokenTTLDays,
		DefaultOAuthRole:           domain.UserRole(dto.DefaultOauthRole),
		WebAuthnEnabled:            dto.WebauthnEnabled,
		LogLevel:                   string(dto.LogLevel),
		WebhookRetentionDays:       dto.WebhookRetentionDays,
		AuditRetentionDays:         dto.AuditRetentionDays,
		SecurityAuditRetentionDays: secAuditDays,
		UpdateCheckEnabled:         dto.UpdateCheckEnabled,
		UpdateCleanupOldArtifacts:  cleanupOldArtifacts,
		UpdateChannel:              string(dto.UpdateChannel),
		NotifyWebhookURL:           dto.NotifyWebhookURL,
		NotifyWebhookSecret:        secret,
		NotifyEvents:               events,
	}
}
