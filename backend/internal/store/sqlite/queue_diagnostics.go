package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/store"
)

// GetQueueDiagnosticSnapshot reads the selected attempt, candidate and occupancy
// from one local transaction. No scheduling state is written.
func (s *Store) GetQueueDiagnosticSnapshot(
	ctx context.Context, repoFullName string, prNumber int, attemptID string, includeSlots bool,
) (*store.QueueDiagnosticSnapshot, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	observedAt := time.Now().UTC()
	items, err := func() ([]domain.QueueItem, error) {
		rows, qErr := tx.QueryContext(ctx, `
			SELECT `+queueItemSelectCols+` FROM queue_items
			WHERE repo_full_name = ? COLLATE NOCASE AND pr_number = ? AND (? = '' OR id = ?)
			ORDER BY (state IN `+openStatesSQL+`) DESC, enqueued_at DESC, id DESC LIMIT 1`,
			repoFullName, prNumber, attemptID, attemptID)
		if qErr != nil {
			return nil, qErr
		}
		defer func() { _ = rows.Close() }()
		return scanQueueItems(rows)
	}()
	if err != nil || len(items) == 0 {
		return nil, err
	}
	snapshot := &store.QueueDiagnosticSnapshot{ObservedAt: observedAt, Item: items[0]}
	item := snapshot.Item
	if !item.State.IsTerminal() {
		err = tx.QueryRowContext(ctx, `SELECT default_branch FROM known_repos WHERE lower(full_name) = lower(?)`, repoFullName).
			Scan(&snapshot.DefaultBranch)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		snapshot.Batch, err = diagnosticBatch(ctx, tx, item)
		if err != nil {
			return nil, err
		}
	}
	if includeSlots && item.State == domain.StateQueued && snapshot.Batch == nil {
		snapshot.Slots, err = diagnosticSlots(ctx, tx)
		if err != nil {
			return nil, err
		}
	}
	snapshot.Events, err = diagnosticEvents(ctx, tx, item, observedAt)
	if err != nil {
		return nil, err
	}
	return snapshot, tx.Commit()
}

func diagnosticBatch(ctx context.Context, tx *sql.Tx, item domain.QueueItem) (*domain.QueueBatch, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT `+batchSelectCols+` FROM queue_batches
		WHERE repo_full_name = ? COLLATE NOCASE AND base_branch = ? AND state IN `+activeBatchStatesSQL+`
		ORDER BY train_position ASC, id ASC`, item.RepoFullName, item.BaseBranch)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	batches, err := scanBatches(rows)
	if err != nil || len(batches) == 0 {
		return nil, err
	}
	for i := range batches {
		batch := &batches[i]
		if batch.ID == item.BatchID {
			return batch, nil
		}
		if batch.State == domain.BatchBuilding && !batch.CreatedAt.Before(item.EnqueuedAt) && slices.Contains(batch.MemberPRs, item.PRNumber) {
			return batch, nil
		}
	}
	return nil, nil
}

func diagnosticSlots(ctx context.Context, tx *sql.Tx) ([]store.ActiveQueueSlot, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT lower(repo_full_name), base_branch, id FROM queue_batches WHERE state IN `+activeBatchStatesSQL+`
		UNION ALL
		SELECT lower(repo_full_name), base_branch, '' FROM queue_items
		WHERE batch_id IS NULL AND state IN ('CHECKING_HEAD', 'UPDATING', 'AUTO_RESOLVE', 'WAITING_CI', 'MERGING')
		  AND NOT EXISTS (
			SELECT 1 FROM queue_batches b
			WHERE b.repo_full_name = queue_items.repo_full_name COLLATE NOCASE
			  AND b.base_branch = queue_items.base_branch
			  AND b.state = 'BUILDING'
			  AND b.train_position = 0
		  )
		GROUP BY lower(repo_full_name), base_branch`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var slots []store.ActiveQueueSlot
	for rows.Next() {
		var slot store.ActiveQueueSlot
		if err := rows.Scan(&slot.RepoFullName, &slot.BaseBranch, &slot.BatchID); err != nil {
			return nil, err
		}
		slots = append(slots, slot)
	}
	return slots, rows.Err()
}

func diagnosticEvents(ctx context.Context, tx *sql.Tx, item domain.QueueItem, now time.Time) ([]domain.AuditEvent, error) {
	end := now
	if !item.CompletedAt.IsZero() {
		end = item.CompletedAt
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT kind, to_state, created_at FROM audit_events
		WHERE repo_full_name = ? COLLATE NOCASE AND pr_number = ? AND to_state <> ''
			AND created_at BETWEEN ? AND ?
		ORDER BY id DESC LIMIT 5`, item.RepoFullName, item.PRNumber, formatTime(item.EnqueuedAt), formatTime(end))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var events []domain.AuditEvent
	for rows.Next() {
		var event domain.AuditEvent
		var observedAt string
		if err := rows.Scan(&event.Kind, &event.ToState, &observedAt); err != nil {
			return nil, err
		}
		event.CreatedAt = parseTime(observedAt)
		events = append(events, event)
	}
	return events, rows.Err()
}
