package domain

import (
	"fmt"
	"net/url"
	"strings"
	"time"
)

// UserRole represents one of MergeRail's built-in RBAC roles.
type UserRole string

const (
	UserRoleViewer   UserRole = "viewer"
	UserRoleOperator UserRole = "operator"
	UserRoleAdmin    UserRole = "admin"
)

// Supported outbound webhook notification event names.
const (
	NotifyEventPREjected             = "pr_ejected"
	NotifyEventBatchFallback         = "batch_fallback"
	NotifyEventWebhookSignatureError = "webhook_signature_error"
	NotifyEventUpdateAvailable       = "update_available"
)

// SystemSettings holds instance-wide dynamic runtime settings persisted in SQLite.
type SystemSettings struct {
	// Security & Session defaults
	AccessTokenTTLMin      int      `json:"access_token_ttl_min"`
	RefreshTokenTTLDays    int      `json:"refresh_token_ttl_days"`
	CLIRefreshTokenTTLDays int      `json:"cli_refresh_token_ttl_days"`
	DefaultOAuthRole       UserRole `json:"default_oauth_role"`
	WebAuthnEnabled        bool     `json:"webauthn_enabled"`

	// Maintenance & Logging
	LogLevel                   string `json:"log_level"`
	WebhookRetentionDays       int    `json:"webhook_retention_days"`
	AuditRetentionDays         int    `json:"audit_retention_days"`
	SecurityAuditRetentionDays int    `json:"security_audit_retention_days"`

	// Updates & Notifications
	UpdateCheckEnabled        bool     `json:"update_check_enabled"`
	UpdateChannel             string   `json:"update_channel"`
	UpdateCleanupOldArtifacts bool     `json:"update_cleanup_old_artifacts"`
	NotifyWebhookURL          string   `json:"notify_webhook_url"`
	NotifyWebhookSecret       string   `json:"notify_webhook_secret,omitempty"`
	NotifyEvents              []string `json:"notify_events"`
}

// SystemSettingsRecord wraps SystemSettings with its CAS version and last update timestamp.
type SystemSettingsRecord struct {
	Version   int            `json:"version"`
	Settings  SystemSettings `json:"settings"`
	UpdatedAt time.Time      `json:"updated_at"`
}

// DefaultSystemSettings returns safe instance-wide defaults.
func DefaultSystemSettings() SystemSettings {
	return SystemSettings{
		AccessTokenTTLMin:      15,
		RefreshTokenTTLDays:    14,
		CLIRefreshTokenTTLDays: 30,
		DefaultOAuthRole:       UserRoleViewer,
		WebAuthnEnabled:        true,
		LogLevel:                   "info",
		WebhookRetentionDays:       30,
		AuditRetentionDays:         90,
		SecurityAuditRetentionDays: 365,
		UpdateCheckEnabled:        true,
		UpdateChannel:             "stable",
		UpdateCleanupOldArtifacts: true,
		NotifyWebhookURL:          "",
		NotifyWebhookSecret:    "",
		NotifyEvents: []string{
			NotifyEventPREjected,
			NotifyEventBatchFallback,
			NotifyEventWebhookSignatureError,
			NotifyEventUpdateAvailable,
		},
	}
}

// Clone returns a deep copy of SystemSettings so callers cannot mutate shared state.
func (s SystemSettings) Clone() SystemSettings {
	cp := s
	if s.NotifyEvents != nil {
		cp.NotifyEvents = append([]string(nil), s.NotifyEvents...)
	} else {
		cp.NotifyEvents = []string{}
	}
	return cp
}

// Clone returns a deep copy of SystemSettingsRecord.
func (r SystemSettingsRecord) Clone() SystemSettingsRecord {
	cp := r
	cp.Settings = r.Settings.Clone()
	return cp
}

// Normalized returns a copy with trimmed strings, normalized casing, and deduplicated events.
func (s SystemSettings) Normalized() SystemSettings {
	out := s.Clone()
	out.DefaultOAuthRole = UserRole(strings.ToLower(strings.TrimSpace(string(out.DefaultOAuthRole))))
	out.LogLevel = strings.ToLower(strings.TrimSpace(out.LogLevel))
	out.UpdateChannel = strings.ToLower(strings.TrimSpace(out.UpdateChannel))
	out.NotifyWebhookURL = strings.TrimSpace(out.NotifyWebhookURL)
	out.NotifyWebhookSecret = strings.TrimSpace(out.NotifyWebhookSecret)

	seen := make(map[string]struct{}, len(out.NotifyEvents))
	cleaned := make([]string, 0, len(out.NotifyEvents))
	for _, ev := range out.NotifyEvents {
		norm := strings.ToLower(strings.TrimSpace(ev))
		if norm == "" {
			continue
		}
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		cleaned = append(cleaned, norm)
	}
	out.NotifyEvents = cleaned
	return out
}

// Validate enforces strict bounds and invariants on SystemSettings.
func (s SystemSettings) Validate() error {
	norm := s.Normalized()
	if norm.AccessTokenTTLMin < 5 || norm.AccessTokenTTLMin > 120 {
		return fmt.Errorf("%w: access_token_ttl_min must be in 5..120", ErrInvalidPolicy)
	}
	if norm.RefreshTokenTTLDays < 1 || norm.RefreshTokenTTLDays > 365 {
		return fmt.Errorf("%w: refresh_token_ttl_days must be in 1..365", ErrInvalidPolicy)
	}
	if norm.CLIRefreshTokenTTLDays < 1 || norm.CLIRefreshTokenTTLDays > 365 {
		return fmt.Errorf("%w: cli_refresh_token_ttl_days must be in 1..365", ErrInvalidPolicy)
	}
	switch norm.DefaultOAuthRole {
	case UserRoleViewer, UserRoleOperator, UserRoleAdmin:
	default:
		return fmt.Errorf("%w: invalid default_oauth_role %q", ErrInvalidPolicy, s.DefaultOAuthRole)
	}
	switch norm.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("%w: invalid log_level %q", ErrInvalidPolicy, s.LogLevel)
	}
	if norm.WebhookRetentionDays < 1 || norm.WebhookRetentionDays > 365 {
		return fmt.Errorf("%w: webhook_retention_days must be in 1..365", ErrInvalidPolicy)
	}
	if norm.AuditRetentionDays < 7 || norm.AuditRetentionDays > 3650 {
		return fmt.Errorf("%w: audit_retention_days must be in 7..3650", ErrInvalidPolicy)
	}
	if norm.SecurityAuditRetentionDays < 7 || norm.SecurityAuditRetentionDays > 3650 {
		return fmt.Errorf("%w: security_audit_retention_days must be in 7..3650", ErrInvalidPolicy)
	}
	switch norm.UpdateChannel {
	case "stable", "prerelease":
	default:
		return fmt.Errorf("%w: invalid update_channel %q", ErrInvalidPolicy, s.UpdateChannel)
	}
	if norm.NotifyWebhookURL != "" {
		if strings.ContainsAny(norm.NotifyWebhookURL, " \t\r\n") {
			return fmt.Errorf("%w: notify_webhook_url must not contain whitespace", ErrInvalidPolicy)
		}
		u, err := url.Parse(norm.NotifyWebhookURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || strings.TrimSpace(u.Hostname()) == "" {
			return fmt.Errorf("%w: notify_webhook_url must be a valid http(s) URL with a non-empty host", ErrInvalidPolicy)
		}
		if u.User != nil {
			return fmt.Errorf("%w: notify_webhook_url must not contain userinfo", ErrInvalidPolicy)
		}
	}
	for _, ev := range norm.NotifyEvents {
		switch ev {
		case NotifyEventPREjected, NotifyEventBatchFallback, NotifyEventWebhookSignatureError, NotifyEventUpdateAvailable:
		default:
			return fmt.Errorf("%w: unsupported notify_events value %q", ErrInvalidPolicy, ev)
		}
	}
	return nil
}
