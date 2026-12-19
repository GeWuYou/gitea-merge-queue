package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
)

// PruneAuditEvents deletes audit events older than before.
func (s *Store) PruneAuditEvents(ctx context.Context, before time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM audit_events WHERE created_at < ?`, formatTime(before.UTC()))
	return err
}

// GetSystemSettings returns the persisted system_settings row, or (nil, nil) if not yet seeded.
func (s *Store) GetSystemSettings(ctx context.Context) (*domain.SystemSettingsRecord, error) {
	var version int
	var raw, updatedAt string
	err := s.db.QueryRowContext(ctx,
		`SELECT version, settings_json, updated_at FROM system_settings WHERE id = 1`,
	).Scan(&version, &raw, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	settings := domain.DefaultSystemSettings()
	if err := json.Unmarshal([]byte(raw), &settings); err != nil {
		return nil, fmt.Errorf("unmarshal system settings: %w", err)
	}
	return &domain.SystemSettingsRecord{
		Version:   version,
		Settings:  settings.Normalized(),
		UpdatedAt: parseTime(updatedAt),
	}, nil
}

// UpsertSystemSettings performs an optimistic CAS update on the single system_settings row.
// When expectedVersion == 0 and no row exists, it seeds version 1.
func (s *Store) UpsertSystemSettings(ctx context.Context, settings domain.SystemSettings, expectedVersion int) (domain.SystemSettingsRecord, error) {
	norm := settings.Normalized()
	if err := norm.Validate(); err != nil {
		return domain.SystemSettingsRecord{}, err
	}
	now := time.Now().UTC()
	raw, err := json.Marshal(norm)
	if err != nil {
		return domain.SystemSettingsRecord{}, err
	}

	nextVersion := expectedVersion + 1
	res, err := s.db.ExecContext(ctx,
		`UPDATE system_settings SET version = ?, settings_json = ?, updated_at = ? WHERE id = 1 AND version = ?`,
		nextVersion, string(raw), formatTime(now), expectedVersion,
	)
	if err != nil {
		return domain.SystemSettingsRecord{}, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return domain.SystemSettingsRecord{}, err
	}
	if affected == 0 {
		var exists int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM system_settings WHERE id = 1`).Scan(&exists); err != nil {
			return domain.SystemSettingsRecord{}, err
		}
		if exists == 0 && expectedVersion == 0 {
			if _, err := s.db.ExecContext(ctx,
				`INSERT INTO system_settings (id, version, settings_json, updated_at) VALUES (1, 1, ?, ?)`,
				string(raw), formatTime(now),
			); err != nil {
				return domain.SystemSettingsRecord{}, err
			}
			return domain.SystemSettingsRecord{
				Version:   1,
				Settings:  norm,
				UpdatedAt: now,
			}, nil
		}
		return domain.SystemSettingsRecord{}, domain.ErrVersionConflict
	}
	return domain.SystemSettingsRecord{
		Version:   nextVersion,
		Settings:  norm,
		UpdatedAt: now,
	}, nil
}
