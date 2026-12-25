package mcpserver

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/railclient"
)

func systemToolDefinitions() []toolDefinition {
	return []toolDefinition{
		{
			Name:        "mq_get_settings",
			Description: "Read dynamic instance system settings (token TTLs, retention days, logging, update channel, webhook notifications) and read-only runtime diagnostics (admin only).",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "mq_update_settings",
			Description: "Partially update dynamic instance system settings with automatic optimistic CAS version handling (admin only).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"access_token_ttl_min":          map[string]any{"type": "integer", "minimum": 5},
					"refresh_token_ttl_days":        map[string]any{"type": "integer", "minimum": 1},
					"cli_refresh_token_ttl_days":    map[string]any{"type": "integer", "minimum": 1},
					"default_oauth_role":            map[string]any{"type": "string", "enum": []string{"viewer", "operator", "admin"}},
					"webauthn_enabled":              map[string]any{"type": "boolean"},
					"log_level":                     map[string]any{"type": "string", "enum": []string{"debug", "info", "warn", "error"}},
					"webhook_retention_days":        map[string]any{"type": "integer", "minimum": 1},
					"audit_retention_days":          map[string]any{"type": "integer", "minimum": 1},
					"security_audit_retention_days": map[string]any{"type": "integer", "minimum": 7},
					"update_check_enabled":          map[string]any{"type": "boolean"},
					"update_cleanup_old_artifacts":  map[string]any{"type": "boolean"},
					"update_channel":                map[string]any{"type": "string", "enum": []string{"stable", "prerelease"}},
					"notify_webhook_url":            map[string]any{"type": "string"},
					"notify_webhook_secret":         map[string]any{"type": "string", "description": "Write-only HMAC-SHA256 secret"},
					"clear_notify_webhook_secret":   map[string]any{"type": "boolean"},
					"notify_events": map[string]any{
						"type": "array",
						"items": map[string]any{
							"type": "string",
							"enum": []string{"pr_ejected", "batch_fallback", "webhook_signature_error", "update_available", "runner_offline"},
						},
					},
					"dry_run": map[string]any{"type": "boolean", "description": "When true, preview before/after/changes without mutating system settings"},
				},
			},
		},
		{
			Name:        "mq_probe_forge",
			Description: "Probe configured Forge API connectivity, bot identity, and latency (admin only).",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "mq_backup_database",
			Description: "Create a timestamped WAL-consistent SQLite backup in the managed backups directory (admin only).",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "mq_test_notify",
			Description: "Send a live test notification using saved webhook notification settings (admin only).",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "mq_get_server_update",
			Description: "Get current server build metadata, latest upstream release info, and self-update availability/status.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "mq_check_server_update",
			Description: "Trigger an immediate upstream release check on the server (subject to short cooldown).",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "mq_apply_server_update",
			Description: "Back up SQLite and trigger a verified server self-update via the configured executor.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"target_version":        map[string]any{"type": "string", "description": "Optional verified release tag (defaults to latest verified)"},
					"force_when_busy":       map[string]any{"type": "boolean", "description": "Proceed even if merge queues have active heads"},
					"cleanup_old_artifacts": map[string]any{"type": "boolean", "description": "Override cleanup of old container/image artifacts"},
				},
			},
		},
		{
			Name:        "mq_get_server_update_status",
			Description: "Read the latest persisted server self-update operation progress and outcome.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
	}
}

func (s *Server) callSystemTool(ctx context.Context, name string, rawArgs json.RawMessage) (any, bool, error) {
	switch name {
	case "mq_get_settings":
		res, err := s.client.GetSystemSettings(ctx)
		return res, true, err
	case "mq_update_settings":
		var a struct {
			AccessTokenTTLMin          *int      `json:"access_token_ttl_min"`
			RefreshTokenTTLDays        *int      `json:"refresh_token_ttl_days"`
			CLIRefreshTokenTTLDays     *int      `json:"cli_refresh_token_ttl_days"`
			DefaultOAuthRole           *string   `json:"default_oauth_role"`
			WebAuthnEnabled            *bool     `json:"webauthn_enabled"`
			LogLevel                   *string   `json:"log_level"`
			WebhookRetentionDays       *int      `json:"webhook_retention_days"`
			AuditRetentionDays         *int      `json:"audit_retention_days"`
			SecurityAuditRetentionDays *int      `json:"security_audit_retention_days"`
			UpdateCheckEnabled         *bool     `json:"update_check_enabled"`
			UpdateCleanupOldArtifacts  *bool     `json:"update_cleanup_old_artifacts"`
			UpdateChannel              *string   `json:"update_channel"`
			NotifyWebhookURL           *string   `json:"notify_webhook_url"`
			NotifyWebhookSecret        *string   `json:"notify_webhook_secret"`
			ClearNotifyWebhookSecret   *bool     `json:"clear_notify_webhook_secret"`
			NotifyEvents               *[]string `json:"notify_events"`
			DryRun                     *bool     `json:"dry_run"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return nil, true, err
		}
		patch := railclient.SystemSettingsPatch{
			AccessTokenTTLMin:          a.AccessTokenTTLMin,
			RefreshTokenTTLDays:        a.RefreshTokenTTLDays,
			CLIRefreshTokenTTLDays:     a.CLIRefreshTokenTTLDays,
			DefaultOAuthRole:           a.DefaultOAuthRole,
			WebAuthnEnabled:            a.WebAuthnEnabled,
			LogLevel:                   a.LogLevel,
			WebhookRetentionDays:       a.WebhookRetentionDays,
			AuditRetentionDays:         a.AuditRetentionDays,
			SecurityAuditRetentionDays: a.SecurityAuditRetentionDays,
			UpdateCheckEnabled:         a.UpdateCheckEnabled,
			UpdateCleanupOldArtifacts:  a.UpdateCleanupOldArtifacts,
			UpdateChannel:              a.UpdateChannel,
			NotifyWebhookURL:           a.NotifyWebhookURL,
			NotifyWebhookSecret:        a.NotifyWebhookSecret,
			ClearNotifyWebhookSecret:   a.ClearNotifyWebhookSecret,
			NotifyEvents:               a.NotifyEvents,
		}
		if a.DryRun != nil && *a.DryRun {
			res, err := s.dryRunUpdateSettings(ctx, patch)
			return res, true, err
		}
		res, err := s.client.PatchSystemSettings(ctx, patch)
		return res, true, err
	case "mq_probe_forge":
		res, err := s.client.ProbeForgeConnection(ctx)
		return res, true, err
	case "mq_backup_database":
		res, err := s.client.CreateSystemBackup(ctx)
		return res, true, err
	case "mq_test_notify":
		res, err := s.client.SendTestNotification(ctx)
		return res, true, err
	case "mq_get_server_update":
		res, err := s.client.GetSystemUpdate(ctx)
		return res, true, err
	case "mq_check_server_update":
		res, err := s.client.CheckSystemUpdate(ctx)
		return res, true, err
	case "mq_apply_server_update":
		var a struct {
			TargetVersion       *string `json:"target_version"`
			ForceWhenBusy       *bool   `json:"force_when_busy"`
			CleanupOldArtifacts *bool   `json:"cleanup_old_artifacts"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return nil, true, err
		}
		req := generated.ApplyUpdateRequest{
			ForceWhenBusy:       a.ForceWhenBusy,
			CleanupOldArtifacts: a.CleanupOldArtifacts,
		}
		if a.TargetVersion != nil && strings.TrimSpace(*a.TargetVersion) != "" {
			v := strings.TrimSpace(*a.TargetVersion)
			req.TargetVersion = &v
		}
		res, err := s.client.ApplySystemUpdate(ctx, req)
		return res, true, err
	case "mq_get_server_update_status":
		res, err := s.client.GetSystemUpdateStatus(ctx)
		return res, true, err
	default:
		return nil, false, nil
	}
}
