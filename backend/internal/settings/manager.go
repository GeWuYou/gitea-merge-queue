// Package settings manages thread-safe, CAS-backed runtime system settings.
package settings

import (
	"context"
	"strings"
	"sync"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/store"
)

// OnChangeFunc is invoked after a successful system settings update.
type OnChangeFunc func(domain.SystemSettings)

// Manager manages thread-safe, CAS-backed dynamic system settings.
type Manager struct {
	store store.Store

	writeMu    sync.Mutex
	mu         sync.RWMutex
	record     domain.SystemSettingsRecord
	onChangeMu sync.RWMutex
	onChange   []OnChangeFunc
}

// NewManager loads persisted settings from SQLite or seeds them from defaults on first boot.
func NewManager(ctx context.Context, st store.Store, defaults domain.SystemSettings) (*Manager, error) {
	seeded := sanitizeBootstrapDefaults(defaults)
	existing, err := st.GetSystemSettings(ctx)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return &Manager{
			store:  st,
			record: existing.Clone(),
		}, nil
	}
	rec, err := seedSystemSettings(ctx, st, seeded)
	if err != nil {
		return nil, err
	}
	return &Manager{
		store:  st,
		record: rec,
	}, nil
}

func seedSystemSettings(ctx context.Context, st store.Store, seeded domain.SystemSettings) (domain.SystemSettingsRecord, error) {
	rec, err := st.UpsertSystemSettings(ctx, seeded, 0)
	if err == nil {
		return rec, nil
	}
	// Handle benign race where another startup seeded simultaneously.
	loaded, loadErr := st.GetSystemSettings(ctx)
	if loadErr == nil && loaded != nil {
		return *loaded, nil
	}
	return domain.SystemSettingsRecord{}, err
}

// Get returns a defensive copy of the current SystemSettingsRecord.
func (m *Manager) Get(_ context.Context) domain.SystemSettingsRecord {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.record.Clone()
}

// Current returns a defensive copy of the active SystemSettings snapshot.
func (m *Manager) Current() domain.SystemSettings {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.record.Settings.Clone()
}

// OnChange registers a subscriber called whenever settings are updated.
func (m *Manager) OnChange(fn OnChangeFunc) {
	if fn == nil {
		return
	}
	m.onChangeMu.Lock()
	m.onChange = append(m.onChange, fn)
	m.onChangeMu.Unlock()
}

// Update validates, preserves or clears the webhook secret, performs a CAS write against SQLite,
// updates the in-memory snapshot, and notifies subscribers.
func (m *Manager) Update(
	ctx context.Context,
	expectedVersion int,
	next domain.SystemSettings,
	clearSecret bool,
) (domain.SystemSettingsRecord, error) {
	m.writeMu.Lock()
	defer m.writeMu.Unlock()

	candidate := next.Normalized()
	m.mu.RLock()
	existingSecret := m.record.Settings.NotifyWebhookSecret
	m.mu.RUnlock()

	if clearSecret {
		candidate.NotifyWebhookSecret = ""
	} else if candidate.NotifyWebhookSecret == "" {
		candidate.NotifyWebhookSecret = existingSecret
	}

	if err := candidate.Validate(); err != nil {
		return domain.SystemSettingsRecord{}, err
	}

	saved, err := m.store.UpsertSystemSettings(ctx, candidate, expectedVersion)
	if err != nil {
		return domain.SystemSettingsRecord{}, err
	}

	m.mu.Lock()
	m.record = saved.Clone()
	m.mu.Unlock()

	m.notifyChanged(saved.Settings)
	return saved.Clone(), nil
}

func (m *Manager) notifyChanged(s domain.SystemSettings) {
	m.onChangeMu.RLock()
	subs := append([]OnChangeFunc(nil), m.onChange...)
	m.onChangeMu.RUnlock()
	for _, fn := range subs {
		fn(s.Clone())
	}
}

func sanitizeBootstrapDefaults(in domain.SystemSettings) domain.SystemSettings {
	def := domain.DefaultSystemSettings()
	out := in.Normalized()

	if out.AccessTokenTTLMin < 5 || out.AccessTokenTTLMin > 120 {
		out.AccessTokenTTLMin = def.AccessTokenTTLMin
	}
	if out.RefreshTokenTTLDays < 1 || out.RefreshTokenTTLDays > 365 {
		out.RefreshTokenTTLDays = def.RefreshTokenTTLDays
	}
	if out.CLIRefreshTokenTTLDays < 1 || out.CLIRefreshTokenTTLDays > 365 {
		out.CLIRefreshTokenTTLDays = def.CLIRefreshTokenTTLDays
	}
	switch out.DefaultOAuthRole {
	case domain.UserRoleViewer, domain.UserRoleOperator, domain.UserRoleAdmin:
	default:
		out.DefaultOAuthRole = def.DefaultOAuthRole
	}
	switch out.LogLevel {
	case "debug", "info", "warn", "error":
	case "warning":
		out.LogLevel = "warn"
	default:
		out.LogLevel = def.LogLevel
	}
	if out.WebhookRetentionDays < 1 || out.WebhookRetentionDays > 365 {
		out.WebhookRetentionDays = def.WebhookRetentionDays
	}
	if out.AuditRetentionDays < 7 || out.AuditRetentionDays > 3650 {
		out.AuditRetentionDays = def.AuditRetentionDays
	}
	switch out.UpdateChannel {
	case "stable", "prerelease":
	case "beta":
		out.UpdateChannel = "prerelease"
	default:
		out.UpdateChannel = def.UpdateChannel
	}
	if out.NotifyEvents == nil {
		out.NotifyEvents = def.NotifyEvents
	}
	// Strip invalid bootstrap webhook URL if somehow malformed.
	if strings.TrimSpace(out.NotifyWebhookURL) != "" {
		if err := out.Validate(); err != nil {
			out.NotifyWebhookURL = ""
		}
	}
	return out
}
