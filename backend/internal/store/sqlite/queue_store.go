package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/businessid"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/store"
)

const openStatesSQL = `('QUEUED', 'WAITING_DEP', 'CHECKING_HEAD', 'UPDATING', 'AUTO_RESOLVE', 'WAITING_CI', 'MERGING')`
const terminalStatesSQL = `('MERGED', 'EJECTED', 'REMOVED')`
const queueItemSelectCols = `id, repo_full_name, pr_number, base_branch, head_branch, head_sha, base_sha, bot_updated_sha,
       title, author, html_url, state, priority_weight, priority_label, depends_on_json,
       author_push_count, conflict_check_count, branch_update_count, batch_id, force_serial, eject_category, merged_by_queue,
       last_error, last_error_key, last_error_params_json, last_ci_summary, last_ci_summary_key, last_ci_summary_params_json, last_ci_url, merge_attempt_method,
       enqueued_at, promoted_at, ci_started_at, completed_at, state_entered_at, updated_at, ci_observation_json`

// ListOpenQueueItems returns all non-terminal queue items ordered by priority and enqueue time.
func (s *Store) ListOpenQueueItems(ctx context.Context) ([]domain.QueueItem, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+queueItemSelectCols+`
		FROM queue_items
		WHERE state IN `+openStatesSQL+`
		ORDER BY priority_weight ASC, enqueued_at ASC, pr_number ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanQueueItems(rows)
}

// ListOpenQueueItemsByRepo returns all non-terminal queue items for a single repository.
func (s *Store) ListOpenQueueItemsByRepo(ctx context.Context, repoFullName string) ([]domain.QueueItem, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+queueItemSelectCols+`
		FROM queue_items
		WHERE lower(repo_full_name) = lower(?) AND state IN `+openStatesSQL+`
		ORDER BY priority_weight ASC, enqueued_at ASC, pr_number ASC`, repoFullName)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanQueueItems(rows)
}

// GetOpenQueueItem returns the active or queued item for a repository PR, or nil if none is open.
func (s *Store) GetOpenQueueItem(ctx context.Context, repoFullName string, prNumber int) (*domain.QueueItem, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+queueItemSelectCols+`
		FROM queue_items
		WHERE lower(repo_full_name) = lower(?) AND pr_number = ? AND state IN `+openStatesSQL+`
		LIMIT 1`, repoFullName, prNumber)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items, err := scanQueueItems(rows)
	if err != nil || len(items) == 0 {
		return nil, err
	}
	return &items[0], nil
}

// UpsertQueueItem updates an existing open queue item for the PR or inserts a new one.
func (s *Store) UpsertQueueItem(ctx context.Context, item domain.QueueItem) (domain.QueueItem, error) {
	existing, err := s.GetOpenQueueItem(ctx, item.RepoFullName, item.PRNumber)
	if err != nil {
		return domain.QueueItem{}, err
	}
	now := time.Now().UTC()
	if existing != nil {
		item.ID = existing.ID
		item.EnqueuedAt = existing.EnqueuedAt
		if item.PromotedAt.IsZero() {
			item.PromotedAt = existing.PromotedAt
		}
		if item.CIStartedAt.IsZero() {
			item.CIStartedAt = existing.CIStartedAt
		}
		if item.CompletedAt.IsZero() {
			item.CompletedAt = existing.CompletedAt
		}
		item.UpdatedAt = now
		if err := s.UpdateQueueItem(ctx, item); err != nil {
			return domain.QueueItem{}, err
		}
		return item, nil
	}
	if item.EnqueuedAt.IsZero() {
		item.EnqueuedAt = now
	}
	if item.StateEnteredAt.IsZero() {
		item.StateEnteredAt = now
	}
	item.UpdatedAt = now
	if strings.TrimSpace(item.ID) == "" {
		newID, idErr := businessid.New()
		if idErr != nil {
			return domain.QueueItem{}, idErr
		}
		item.ID = newID
	}
	depsJSON := marshalInts(item.DependsOn)
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO queue_items (
			id, repo_full_name, pr_number, base_branch, head_branch, head_sha, base_sha, bot_updated_sha,
			title, author, html_url, state, priority_weight, priority_label, depends_on_json,
			author_push_count, conflict_check_count, branch_update_count, batch_id, force_serial, eject_category, merged_by_queue,
			last_error, last_error_key, last_error_params_json, last_ci_summary, last_ci_summary_key, last_ci_summary_params_json, last_ci_url, merge_attempt_method,
			enqueued_at, promoted_at, ci_started_at, completed_at, state_entered_at, updated_at, ci_observation_json
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		item.ID, item.RepoFullName, item.PRNumber, item.BaseBranch, item.HeadBranch, item.HeadSHA, item.BaseSHA, item.BotUpdatedSHA,
		item.Title, item.Author, item.HTMLURL, string(item.State), item.PriorityWeight, item.PriorityLabel, depsJSON,
		item.AuthorPushCount, item.ConflictCheckCount, item.BranchUpdateCount, nullIfEmpty(item.BatchID), boolToInt(item.ForceSerial), string(item.EjectCategory), boolToInt(item.MergedByQueue),
		item.LastError, item.LastErrorKey, domain.EncodeMessageParamsJSON(item.LastErrorParams), item.LastCISummary, item.LastCISummaryKey, domain.EncodeMessageParamsJSON(item.LastCISummaryParams), item.LastCIURL, item.MergeAttemptMethod,
		formatTime(item.EnqueuedAt), formatOptionalTime(item.PromotedAt), formatOptionalTime(item.CIStartedAt), formatOptionalTime(item.CompletedAt), formatTime(item.StateEnteredAt), formatTime(item.UpdatedAt), marshalCIObservation(item.CIObservation))
	if err != nil {
		if strings.Contains(err.Error(), "idx_queue_items_single_active") ||
			strings.Contains(err.Error(), "queue_items.repo_full_name, queue_items.base_branch") {
			return domain.QueueItem{}, domain.ErrActiveHeadExists
		}
		return domain.QueueItem{}, err
	}
	return item, nil
}

// UpdateQueueItem persists mutable fields for an existing queue item by ID.
func (s *Store) UpdateQueueItem(ctx context.Context, item domain.QueueItem) error {
	if item.UpdatedAt.IsZero() {
		item.UpdatedAt = time.Now().UTC()
	}
	depsJSON := marshalInts(item.DependsOn)
	_, err := s.db.ExecContext(ctx, `
		UPDATE queue_items SET
			base_branch = ?, head_branch = ?, head_sha = ?, base_sha = ?, bot_updated_sha = ?,
			title = ?, author = ?, html_url = ?, state = ?, priority_weight = ?, priority_label = ?,
			depends_on_json = ?, author_push_count = ?, conflict_check_count = ?,
			branch_update_count = ?, batch_id = ?, force_serial = ?, eject_category = ?, merged_by_queue = ?,
			last_error = ?, last_error_key = ?, last_error_params_json = ?, last_ci_summary = ?, last_ci_summary_key = ?, last_ci_summary_params_json = ?, last_ci_url = ?, merge_attempt_method = ?,
			promoted_at = ?, ci_started_at = ?, completed_at = ?,
			state_entered_at = ?, updated_at = ?, ci_observation_json = ?
		WHERE id = ?`,
		item.BaseBranch, item.HeadBranch, item.HeadSHA, item.BaseSHA, item.BotUpdatedSHA,
		item.Title, item.Author, item.HTMLURL, string(item.State), item.PriorityWeight, item.PriorityLabel,
		depsJSON, item.AuthorPushCount, item.ConflictCheckCount,
		item.BranchUpdateCount, nullIfEmpty(item.BatchID), boolToInt(item.ForceSerial), string(item.EjectCategory), boolToInt(item.MergedByQueue),
		item.LastError, item.LastErrorKey, domain.EncodeMessageParamsJSON(item.LastErrorParams), item.LastCISummary, item.LastCISummaryKey, domain.EncodeMessageParamsJSON(item.LastCISummaryParams), item.LastCIURL, item.MergeAttemptMethod,
		formatOptionalTime(item.PromotedAt), formatOptionalTime(item.CIStartedAt), formatOptionalTime(item.CompletedAt),
		formatTime(item.StateEnteredAt), formatTime(item.UpdatedAt), marshalCIObservation(item.CIObservation), item.ID)
	if err != nil && (strings.Contains(err.Error(), "idx_queue_items_single_active") ||
		strings.Contains(err.Error(), "queue_items.repo_full_name, queue_items.base_branch")) {
		return domain.ErrActiveHeadExists
	}
	return err
}

// ListTerminalQueueItems returns paginated completed, ejected, or removed queue items.
func (s *Store) ListTerminalQueueItems(ctx context.Context, filter store.HistoryFilter) ([]domain.QueueItem, int, error) {
	repoFullName := strings.TrimSpace(filter.RepoFullName)
	state := strings.TrimSpace(filter.State)
	var total int
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(1) FROM queue_items
		WHERE state IN `+terminalStatesSQL+`
		  AND (? = '' OR lower(repo_full_name) = lower(?))
		  AND (? = '' OR state = ?)`,
		repoFullName, repoFullName, state, state,
	).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := filter.Limit
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+queueItemSelectCols+`
		FROM queue_items
		WHERE state IN `+terminalStatesSQL+`
		  AND (? = '' OR lower(repo_full_name) = lower(?))
		  AND (? = '' OR state = ?)
		ORDER BY COALESCE(NULLIF(completed_at, ''), updated_at) DESC, id DESC
		LIMIT ? OFFSET ?`,
		repoFullName, repoFullName, state, state, limit, offset,
	)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	items, err := scanQueueItems(rows)
	return items, total, err
}

// ListCompletedItemsSince returns terminal queue items completed on or after since.
func (s *Store) ListCompletedItemsSince(ctx context.Context, since *time.Time, repoFullName string) ([]domain.QueueItem, error) {
	sinceStr := ""
	if since != nil {
		sinceStr = formatTime(since.UTC())
	}
	repo := strings.TrimSpace(repoFullName)
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+queueItemSelectCols+`
		FROM queue_items
		WHERE state IN `+terminalStatesSQL+`
		  AND (? = '' OR COALESCE(NULLIF(completed_at, ''), updated_at) >= ?)
		  AND (? = '' OR lower(repo_full_name) = lower(?))
		ORDER BY COALESCE(NULLIF(completed_at, ''), updated_at) ASC, id ASC`,
		sinceStr, sinceStr, repo, repo,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanQueueItems(rows)
}

func scanQueueItems(rows *sql.Rows) ([]domain.QueueItem, error) {
	items := make([]domain.QueueItem, 0)
	for rows.Next() {
		var it domain.QueueItem
		var batchID sql.NullString
		var stateStr, depsRaw, ejectCat, errParamsRaw, ciSumParamsRaw, enqAt, promAt, ciAt, compAt, stateAt, updAt, ciRaw string
		var forceSerialInt, mergedByQueueInt int
		if err := rows.Scan(
			&it.ID, &it.RepoFullName, &it.PRNumber, &it.BaseBranch, &it.HeadBranch, &it.HeadSHA, &it.BaseSHA, &it.BotUpdatedSHA,
			&it.Title, &it.Author, &it.HTMLURL, &stateStr, &it.PriorityWeight, &it.PriorityLabel, &depsRaw,
			&it.AuthorPushCount, &it.ConflictCheckCount, &it.BranchUpdateCount, &batchID, &forceSerialInt, &ejectCat, &mergedByQueueInt,
			&it.LastError, &it.LastErrorKey, &errParamsRaw, &it.LastCISummary, &it.LastCISummaryKey, &ciSumParamsRaw, &it.LastCIURL, &it.MergeAttemptMethod,
			&enqAt, &promAt, &ciAt, &compAt, &stateAt, &updAt, &ciRaw,
		); err != nil {
			return nil, err
		}
		it.LastErrorParams = domain.DecodeMessageParamsJSON(errParamsRaw)
		it.LastCISummaryParams = domain.DecodeMessageParamsJSON(ciSumParamsRaw)
		it.BatchID = batchID.String
		it.State = domain.QueueState(stateStr)
		it.ForceSerial = forceSerialInt != 0
		it.EjectCategory = domain.EjectCategory(ejectCat)
		it.MergedByQueue = mergedByQueueInt != 0
		_ = json.Unmarshal([]byte(depsRaw), &it.DependsOn)
		if it.DependsOn == nil {
			it.DependsOn = []int{}
		}
		it.EnqueuedAt = parseTime(enqAt)
		it.PromotedAt = parseOptionalTime(promAt)
		it.CIStartedAt = parseOptionalTime(ciAt)
		it.CompletedAt = parseOptionalTime(compAt)
		it.StateEnteredAt = parseTime(stateAt)
		it.UpdatedAt = parseTime(updAt)
		_ = json.Unmarshal([]byte(ciRaw), &it.CIObservation)
		items = append(items, it)
	}
	return items, rows.Err()
}
