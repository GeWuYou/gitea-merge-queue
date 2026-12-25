package sqlite

import (
	"context"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/store"
)

// DefaultMaxDBBytes caps allocated SQLite database size at 512 MiB during periodic maintenance.
const DefaultMaxDBBytes int64 = 512 << 20

const (
	maxBatchCascadePrunePasses  = 8
	maxDBSizeCapPasses          = 20
	dbSizeCapWebhookBatch       = 5000
	dbSizeCapAuditBatch         = 5000
	dbSizeCapSecurityAuditBatch = 5000
	dbSizeCapAuthSessionBatch   = 5000
	dbSizeCapHistoryBatch       = 2000
)

// PruneTerminalQueueHistory deletes terminal queue_items and queue_batches older than before
// in foreign-key-safe order without touching active rows or referenced parent batches.
func (s *Store) PruneTerminalQueueHistory(ctx context.Context, before time.Time) (prunedItems, prunedBatches int64, err error) {
	cutoff := formatTime(before.UTC())
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	res, err := tx.ExecContext(ctx, `
		DELETE FROM queue_items
		WHERE state IN ('MERGED', 'EJECTED', 'REMOVED')
		  AND COALESCE(NULLIF(completed_at, ''), updated_at) < ?
		  AND (batch_id IS NULL OR batch_id NOT IN (
			SELECT id FROM queue_batches WHERE state IN ('BUILDING', 'WAITING_CI', 'MERGING')
		  ))`, cutoff)
	if err != nil {
		return 0, 0, err
	}
	prunedItems, _ = res.RowsAffected()

	for range maxBatchCascadePrunePasses {
		batchRes, bErr := tx.ExecContext(ctx, `
			DELETE FROM queue_batches
			WHERE state IN ('MERGED', 'FALLBACK', 'ABORTED')
			  AND COALESCE(NULLIF(completed_at, ''), updated_at) < ?
			  AND NOT EXISTS (SELECT 1 FROM queue_items qi WHERE qi.batch_id = queue_batches.id)
			  AND NOT EXISTS (SELECT 1 FROM queue_batches ch WHERE ch.parent_batch_id = queue_batches.id)`, cutoff)
		if bErr != nil {
			err = bErr
			return 0, 0, err
		}
		n, _ := batchRes.RowsAffected()
		prunedBatches += n
		if n == 0 {
			break
		}
	}

	if err = tx.Commit(); err != nil {
		return 0, 0, err
	}
	return prunedItems, prunedBatches, nil
}

// EnforceDBSizeCap trims the oldest historical rows beyond minKeepBefore when allocated SQLite
// storage exceeds maxBytes, then checkpoints and vacuums file-backed databases when needed.
func (s *Store) EnforceDBSizeCap(ctx context.Context, maxBytes int64, minKeepBefore time.Time) (store.DBSizeCapResult, error) {
	var out store.DBSizeCapResult
	if maxBytes <= 0 {
		return out, nil
	}
	pageCount, pageSize, freelistCount, err := s.readDBPageStats(ctx)
	if err != nil {
		return out, err
	}
	totalBytes := pageCount * pageSize
	usedBytes := (pageCount - freelistCount) * pageSize
	out.TotalBytesBefore = totalBytes
	out.TotalBytesAfter = totalBytes
	if totalBytes <= maxBytes {
		return out, nil
	}

	cutoff := formatTime(minKeepBefore.UTC())
	for range maxDBSizeCapPasses {
		if usedBytes <= maxBytes {
			break
		}
		chunk, pErr := s.pruneSizeCapChunk(ctx, cutoff)
		if pErr != nil {
			return out, pErr
		}
		out.PrunedWebhooks += chunk.webhooks
		out.PrunedAudits += chunk.audits
		out.PrunedSecurityAudits += chunk.securityAudits
		out.PrunedAuthSessions += chunk.authSessions
		out.PrunedItems += chunk.items
		out.PrunedBatches += chunk.batches
		if chunk.total() == 0 {
			break
		}
		pageCount, pageSize, freelistCount, err = s.readDBPageStats(ctx)
		if err != nil {
			return out, err
		}
		totalBytes = pageCount * pageSize
		usedBytes = (pageCount - freelistCount) * pageSize
	}

	_, _ = s.db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	if s.isFileBacked() && totalBytes > maxBytes && freelistCount > 0 {
		if _, vErr := s.db.ExecContext(ctx, `VACUUM`); vErr != nil {
			return out, vErr
		}
		out.Vacuumed = true
		_, _ = s.db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	}
	if pc, ps, _, statErr := s.readDBPageStats(ctx); statErr == nil {
		out.TotalBytesAfter = pc * ps
	}
	return out, nil
}

type sizeCapChunkResult struct {
	webhooks       int64
	audits         int64
	securityAudits int64
	authSessions   int64
	items          int64
	batches        int64
}

func (r sizeCapChunkResult) total() int64 {
	return r.webhooks + r.audits + r.securityAudits + r.authSessions + r.items + r.batches
}

func (s *Store) pruneSizeCapChunk(ctx context.Context, cutoff string) (sizeCapChunkResult, error) {
	var out sizeCapChunkResult
	res, err := s.db.ExecContext(ctx, `
		DELETE FROM webhook_deliveries
		WHERE id IN (
			SELECT id FROM webhook_deliveries
			WHERE created_at < ?
			ORDER BY created_at ASC, id ASC
			LIMIT ?
		)`, cutoff, dbSizeCapWebhookBatch)
	if err != nil {
		return out, err
	}
	out.webhooks, _ = res.RowsAffected()

	res, err = s.db.ExecContext(ctx, `
		DELETE FROM audit_events
		WHERE id IN (
			SELECT id FROM audit_events
			WHERE created_at < ?
			ORDER BY created_at ASC, id ASC
			LIMIT ?
		)`, cutoff, dbSizeCapAuditBatch)
	if err != nil {
		return out, err
	}
	out.audits, _ = res.RowsAffected()

	res, err = s.db.ExecContext(ctx, `
		DELETE FROM security_audit_logs
		WHERE id IN (
			SELECT id FROM security_audit_logs
			WHERE created_at < ?
			ORDER BY created_at ASC, id ASC
			LIMIT ?
		)`, cutoff, dbSizeCapSecurityAuditBatch)
	if err != nil {
		return out, err
	}
	out.securityAudits, _ = res.RowsAffected()

	authPruned, err := s.pruneSizeCapAuthSessions(ctx, cutoff)
	if err != nil {
		return out, err
	}
	out.authSessions = authPruned

	res, err = s.db.ExecContext(ctx, `
		DELETE FROM queue_items
		WHERE id IN (
			SELECT id FROM queue_items
			WHERE state IN ('MERGED', 'EJECTED', 'REMOVED')
			  AND COALESCE(NULLIF(completed_at, ''), updated_at) < ?
			  AND (batch_id IS NULL OR batch_id NOT IN (
				SELECT id FROM queue_batches WHERE state IN ('BUILDING', 'WAITING_CI', 'MERGING')
			  ))
			ORDER BY COALESCE(NULLIF(completed_at, ''), updated_at) ASC, id ASC
			LIMIT ?
		)`, cutoff, dbSizeCapHistoryBatch)
	if err != nil {
		return out, err
	}
	out.items, _ = res.RowsAffected()

	res, err = s.db.ExecContext(ctx, `
		DELETE FROM queue_batches
		WHERE id IN (
			SELECT id FROM queue_batches qb
			WHERE qb.state IN ('MERGED', 'FALLBACK', 'ABORTED')
			  AND COALESCE(NULLIF(qb.completed_at, ''), qb.updated_at) < ?
			  AND NOT EXISTS (SELECT 1 FROM queue_items qi WHERE qi.batch_id = qb.id)
			  AND NOT EXISTS (SELECT 1 FROM queue_batches ch WHERE ch.parent_batch_id = qb.id)
			ORDER BY COALESCE(NULLIF(qb.completed_at, ''), qb.updated_at) ASC, qb.id ASC
			LIMIT ?
		)`, cutoff, dbSizeCapHistoryBatch)
	if err != nil {
		return out, err
	}
	out.batches, _ = res.RowsAffected()
	return out, nil
}

func (s *Store) pruneSizeCapAuthSessions(ctx context.Context, cutoff string) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		UPDATE auth_sessions
		SET rotated_from_id = NULL
		WHERE rotated_from_id IN (
			SELECT id FROM auth_sessions
			WHERE (consumed_at != '' AND consumed_at < ?)
			   OR (revoked_at != '' AND revoked_at < ?)
			   OR expires_at < ?
			ORDER BY created_at ASC, id ASC
			LIMIT ?
		)`, cutoff, cutoff, cutoff, dbSizeCapAuthSessionBatch); err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `
		DELETE FROM auth_sessions
		WHERE id IN (
			SELECT id FROM auth_sessions
			WHERE (consumed_at != '' AND consumed_at < ?)
			   OR (revoked_at != '' AND revoked_at < ?)
			   OR expires_at < ?
			ORDER BY created_at ASC, id ASC
			LIMIT ?
		)`, cutoff, cutoff, cutoff, dbSizeCapAuthSessionBatch)
	if err != nil {
		return 0, err
	}
	pruned, _ := res.RowsAffected()
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return pruned, nil
}

func (s *Store) readDBPageStats(ctx context.Context) (pageCount, pageSize, freelistCount int64, err error) {
	if err = s.db.QueryRowContext(ctx, `PRAGMA page_count`).Scan(&pageCount); err != nil {
		return 0, 0, 0, err
	}
	if err = s.db.QueryRowContext(ctx, `PRAGMA page_size`).Scan(&pageSize); err != nil {
		return 0, 0, 0, err
	}
	if err = s.db.QueryRowContext(ctx, `PRAGMA freelist_count`).Scan(&freelistCount); err != nil {
		return 0, 0, 0, err
	}
	return pageCount, pageSize, freelistCount, nil
}

func (s *Store) isFileBacked() bool {
	return s.dbPath != "" && s.dbPath != ":memory:" && !strings.HasPrefix(s.dbPath, "file:")
}
