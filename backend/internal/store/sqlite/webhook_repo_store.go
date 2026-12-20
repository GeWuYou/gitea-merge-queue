package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
)

// AppendWebhookDelivery records an inbound webhook delivery outcome.
func (s *Store) AppendWebhookDelivery(ctx context.Context, d domain.WebhookDelivery) error {
	if d.CreatedAt.IsZero() {
		d.CreatedAt = time.Now().UTC()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO webhook_deliveries (event, event_type, action, repo_full_name, outcome, message, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		d.Event, d.EventType, d.Action, d.RepoFullName, d.Outcome, d.Message, formatTime(d.CreatedAt))
	return err
}

// LatestAcceptedWebhookDelivery returns the last recorded acceptance for one repository.
func (s *Store) LatestAcceptedWebhookDelivery(ctx context.Context, repoFullName string) (*domain.WebhookDelivery, error) {
	if repoFullName == "" {
		return nil, nil
	}
	var delivery domain.WebhookDelivery
	var createdAt string
	err := s.db.QueryRowContext(ctx, `
		SELECT id, event, event_type, action, repo_full_name, outcome, message, created_at
		FROM webhook_deliveries
		WHERE repo_full_name = ? COLLATE NOCASE AND outcome = 'accepted'
		ORDER BY id DESC
		LIMIT 1`, repoFullName).Scan(
		&delivery.ID, &delivery.Event, &delivery.EventType, &delivery.Action,
		&delivery.RepoFullName, &delivery.Outcome, &delivery.Message, &createdAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	delivery.CreatedAt = parseTime(createdAt)
	return &delivery, nil
}

// GetWebhookStats returns aggregated webhook delivery counts since the given time plus the latest delivery metadata.
func (s *Store) GetWebhookStats(ctx context.Context, since time.Time) (domain.WebhookStats, error) {
	var st domain.WebhookStats
	if err := func() error {
		rows, err := s.db.QueryContext(ctx, `
			SELECT outcome, COUNT(1)
			FROM webhook_deliveries
			WHERE created_at >= ?
			GROUP BY outcome`, formatTime(since.UTC()))
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var outcome string
			var cnt int
			if err := rows.Scan(&outcome, &cnt); err != nil {
				return err
			}
			st.Received += cnt
			switch outcome {
			case "accepted":
				st.Accepted += cnt
			case "ignored":
				st.Ignored += cnt
			case "invalid_signature":
				st.InvalidSig += cnt
			default:
				st.Failed += cnt
			}
		}
		return rows.Err()
	}(); err != nil {
		return st, err
	}

	var lastEvent, lastRepo, lastOutcome, lastAt string
	err := s.db.QueryRowContext(ctx, `
		SELECT event, repo_full_name, outcome, created_at
		FROM webhook_deliveries
		ORDER BY id DESC
		LIMIT 1`).Scan(&lastEvent, &lastRepo, &lastOutcome, &lastAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return st, err
	}
	if err == nil && lastAt != "" {
		t := parseTime(lastAt)
		if !t.IsZero() {
			st.LastReceivedAt = &t
		}
		st.LastEvent = lastEvent
		st.LastRepo = lastRepo
		st.LastOutcome = lastOutcome
	}
	return st, nil
}

// CountWebhookDeliveriesByOutcome returns total recorded webhook deliveries grouped by outcome.
func (s *Store) CountWebhookDeliveriesByOutcome(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT outcome, COUNT(1) FROM webhook_deliveries GROUP BY outcome`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make(map[string]int)
	for rows.Next() {
		var outcome string
		var cnt int
		if err := rows.Scan(&outcome, &cnt); err != nil {
			return nil, err
		}
		out[outcome] = cnt
	}
	return out, rows.Err()
}

// PruneWebhookDeliveries deletes webhook delivery records older than before.
func (s *Store) PruneWebhookDeliveries(ctx context.Context, before time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM webhook_deliveries WHERE created_at < ?`, formatTime(before.UTC()))
	return err
}

// UpsertKnownRepo inserts or updates metadata for a discovered repository.
func (s *Store) UpsertKnownRepo(ctx context.Context, repo domain.KnownRepo) error {
	_, err := s.UpsertKnownRepoTrackingChange(ctx, repo)
	return err
}

// UpsertKnownRepoTrackingChange upserts a known repository and reports whether the row was newly inserted
// or any metadata field (default_branch, default_merge_style, html_url) changed, ignoring last_seen_at.
func (s *Store) UpsertKnownRepoTrackingChange(ctx context.Context, repo domain.KnownRepo) (bool, error) {
	repo.FullName = strings.TrimSpace(repo.FullName)
	if repo.FullName == "" {
		return false, nil
	}
	now := time.Now().UTC()
	if repo.LastSeenAt.IsZero() {
		repo.LastSeenAt = now
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	var prevBranch, prevStyle, prevURL string
	changed := false
	err = tx.QueryRowContext(
		ctx,
		`SELECT default_branch, default_merge_style, html_url FROM known_repos WHERE full_name = ?`,
		repo.FullName,
	).Scan(&prevBranch, &prevStyle, &prevURL)
	if errors.Is(err, sql.ErrNoRows) {
		changed = true
	} else if err != nil {
		_ = tx.Rollback()
		return false, err
	} else {
		changed = prevBranch != repo.DefaultBranch || prevStyle != repo.DefaultMergeStyle || prevURL != repo.HTMLURL
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO known_repos (full_name, default_branch, default_merge_style, html_url, last_seen_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(full_name) DO UPDATE SET
			default_branch = excluded.default_branch,
			default_merge_style = excluded.default_merge_style,
			html_url = excluded.html_url,
			last_seen_at = excluded.last_seen_at`,
		repo.FullName, repo.DefaultBranch, repo.DefaultMergeStyle, repo.HTMLURL, formatTime(repo.LastSeenAt)); err != nil {
		_ = tx.Rollback()
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return changed, nil
}

// ListKnownRepos returns all discovered repositories ordered by full name.
func (s *Store) ListKnownRepos(ctx context.Context) ([]domain.KnownRepo, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT full_name, default_branch, default_merge_style, html_url, last_seen_at FROM known_repos ORDER BY full_name ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	repos := make([]domain.KnownRepo, 0)
	for rows.Next() {
		var r domain.KnownRepo
		var lastSeen string
		if err := rows.Scan(&r.FullName, &r.DefaultBranch, &r.DefaultMergeStyle, &r.HTMLURL, &lastSeen); err != nil {
			return nil, err
		}
		r.LastSeenAt = parseTime(lastSeen)
		repos = append(repos, r)
	}
	return repos, rows.Err()
}
