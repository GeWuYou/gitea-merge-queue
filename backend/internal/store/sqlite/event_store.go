package sqlite

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/businessid"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/store"
)

// CountEventsSince returns the count of audit events of the given kind recorded on or after since.
func (s *Store) CountEventsSince(ctx context.Context, kind string, since time.Time) (int, error) {
	var cnt int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM audit_events WHERE kind = ? AND created_at >= ?`,
		kind, formatTime(since.UTC())).Scan(&cnt)
	return cnt, err
}

// AppendEvent records a new queue lifecycle audit event.
func (s *Store) AppendEvent(ctx context.Context, ev domain.AuditEvent) error {
	if ev.CreatedAt.IsZero() {
		ev.CreatedAt = time.Now().UTC()
	}
	if ev.DetailsJSON == "" {
		ev.DetailsJSON = "{}"
	}
	if strings.TrimSpace(ev.ID) == "" {
		newID, err := businessid.New()
		if err != nil {
			return err
		}
		ev.ID = newID
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO audit_events (id, repo_full_name, pr_number, kind, from_state, to_state, head_sha, actor, message, message_key, message_params_json, details_json, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ev.ID, ev.RepoFullName, ev.PRNumber, ev.Kind, ev.FromState, ev.ToState, ev.HeadSHA, ev.Actor, ev.Message, ev.MessageKey, domain.EncodeMessageParamsJSON(ev.MessageParams), ev.DetailsJSON, formatTime(ev.CreatedAt))
	return err
}

// ListEvents returns paginated queue audit events matching filter in reverse chronological order.
func (s *Store) ListEvents(ctx context.Context, filter store.EventFilter) ([]domain.AuditEvent, int, error) {
	var conds []string
	var args []any
	if repo := strings.TrimSpace(filter.RepoFullName); repo != "" {
		if strings.Contains(repo, "/") {
			conds = append(conds, "repo_full_name = ? COLLATE NOCASE")
		} else {
			conds = append(conds, "instr(lower(repo_full_name), lower(?)) > 0")
		}
		args = append(args, repo)
	}
	if filter.PRNumber > 0 {
		conds = append(conds, "pr_number = ?")
		args = append(args, filter.PRNumber)
	}
	if filter.Kind != "" {
		conds = append(conds, "kind = ?")
		args = append(args, filter.Kind)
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
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM audit_events `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	fetchLimit := normalizePageLimit(filter.Limit, 50, 200, filter.FetchExtra)
	pageConds := append([]string(nil), conds...)
	pageArgs := append([]any(nil), args...)
	var rows *sql.Rows
	var err error
	if filter.CursorCreatedAt != "" && filter.CursorID != "" {
		pageConds = append(pageConds, "(created_at < ? OR (created_at = ? AND id < ?))")
		pageArgs = append(pageArgs, filter.CursorCreatedAt, filter.CursorCreatedAt, filter.CursorID, fetchLimit)
		//nolint:gosec // G202: WHERE clause composed strictly from static parameterized predicates
		rows, err = s.db.QueryContext(ctx, `
			SELECT id, repo_full_name, pr_number, kind, from_state, to_state, head_sha, actor, message, message_key, message_params_json, details_json, created_at
			FROM audit_events WHERE `+strings.Join(pageConds, " AND ")+`
			ORDER BY created_at DESC, id DESC
			LIMIT ?`, pageArgs...)
	} else {
		pageArgs = append(pageArgs, fetchLimit, max(filter.Offset, 0))
		rows, err = s.db.QueryContext(ctx, `
			SELECT id, repo_full_name, pr_number, kind, from_state, to_state, head_sha, actor, message, message_key, message_params_json, details_json, created_at
			FROM audit_events `+where+`
			ORDER BY created_at DESC, id DESC
			LIMIT ? OFFSET ?`, pageArgs...)
	}
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	events, err := scanAuditEvents(rows)
	return events, total, err
}

func normalizePageLimit(limit, def, maxLimit int, fetchExtra bool) int {
	if limit <= 0 || limit > maxLimit {
		limit = def
	}
	if fetchExtra {
		limit++
	}
	return limit
}

func scanAuditEvents(rows *sql.Rows) ([]domain.AuditEvent, error) {
	events := make([]domain.AuditEvent, 0)
	for rows.Next() {
		var ev domain.AuditEvent
		var paramsRaw, createdAt string
		if err := rows.Scan(&ev.ID, &ev.RepoFullName, &ev.PRNumber, &ev.Kind, &ev.FromState, &ev.ToState, &ev.HeadSHA, &ev.Actor, &ev.Message, &ev.MessageKey, &paramsRaw, &ev.DetailsJSON, &createdAt); err != nil {
			return nil, err
		}
		ev.MessageParams = domain.DecodeMessageParamsJSON(paramsRaw)
		ev.CreatedAt = parseTime(createdAt)
		events = append(events, ev)
	}
	return events, rows.Err()
}

// ListAnalyticsEvents returns lightweight queue audit events in chronological order for analytics aggregation.
func (s *Store) ListAnalyticsEvents(ctx context.Context, since *time.Time, repoFullName string) ([]domain.AuditEvent, error) {
	var conds []string
	var args []any
	if since != nil {
		conds = append(conds, "created_at >= ?")
		args = append(args, formatTime(since.UTC()))
	}
	if strings.TrimSpace(repoFullName) != "" {
		conds = append(conds, "repo_full_name = ? COLLATE NOCASE")
		args = append(args, strings.TrimSpace(repoFullName))
	}
	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, repo_full_name, pr_number, kind, message, created_at
		FROM audit_events `+where+`
		ORDER BY created_at ASC, id ASC`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]domain.AuditEvent, 0)
	for rows.Next() {
		var ev domain.AuditEvent
		var createdAt string
		if err := rows.Scan(&ev.ID, &ev.RepoFullName, &ev.PRNumber, &ev.Kind, &ev.Message, &createdAt); err != nil {
			return nil, err
		}
		ev.CreatedAt = parseTime(createdAt)
		out = append(out, ev)
	}
	return out, rows.Err()
}

// FirstEventTime returns the timestamp of the earliest recorded audit event, or nil if none exist.
func (s *Store) FirstEventTime(ctx context.Context) (*time.Time, error) {
	var raw sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT MIN(created_at) FROM audit_events`).Scan(&raw)
	if err != nil || !raw.Valid || raw.String == "" {
		return nil, err
	}
	t := parseTime(raw.String)
	if t.IsZero() {
		return nil, nil
	}
	return &t, nil
}

// CountAllEventsByKind returns total audit event counts grouped by event kind.
func (s *Store) CountAllEventsByKind(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT kind, COUNT(1) FROM audit_events GROUP BY kind`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make(map[string]int)
	for rows.Next() {
		var kind string
		var cnt int
		if err := rows.Scan(&kind, &cnt); err != nil {
			return nil, err
		}
		out[kind] = cnt
	}
	return out, rows.Err()
}

// CountRepoEventsByKind returns per-repository event counts for tracked lifecycle kinds.
func (s *Store) CountRepoEventsByKind(ctx context.Context) ([]domain.RepoKindCount, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT repo_full_name, kind, COUNT(1)
		FROM audit_events
		WHERE kind IN ('merged', 'merge_reconciled', 'merged_externally', 'ejected', 'branch_updated', 'superseded_main_ci_cancelled', 'queued_pr_ci_cancelled', 'candidate_ci_cancelled', 'batch_merged')
		GROUP BY repo_full_name, kind
		ORDER BY repo_full_name ASC, kind ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]domain.RepoKindCount, 0)
	for rows.Next() {
		var rc domain.RepoKindCount
		if err := rows.Scan(&rc.RepoFullName, &rc.Kind, &rc.Count); err != nil {
			return nil, err
		}
		out = append(out, rc)
	}
	return out, rows.Err()
}
