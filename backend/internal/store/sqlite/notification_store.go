package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/businessid"
	"github.com/GeWuYou/mergerail/internal/domain"
)

// ListNotificationChannels returns all configured notification channels ordered case-insensitively by name.
func (s *Store) ListNotificationChannels(ctx context.Context) ([]domain.NotificationChannel, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, kind, enabled, target_url, secret, config_json, events_json, repo_patterns_json, created_at, updated_at
		FROM notification_channels
		ORDER BY lower(name) ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	channels := make([]domain.NotificationChannel, 0)
	for rows.Next() {
		ch, scanErr := scanNotificationChannel(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		channels = append(channels, ch)
	}
	return channels, rows.Err()
}

// GetNotificationChannel returns one notification channel by UUIDv7 ID, or nil when not found.
func (s *Store) GetNotificationChannel(ctx context.Context, id string) (*domain.NotificationChannel, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, kind, enabled, target_url, secret, config_json, events_json, repo_patterns_json, created_at, updated_at
		FROM notification_channels
		WHERE id = ?`, strings.TrimSpace(id))
	ch, err := scanNotificationChannel(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &ch, nil
}

// CreateNotificationChannel validates and inserts a new notification channel with a generated UUIDv7 ID.
func (s *Store) CreateNotificationChannel(ctx context.Context, ch domain.NotificationChannel) (domain.NotificationChannel, error) {
	norm := ch.Normalized()
	if err := domain.ValidateNotificationChannel(norm); err != nil {
		return domain.NotificationChannel{}, err
	}

	newID, err := businessid.New()
	if err != nil {
		return domain.NotificationChannel{}, err
	}
	cfgJSON, evJSON, patJSON, err := marshalChannelJSON(norm)
	if err != nil {
		return domain.NotificationChannel{}, err
	}

	now := time.Now().UTC()
	nowStr := formatTime(now)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.NotificationChannel{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM notification_channels WHERE lower(name) = lower(?)`, norm.Name).Scan(&exists); err != nil {
		return domain.NotificationChannel{}, err
	}
	if exists > 0 {
		return domain.NotificationChannel{}, domain.ErrNotificationChannelAlreadyExists
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO notification_channels (
			id, name, kind, enabled, target_url, secret,
			config_json, events_json, repo_patterns_json, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		newID, norm.Name, string(norm.Kind), boolToInt(norm.Enabled), norm.TargetURL, norm.Secret,
		cfgJSON, evJSON, patJSON, nowStr, nowStr,
	); err != nil {
		return domain.NotificationChannel{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.NotificationChannel{}, err
	}

	norm.ID = newID
	norm.HasSecret = norm.Secret != ""
	norm.CreatedAt = now
	norm.UpdatedAt = now
	return norm, nil
}

// UpdateNotificationChannel validates and updates an existing notification channel by ID.
func (s *Store) UpdateNotificationChannel(ctx context.Context, ch domain.NotificationChannel) (domain.NotificationChannel, error) {
	norm := ch.Normalized()
	if norm.ID == "" {
		return domain.NotificationChannel{}, domain.ErrNotFound
	}
	if err := domain.ValidateNotificationChannel(norm); err != nil {
		return domain.NotificationChannel{}, err
	}
	cfgJSON, evJSON, patJSON, err := marshalChannelJSON(norm)
	if err != nil {
		return domain.NotificationChannel{}, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.NotificationChannel{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var createdAtStr string
	err = tx.QueryRowContext(ctx, `SELECT created_at FROM notification_channels WHERE id = ?`, norm.ID).Scan(&createdAtStr)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.NotificationChannel{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.NotificationChannel{}, err
	}

	var dup int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM notification_channels WHERE lower(name) = lower(?) AND id != ?`,
		norm.Name, norm.ID,
	).Scan(&dup); err != nil {
		return domain.NotificationChannel{}, err
	}
	if dup > 0 {
		return domain.NotificationChannel{}, domain.ErrNotificationChannelAlreadyExists
	}

	now := time.Now().UTC()
	if _, err := tx.ExecContext(ctx, `
		UPDATE notification_channels
		SET name = ?, kind = ?, enabled = ?, target_url = ?, secret = ?,
		    config_json = ?, events_json = ?, repo_patterns_json = ?, updated_at = ?
		WHERE id = ?`,
		norm.Name, string(norm.Kind), boolToInt(norm.Enabled), norm.TargetURL, norm.Secret,
		cfgJSON, evJSON, patJSON, formatTime(now), norm.ID,
	); err != nil {
		return domain.NotificationChannel{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.NotificationChannel{}, err
	}

	norm.HasSecret = norm.Secret != ""
	norm.CreatedAt = parseTime(createdAtStr)
	norm.UpdatedAt = now
	return norm, nil
}

// DeleteNotificationChannel removes a notification channel by ID, returning ErrNotFound if absent.
func (s *Store) DeleteNotificationChannel(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM notification_channels WHERE id = ?`, strings.TrimSpace(id))
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// AppendNotificationDelivery records an outbound notification delivery outcome.
func (s *Store) AppendNotificationDelivery(ctx context.Context, d domain.NotificationDelivery) error {
	if d.CreatedAt.IsZero() {
		d.CreatedAt = time.Now().UTC()
	}
	if d.Attempts <= 0 {
		d.Attempts = 1
	}
	if d.Status == "" {
		d.Status = domain.NotifyDeliveryStatusSent
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO notification_deliveries (
			channel_id, channel_name, channel_kind, event, repo_full_name,
			status, http_status, attempts, error_message, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.ChannelID,
		d.ChannelName,
		string(d.ChannelKind),
		strings.ToLower(strings.TrimSpace(d.Event)),
		strings.TrimSpace(d.RepoFullName),
		string(d.Status),
		d.HTTPStatus,
		d.Attempts,
		d.ErrorMessage,
		formatTime(d.CreatedAt),
	)
	return err
}

// ListNotificationDeliveries returns paginated notification deliveries ordered newest first.
func (s *Store) ListNotificationDeliveries(ctx context.Context, filter domain.NotificationDeliveryFilter) ([]domain.NotificationDelivery, int, error) {
	var conds []string
	var args []any

	if chID := strings.TrimSpace(filter.ChannelID); chID != "" {
		conds = append(conds, "channel_id = ?")
		args = append(args, chID)
	}
	if ev := strings.ToLower(strings.TrimSpace(filter.Event)); ev != "" {
		conds = append(conds, "event = ?")
		args = append(args, ev)
	}
	if st := strings.ToLower(strings.TrimSpace(filter.Status)); st != "" {
		conds = append(conds, "status = ?")
		args = append(args, st)
	}
	if repo := strings.TrimSpace(filter.RepoFullName); repo != "" {
		if strings.Contains(repo, "/") {
			conds = append(conds, "repo_full_name = ? COLLATE NOCASE")
		} else {
			conds = append(conds, "instr(lower(repo_full_name), lower(?)) > 0")
		}
		args = append(args, repo)
	}
	if filter.Since != nil && !filter.Since.IsZero() {
		conds = append(conds, "created_at >= ?")
		args = append(args, formatTime(filter.Since.UTC()))
	}
	if filter.Until != nil && !filter.Until.IsZero() {
		conds = append(conds, "created_at <= ?")
		args = append(args, formatTime(filter.Until.UTC()))
	}

	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}

	var total int
	//nolint:gosec // G202: WHERE clause composed strictly from static parameterized predicates
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM notification_deliveries `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	limit := normalizePageLimit(filter.Limit, 50, 200, false)
	queryArgs := append(append([]any{}, args...), limit, max(filter.Offset, 0))
	//nolint:gosec // G202: WHERE clause composed strictly from static parameterized predicates
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, channel_id, channel_name, channel_kind, event, repo_full_name,
		       status, http_status, attempts, error_message, created_at
		FROM notification_deliveries `+where+`
		ORDER BY created_at DESC, id DESC
		LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()

	items := make([]domain.NotificationDelivery, 0)
	for rows.Next() {
		var d domain.NotificationDelivery
		var kind, status, createdAt string
		if err := rows.Scan(
			&d.ID, &d.ChannelID, &d.ChannelName, &kind, &d.Event, &d.RepoFullName,
			&status, &d.HTTPStatus, &d.Attempts, &d.ErrorMessage, &createdAt,
		); err != nil {
			return nil, 0, err
		}
		d.ChannelKind = domain.NotificationChannelKind(kind)
		d.Status = domain.NotificationDeliveryStatus(status)
		d.CreatedAt = parseTime(createdAt)
		items = append(items, d)
	}
	return items, total, rows.Err()
}

// PruneNotificationDeliveries deletes notification delivery records older than before.
func (s *Store) PruneNotificationDeliveries(ctx context.Context, before time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM notification_deliveries WHERE created_at < ?`, formatTime(before.UTC()))
	return err
}

type channelScanner interface {
	Scan(dest ...any) error
}

func scanNotificationChannel(sc channelScanner) (domain.NotificationChannel, error) {
	var ch domain.NotificationChannel
	var kind string
	var enabled int
	var cfgRaw, evRaw, patRaw, createdAt, updatedAt string
	if err := sc.Scan(
		&ch.ID, &ch.Name, &kind, &enabled, &ch.TargetURL, &ch.Secret,
		&cfgRaw, &evRaw, &patRaw, &createdAt, &updatedAt,
	); err != nil {
		return domain.NotificationChannel{}, err
	}
	ch.Kind = domain.NotificationChannelKind(kind)
	ch.Enabled = enabled != 0
	ch.HasSecret = ch.Secret != ""
	ch.CreatedAt = parseTime(createdAt)
	ch.UpdatedAt = parseTime(updatedAt)

	ch.Config = map[string]any{}
	if strings.TrimSpace(cfgRaw) != "" {
		if err := json.Unmarshal([]byte(cfgRaw), &ch.Config); err != nil {
			return domain.NotificationChannel{}, fmt.Errorf("unmarshal notification channel config: %w", err)
		}
	}
	ch.Events = []string{}
	if strings.TrimSpace(evRaw) != "" {
		if err := json.Unmarshal([]byte(evRaw), &ch.Events); err != nil {
			return domain.NotificationChannel{}, fmt.Errorf("unmarshal notification channel events: %w", err)
		}
	}
	ch.RepoPatterns = []string{}
	if strings.TrimSpace(patRaw) != "" {
		if err := json.Unmarshal([]byte(patRaw), &ch.RepoPatterns); err != nil {
			return domain.NotificationChannel{}, fmt.Errorf("unmarshal notification channel repo_patterns: %w", err)
		}
	}
	return ch, nil
}

func marshalChannelJSON(ch domain.NotificationChannel) (cfgJSON, evJSON, patJSON string, err error) {
	cfg := ch.Config
	if cfg == nil {
		cfg = map[string]any{}
	}
	cfgBytes, err := json.Marshal(cfg)
	if err != nil {
		return "", "", "", fmt.Errorf("marshal notification channel config: %w", err)
	}
	evs := ch.Events
	if evs == nil {
		evs = []string{}
	}
	evBytes, err := json.Marshal(evs)
	if err != nil {
		return "", "", "", fmt.Errorf("marshal notification channel events: %w", err)
	}
	pats := ch.RepoPatterns
	if pats == nil {
		pats = []string{}
	}
	patBytes, err := json.Marshal(pats)
	if err != nil {
		return "", "", "", fmt.Errorf("marshal notification channel repo_patterns: %w", err)
	}
	return string(cfgBytes), string(evBytes), string(patBytes), nil
}
