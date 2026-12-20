package sqlite

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/businessid"
	"github.com/GeWuYou/mergerail/internal/domain"
)

// AppendSecurityAudit inserts a new append-only security/admin audit record.
func (s *Store) AppendSecurityAudit(ctx context.Context, entry domain.SecurityAuditLog) error {
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = time.Now().UTC()
	}
	if strings.TrimSpace(entry.ID) == "" {
		newID, err := businessid.New()
		if err != nil {
			return err
		}
		entry.ID = newID
	}
	if entry.Result == "" {
		entry.Result = domain.AuditResultSuccess
	}
	if entry.ActorType == "" {
		if strings.TrimSpace(entry.ActorName) == "" {
			entry.ActorType = domain.AuditActorSystem
		} else {
			entry.ActorType = domain.AuditActorUser
		}
	}
	if strings.TrimSpace(entry.MetadataJSON) == "" {
		entry.MetadataJSON = "{}"
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO security_audit_logs (
			id, category, action, result,
			actor_type, actor_id, actor_name,
			target_type, target_id,
			ip_address, request_id,
			summary, summary_key, summary_params_json, metadata_json, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.ID,
		string(entry.Category),
		string(entry.Action),
		string(entry.Result),
		string(entry.ActorType),
		entry.ActorID,
		entry.ActorName,
		entry.TargetType,
		entry.TargetID,
		entry.IPAddress,
		entry.RequestID,
		entry.Summary,
		entry.SummaryKey,
		domain.EncodeMessageParamsJSON(entry.SummaryParams),
		entry.MetadataJSON,
		formatTime(entry.CreatedAt),
	)
	return err
}

// ListSecurityAudits returns paginated security/admin audit records matching filter in reverse chronological order.
func (s *Store) ListSecurityAudits(ctx context.Context, filter domain.SecurityAuditFilter) ([]domain.SecurityAuditLog, int, error) {
	var conds []string
	var args []any

	if cat := strings.TrimSpace(filter.Category); cat != "" {
		conds = append(conds, "category = ?")
		args = append(args, cat)
	}
	if act := strings.TrimSpace(filter.Action); act != "" {
		conds = append(conds, "action = ?")
		args = append(args, act)
	}
	if res := strings.TrimSpace(filter.Result); res != "" {
		conds = append(conds, "result = ?")
		args = append(args, res)
	}
	if actor := strings.TrimSpace(filter.Actor); actor != "" {
		conds = append(conds, "actor_name COLLATE NOCASE = ?")
		args = append(args, actor)
	}
	if targetType := strings.TrimSpace(filter.TargetType); targetType != "" {
		conds = append(conds, "target_type = ?")
		args = append(args, targetType)
	}
	if targetID := strings.TrimSpace(filter.TargetID); targetID != "" {
		conds = append(conds, "target_id = ?")
		args = append(args, targetID)
	}
	if q := strings.TrimSpace(filter.Query); q != "" {
		conds = append(conds, "(instr(lower(summary), lower(?)) > 0 OR instr(lower(actor_name), lower(?)) > 0 OR instr(lower(target_id), lower(?)) > 0 OR instr(lower(action), lower(?)) > 0 OR instr(lower(request_id), lower(?)) > 0 OR instr(lower(ip_address), lower(?)) > 0)")
		args = append(args, q, q, q, q, q, q)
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
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM security_audit_logs `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	fetchLimit := normalizePageLimit(filter.Limit, 50, 200, filter.FetchExtra)
	var rows *sql.Rows
	var err error
	if filter.CursorCreatedAt != "" && filter.CursorID != "" {
		pageConds := append(append([]string(nil), conds...), "(created_at < ? OR (created_at = ? AND id < ?))")
		pageArgs := append(append([]any(nil), args...), filter.CursorCreatedAt, filter.CursorCreatedAt, filter.CursorID, fetchLimit)
		//nolint:gosec // G202: WHERE clause composed strictly from static parameterized predicates
		rows, err = s.db.QueryContext(ctx, `
			SELECT
				id, category, action, result,
				actor_type, actor_id, actor_name,
				target_type, target_id,
				ip_address, request_id,
				summary, summary_key, summary_params_json, metadata_json, created_at
			FROM security_audit_logs WHERE `+strings.Join(pageConds, " AND ")+`
			ORDER BY created_at DESC, id DESC
			LIMIT ?`, pageArgs...)
	} else {
		queryArgs := append(append([]any{}, args...), fetchLimit, max(filter.Offset, 0))
		rows, err = s.db.QueryContext(ctx, `
			SELECT
				id, category, action, result,
				actor_type, actor_id, actor_name,
				target_type, target_id,
				ip_address, request_id,
				summary, summary_key, summary_params_json, metadata_json, created_at
			FROM security_audit_logs `+where+`
			ORDER BY created_at DESC, id DESC
			LIMIT ? OFFSET ?`, queryArgs...)
	}
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()

	items, err := scanSecurityAudits(rows)
	return items, total, err
}

func scanSecurityAudits(rows *sql.Rows) ([]domain.SecurityAuditLog, error) {
	items := make([]domain.SecurityAuditLog, 0)
	for rows.Next() {
		var rec domain.SecurityAuditLog
		var category, action, result, actorType, paramsRaw, createdAt string
		if err := rows.Scan(
			&rec.ID,
			&category,
			&action,
			&result,
			&actorType,
			&rec.ActorID,
			&rec.ActorName,
			&rec.TargetType,
			&rec.TargetID,
			&rec.IPAddress,
			&rec.RequestID,
			&rec.Summary,
			&rec.SummaryKey,
			&paramsRaw,
			&rec.MetadataJSON,
			&createdAt,
		); err != nil {
			return nil, err
		}
		rec.SummaryParams = domain.DecodeMessageParamsJSON(paramsRaw)
		rec.Category = domain.SecurityAuditCategory(category)
		rec.Action = domain.SecurityAuditAction(action)
		rec.Result = domain.SecurityAuditResult(result)
		rec.ActorType = domain.SecurityAuditActorType(actorType)
		rec.CreatedAt = parseTime(createdAt)
		items = append(items, rec)
	}
	return items, rows.Err()
}

// PruneSecurityAudits deletes security audit records older than before according to retention policy.
func (s *Store) PruneSecurityAudits(ctx context.Context, before time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM security_audit_logs WHERE created_at < ?`, formatTime(before.UTC()))
	return err
}

// CountEjectedByCategory aggregates ejected queue items by root-cause category using SQL GROUP BY.
func (s *Store) CountEjectedByCategory(ctx context.Context) (map[domain.EjectCategory]int, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT eject_category, CASE WHEN eject_category = '' THEN last_error ELSE '' END, COUNT(1)
		FROM queue_items
		WHERE state = 'EJECTED'
		GROUP BY eject_category, CASE WHEN eject_category = '' THEN last_error ELSE '' END`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	counts := make(map[domain.EjectCategory]int)
	for rows.Next() {
		var rawCat, lastErr string
		var cnt int
		if err := rows.Scan(&rawCat, &lastErr, &cnt); err != nil {
			return nil, err
		}
		cat := domain.EjectCategory(rawCat)
		if cat == "" {
			cat = domain.ClassifyEjectReason(lastErr)
		}
		counts[cat] += cnt
	}
	return counts, rows.Err()
}
