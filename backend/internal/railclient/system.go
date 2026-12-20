package railclient

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/GeWuYou/mergerail/internal/api/generated"
)

// SystemSettingsPatch describes partial updates applied to SystemSettings via read-modify-write CAS.
type SystemSettingsPatch struct {
	AccessTokenTTLMin          *int
	RefreshTokenTTLDays        *int
	CLIRefreshTokenTTLDays     *int
	DefaultOAuthRole           *string
	WebAuthnEnabled            *bool
	LogLevel                   *string
	WebhookRetentionDays       *int
	AuditRetentionDays         *int
	SecurityAuditRetentionDays *int
	UpdateCheckEnabled         *bool
	UpdateCleanupOldArtifacts  *bool
	UpdateChannel              *string
	NotifyWebhookURL           *string
	NotifyWebhookSecret        *string
	ClearNotifyWebhookSecret   *bool
	NotifyEvents               *[]string
}

// ApplySystemSettingsPatch merges non-nil fields from patch onto cur and builds a PUT request payload.
func ApplySystemSettingsPatch(cur generated.SystemSettingsResponse, patch SystemSettingsPatch) generated.SystemSettingsUpdateRequest {
	s := cur.Settings
	secAuditDays := s.SecurityAuditRetentionDays
	cleanupOld := s.UpdateCleanupOldArtifacts
	write := generated.SystemSettingsWrite{
		AccessTokenTTLMin:          s.AccessTokenTTLMin,
		AuditRetentionDays:         s.AuditRetentionDays,
		CliRefreshTokenTTLDays:     s.CliRefreshTokenTTLDays,
		DefaultOauthRole:           s.DefaultOauthRole,
		LogLevel:                   s.LogLevel,
		NotifyEvents:               append([]generated.NotifyEventType(nil), s.NotifyEvents...),
		NotifyWebhookURL:           s.NotifyWebhookURL,
		RefreshTokenTTLDays:        s.RefreshTokenTTLDays,
		SecurityAuditRetentionDays: &secAuditDays,
		UpdateChannel:              s.UpdateChannel,
		UpdateCheckEnabled:         s.UpdateCheckEnabled,
		UpdateCleanupOldArtifacts:  &cleanupOld,
		WebauthnEnabled:            s.WebauthnEnabled,
		WebhookRetentionDays:       s.WebhookRetentionDays,
	}
	if write.NotifyEvents == nil {
		write.NotifyEvents = []generated.NotifyEventType{}
	}
	if patch.AccessTokenTTLMin != nil {
		write.AccessTokenTTLMin = *patch.AccessTokenTTLMin
	}
	if patch.RefreshTokenTTLDays != nil {
		write.RefreshTokenTTLDays = *patch.RefreshTokenTTLDays
	}
	if patch.CLIRefreshTokenTTLDays != nil {
		write.CliRefreshTokenTTLDays = *patch.CLIRefreshTokenTTLDays
	}
	if patch.DefaultOAuthRole != nil {
		write.DefaultOauthRole = generated.UserRole(*patch.DefaultOAuthRole)
	}
	if patch.WebAuthnEnabled != nil {
		write.WebauthnEnabled = *patch.WebAuthnEnabled
	}
	if patch.LogLevel != nil {
		write.LogLevel = generated.SystemLogLevel(*patch.LogLevel)
	}
	if patch.WebhookRetentionDays != nil {
		write.WebhookRetentionDays = *patch.WebhookRetentionDays
	}
	if patch.AuditRetentionDays != nil {
		write.AuditRetentionDays = *patch.AuditRetentionDays
	}
	if patch.SecurityAuditRetentionDays != nil {
		v := *patch.SecurityAuditRetentionDays
		write.SecurityAuditRetentionDays = &v
	}
	if patch.UpdateCheckEnabled != nil {
		write.UpdateCheckEnabled = *patch.UpdateCheckEnabled
	}
	if patch.UpdateCleanupOldArtifacts != nil {
		v := *patch.UpdateCleanupOldArtifacts
		write.UpdateCleanupOldArtifacts = &v
	}
	if patch.UpdateChannel != nil {
		write.UpdateChannel = generated.SystemUpdateChannel(*patch.UpdateChannel)
	}
	if patch.NotifyWebhookURL != nil {
		write.NotifyWebhookURL = *patch.NotifyWebhookURL
	}
	if patch.NotifyWebhookSecret != nil {
		v := *patch.NotifyWebhookSecret
		write.NotifyWebhookSecret = &v
	}
	if patch.NotifyEvents != nil {
		evs := make([]generated.NotifyEventType, 0, len(*patch.NotifyEvents))
		for _, ev := range *patch.NotifyEvents {
			evs = append(evs, generated.NotifyEventType(ev))
		}
		write.NotifyEvents = evs
	}
	return generated.SystemSettingsUpdateRequest{
		ExpectedVersion:          cur.Version,
		Settings:                 write,
		ClearNotifyWebhookSecret: patch.ClearNotifyWebhookSecret,
	}
}

// GetSystemSettings retrieves the current runtime system settings and version.
func (c *Client) GetSystemSettings(ctx context.Context) (generated.SystemSettingsResponse, error) {
	var out generated.SystemSettingsResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/system/settings", nil, &out)
	return out, err
}

// UpdateSystemSettings persists updated runtime system settings with CAS version check.
func (c *Client) UpdateSystemSettings(ctx context.Context, req generated.SystemSettingsUpdateRequest) (generated.SystemSettingsResponse, error) {
	var out generated.SystemSettingsResponse
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/system/settings", req, &out)
	return out, err
}

// PatchSystemSettings fetches current settings, merges patch fields, and saves with automatic CAS retry on HTTP 409.
func (c *Client) PatchSystemSettings(ctx context.Context, patch SystemSettingsPatch) (generated.SystemSettingsResponse, error) {
	for attempt := range 3 {
		cur, err := c.GetSystemSettings(ctx)
		if err != nil {
			return generated.SystemSettingsResponse{}, err
		}
		req := ApplySystemSettingsPatch(cur, patch)
		saved, err := c.UpdateSystemSettings(ctx, req)
		if err == nil {
			return saved, nil
		}
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusConflict && attempt < 2 {
			continue
		}
		return generated.SystemSettingsResponse{}, err
	}
	return generated.SystemSettingsResponse{}, fmt.Errorf("system settings update conflict after retries")
}

// ProbeForgeConnection tests connectivity to the configured Git forge.
func (c *Client) ProbeForgeConnection(ctx context.Context) (generated.ForgeProbeResponse, error) {
	var out generated.ForgeProbeResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/system/settings/probe-forge", nil, &out)
	return out, err
}

// CreateSystemBackup triggers an on-demand SQLite backup snapshot.
func (c *Client) CreateSystemBackup(ctx context.Context) (generated.SystemBackupResponse, error) {
	var out generated.SystemBackupResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/system/settings/backup", nil, &out)
	return out, err
}

// SendTestNotification dispatches a test webhook notification.
func (c *Client) SendTestNotification(ctx context.Context) (generated.NotifyTestResponse, error) {
	var out generated.NotifyTestResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/system/settings/notify/test", nil, &out)
	return out, err
}

// GetSystemUpdate retrieves cached server update availability information.
func (c *Client) GetSystemUpdate(ctx context.Context) (generated.UpdateInfoResponse, error) {
	var out generated.UpdateInfoResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/system/update", nil, &out)
	return out, err
}

// CheckSystemUpdate refreshes server update availability against upstream releases.
func (c *Client) CheckSystemUpdate(ctx context.Context) (generated.UpdateInfoResponse, error) {
	var out generated.UpdateInfoResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/system/update/check", nil, &out)
	return out, err
}

// ApplySystemUpdate initiates an asynchronous server self-update operation.
func (c *Client) ApplySystemUpdate(ctx context.Context, req generated.ApplyUpdateRequest) (generated.UpdateOperationStatus, error) {
	var out generated.UpdateOperationStatus
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/system/update/apply", req, &out)
	return out, err
}

// GetSystemUpdateStatus returns the latest server self-update operation status.
func (c *Client) GetSystemUpdateStatus(ctx context.Context) (generated.UpdateOperationStatus, error) {
	var out generated.UpdateOperationStatus
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/system/update/status", nil, &out)
	return out, err
}
