package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
)

const webhookDeliverySelectCols = `id, delivery_id, event, event_type, action, repo_full_name, outcome, http_status, duration_ms, message, payload_json, replayed_at, replayed_by, created_at`

func scanWebhookDelivery(scanner interface{ Scan(...any) error }) (domain.WebhookDelivery, error) {
	var d domain.WebhookDelivery
	var replayedAtStr, createdAtStr string
	if err := scanner.Scan(
		&d.ID, &d.DeliveryID, &d.Event, &d.EventType, &d.Action,
		&d.RepoFullName, &d.Outcome, &d.HTTPStatus, &d.DurationMS,
		&d.Message, &d.PayloadJSON, &replayedAtStr, &d.ReplayedBy, &createdAtStr,
	); err != nil {
		return domain.WebhookDelivery{}, err
	}
	if t := parseOptionalTime(replayedAtStr); !t.IsZero() {
		d.ReplayedAt = &t
	}
	d.CreatedAt = parseTime(createdAtStr)
	return d, nil
}

// AppendWebhookDelivery records an inbound webhook delivery outcome.
func (s *Store) AppendWebhookDelivery(ctx context.Context, d domain.WebhookDelivery) error {
	if d.CreatedAt.IsZero() {
		d.CreatedAt = time.Now().UTC()
	}
	var replayedAtStr string
	if d.ReplayedAt != nil && !d.ReplayedAt.IsZero() {
		replayedAtStr = formatTime(*d.ReplayedAt)
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO webhook_deliveries (
			delivery_id, event, event_type, action, repo_full_name, outcome,
			http_status, duration_ms, message, payload_json, replayed_at, replayed_by, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.DeliveryID, d.Event, d.EventType, d.Action, d.RepoFullName, d.Outcome,
		d.HTTPStatus, d.DurationMS, d.Message, d.PayloadJSON, replayedAtStr, d.ReplayedBy, formatTime(d.CreatedAt))
	return err
}

// ListWebhookDeliveries returns paginated inbound webhook deliveries ordered newest-first.
func (s *Store) ListWebhookDeliveries(ctx context.Context, filter domain.WebhookDeliveryFilter) ([]domain.WebhookDelivery, int, error) {
	var conds []string
	var args []any

	if repo := strings.TrimSpace(filter.Repo); repo != "" {
		if strings.Contains(repo, "/") {
			conds = append(conds, "repo_full_name = ? COLLATE NOCASE")
		} else {
			conds = append(conds, "instr(lower(repo_full_name), lower(?)) > 0")
		}
		args = append(args, repo)
	}
	if ev := strings.ToLower(strings.TrimSpace(filter.Event)); ev != "" {
		conds = append(conds, "event = ?")
		args = append(args, ev)
	}
	if outcome := strings.ToLower(strings.TrimSpace(filter.Outcome)); outcome != "" {
		conds = append(conds, "outcome = ?")
		args = append(args, outcome)
	}

	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}

	var total int
	//nolint:gosec // G202: WHERE clause composed strictly from static parameterized predicates
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM webhook_deliveries `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	limit := normalizePageLimit(filter.Limit, 50, 200, false)
	queryArgs := append(append([]any{}, args...), limit, max(filter.Offset, 0))
	//nolint:gosec // G202: WHERE clause composed strictly from static parameterized predicates
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+webhookDeliverySelectCols+`
		FROM webhook_deliveries `+where+`
		ORDER BY id DESC
		LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()

	items := make([]domain.WebhookDelivery, 0)
	for rows.Next() {
		d, scanErr := scanWebhookDelivery(rows)
		if scanErr != nil {
			return nil, 0, scanErr
		}
		items = append(items, d)
	}
	return items, total, rows.Err()
}

// GetWebhookDelivery returns one recorded webhook delivery by ID, or nil when not found.
func (s *Store) GetWebhookDelivery(ctx context.Context, id int64) (*domain.WebhookDelivery, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT `+webhookDeliverySelectCols+`
		FROM webhook_deliveries
		WHERE id = ?
		LIMIT 1`, id)
	d, err := scanWebhookDelivery(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

// MarkWebhookDeliveryReplayed records operator replay metadata on an existing webhook delivery.
func (s *Store) MarkWebhookDeliveryReplayed(ctx context.Context, id int64, actor string, at time.Time) error {
	if at.IsZero() {
		at = time.Now().UTC()
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE webhook_deliveries
		SET replayed_at = ?, replayed_by = ?
		WHERE id = ?`,
		formatTime(at.UTC()), strings.TrimSpace(actor), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// LatestAcceptedWebhookDelivery returns the last recorded acceptance for one repository.
func (s *Store) LatestAcceptedWebhookDelivery(ctx context.Context, repoFullName string) (*domain.WebhookDelivery, error) {
	if repoFullName == "" {
		return nil, nil
	}
	row := s.db.QueryRowContext(ctx, `
		SELECT `+webhookDeliverySelectCols+`
		FROM webhook_deliveries
		WHERE repo_full_name = ? COLLATE NOCASE AND outcome = 'accepted'
		ORDER BY id DESC
		LIMIT 1`, repoFullName)
	delivery, err := scanWebhookDelivery(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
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
