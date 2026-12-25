package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/businessid"
	"github.com/GeWuYou/mergerail/internal/domain"
)

const activeBatchStatesSQL = `('BUILDING', 'WAITING_CI', 'MERGING')`
const batchSelectCols = `id, repo_full_name, base_branch, lane, base_sha, parent_batch_id, train_position, initial_train_position,
       candidate_kind, bisect_parent_id, bisect_side, bisect_depth,
       batch_branch, batch_pr_number, batch_pr_url,
       batch_head_sha, state, member_prs_json, member_commits_json,
       last_error, last_error_key, last_error_params_json, last_ci_summary, last_ci_summary_key, last_ci_summary_params_json, last_ci_url,
       created_at, state_entered_at, updated_at, completed_at, ci_observation_json`

// CreateBatch inserts a new speculative queue batch record.
func (s *Store) CreateBatch(ctx context.Context, batch domain.QueueBatch) (domain.QueueBatch, error) {
	now := time.Now().UTC()
	if batch.CreatedAt.IsZero() {
		batch.CreatedAt = now
	}
	if batch.StateEnteredAt.IsZero() {
		batch.StateEnteredAt = now
	}
	batch.UpdatedAt = now
	if strings.TrimSpace(batch.ID) == "" {
		newID, idErr := businessid.New()
		if idErr != nil {
			return domain.QueueBatch{}, idErr
		}
		batch.ID = newID
	}
	if batch.CandidateKind == "" {
		batch.CandidateKind = domain.CandidateKindBatch
	}
	membersJSON := marshalInts(batch.MemberPRs)
	commitsJSON := marshalIntStringMap(batch.MemberCommits)

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO queue_batches (
			id, repo_full_name, base_branch, lane, base_sha, parent_batch_id, train_position, initial_train_position,
			candidate_kind, bisect_parent_id, bisect_side, bisect_depth,
			batch_branch, batch_pr_number, batch_pr_url,
			batch_head_sha, state, member_prs_json, member_commits_json,
			last_error, last_error_key, last_error_params_json, last_ci_summary, last_ci_summary_key, last_ci_summary_params_json, last_ci_url,
			created_at, state_entered_at, updated_at, completed_at, ci_observation_json
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		batch.ID, batch.RepoFullName, batch.BaseBranch, batch.Lane, batch.BaseSHA, nullIfEmpty(batch.ParentBatchID), batch.TrainPosition, batch.InitialTrainPosition,
		string(batch.CandidateKind), batch.BisectParentID, batch.BisectSide, batch.BisectDepth,
		batch.BatchBranch, batch.BatchPRNumber, batch.BatchPRURL,
		batch.BatchHeadSHA, string(batch.State), membersJSON, commitsJSON,
		batch.LastError, batch.LastErrorKey, domain.EncodeMessageParamsJSON(batch.LastErrorParams), batch.LastCISummary, batch.LastCISummaryKey, domain.EncodeMessageParamsJSON(batch.LastCISummaryParams), batch.LastCIURL,
		formatTime(batch.CreatedAt), formatTime(batch.StateEnteredAt), formatTime(batch.UpdatedAt), formatOptionalTime(batch.CompletedAt), marshalCIObservation(batch.CIObservation))
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "UNIQUE constraint failed: queue_batches.") ||
			strings.Contains(msg, "idx_queue_batches_active_pos") ||
			strings.Contains(msg, "idx_queue_batches_single_active") {
			return domain.QueueBatch{}, domain.ErrActiveHeadExists
		}
		return domain.QueueBatch{}, err
	}
	return batch, nil
}

// UpdateBatch persists mutable fields for an existing queue batch.
func (s *Store) UpdateBatch(ctx context.Context, batch domain.QueueBatch) error {
	if batch.UpdatedAt.IsZero() {
		batch.UpdatedAt = time.Now().UTC()
	}
	if batch.CandidateKind == "" {
		batch.CandidateKind = domain.CandidateKindBatch
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE queue_batches SET
			lane = ?, base_sha = ?, parent_batch_id = ?, train_position = ?,
			candidate_kind = ?, bisect_parent_id = ?, bisect_side = ?, bisect_depth = ?,
			batch_branch = ?, batch_pr_number = ?, batch_pr_url = ?,
			batch_head_sha = ?, state = ?, member_prs_json = ?, member_commits_json = ?,
			last_error = ?, last_error_key = ?, last_error_params_json = ?, last_ci_summary = ?, last_ci_summary_key = ?, last_ci_summary_params_json = ?, last_ci_url = ?,
			state_entered_at = ?, updated_at = ?, completed_at = ?, ci_observation_json = ?
		WHERE id = ?`,
		batch.Lane, batch.BaseSHA, nullIfEmpty(batch.ParentBatchID), batch.TrainPosition,
		string(batch.CandidateKind), batch.BisectParentID, batch.BisectSide, batch.BisectDepth,
		batch.BatchBranch, batch.BatchPRNumber, batch.BatchPRURL,
		batch.BatchHeadSHA, string(batch.State), marshalInts(batch.MemberPRs), marshalIntStringMap(batch.MemberCommits),
		batch.LastError, batch.LastErrorKey, domain.EncodeMessageParamsJSON(batch.LastErrorParams), batch.LastCISummary, batch.LastCISummaryKey, domain.EncodeMessageParamsJSON(batch.LastCISummaryParams), batch.LastCIURL,
		formatTime(batch.StateEnteredAt), formatTime(batch.UpdatedAt), formatOptionalTime(batch.CompletedAt), marshalCIObservation(batch.CIObservation), batch.ID)
	return err
}

// GetActiveBatch returns the lead active batch for a repository and base branch, or nil if none exists.
func (s *Store) GetActiveBatch(ctx context.Context, repoFullName, baseBranch string) (*domain.QueueBatch, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+batchSelectCols+`
		FROM queue_batches
		WHERE repo_full_name = ? COLLATE NOCASE AND base_branch = ? AND state IN `+activeBatchStatesSQL+`
		ORDER BY train_position ASC, id ASC
		LIMIT 1`, repoFullName, baseBranch)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	list, err := scanBatches(rows)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

// ListActiveBatches returns all currently active batches across all repositories.
func (s *Store) ListActiveBatches(ctx context.Context) ([]domain.QueueBatch, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+batchSelectCols+`
		FROM queue_batches
		WHERE state IN `+activeBatchStatesSQL+`
		ORDER BY train_position ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanBatches(rows)
}

// ListActiveBatchesByRepo returns all currently active batches for a single repository.
func (s *Store) ListActiveBatchesByRepo(ctx context.Context, repoFullName string) ([]domain.QueueBatch, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+batchSelectCols+`
		FROM queue_batches
		WHERE repo_full_name = ? COLLATE NOCASE AND state IN `+activeBatchStatesSQL+`
		ORDER BY train_position ASC, id ASC`, repoFullName)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanBatches(rows)
}

// ListBatchesSince returns queue batches created on or after since, optionally filtered by repository.
func (s *Store) ListBatchesSince(ctx context.Context, since *time.Time, repoFullName string) ([]domain.QueueBatch, error) {
	sinceStr := ""
	if since != nil && !since.IsZero() {
		sinceStr = formatTime(since.UTC())
	}
	repoFilter := strings.TrimSpace(repoFullName)
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+batchSelectCols+`
		FROM queue_batches
		WHERE (? = '' OR created_at >= ?)
		  AND (? = '' OR repo_full_name = ? COLLATE NOCASE)
		ORDER BY id ASC`,
		sinceStr, sinceStr, repoFilter, repoFilter)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanBatches(rows)
}

func scanBatches(rows *sql.Rows) ([]domain.QueueBatch, error) {
	out := make([]domain.QueueBatch, 0)
	for rows.Next() {
		var b domain.QueueBatch
		var parentBatchID sql.NullString
		var candidateKindStr, stateStr, membersRaw, commitsRaw, errParamsRaw, ciSumParamsRaw, createdAt, enteredAt, updatedAt, completedAt, ciRaw string
		if err := rows.Scan(
			&b.ID, &b.RepoFullName, &b.BaseBranch, &b.Lane, &b.BaseSHA, &parentBatchID, &b.TrainPosition, &b.InitialTrainPosition,
			&candidateKindStr, &b.BisectParentID, &b.BisectSide, &b.BisectDepth,
			&b.BatchBranch, &b.BatchPRNumber, &b.BatchPRURL,
			&b.BatchHeadSHA, &stateStr, &membersRaw, &commitsRaw,
			&b.LastError, &b.LastErrorKey, &errParamsRaw, &b.LastCISummary, &b.LastCISummaryKey, &ciSumParamsRaw, &b.LastCIURL,
			&createdAt, &enteredAt, &updatedAt, &completedAt, &ciRaw,
		); err != nil {
			return nil, err
		}
		b.CandidateKind = domain.CandidateKind(candidateKindStr)
		b.LastErrorParams = domain.DecodeMessageParamsJSON(errParamsRaw)
		b.LastCISummaryParams = domain.DecodeMessageParamsJSON(ciSumParamsRaw)
		b.ParentBatchID = parentBatchID.String
		b.State = domain.BatchState(stateStr)
		_ = json.Unmarshal([]byte(membersRaw), &b.MemberPRs)
		if b.MemberPRs == nil {
			b.MemberPRs = []int{}
		}
		b.MemberCommits = unmarshalIntStringMap(commitsRaw)
		b.CreatedAt = parseTime(createdAt)
		b.StateEnteredAt = parseTime(enteredAt)
		b.UpdatedAt = parseTime(updatedAt)
		b.CompletedAt = parseOptionalTime(completedAt)
		_ = json.Unmarshal([]byte(ciRaw), &b.CIObservation)
		out = append(out, b)
	}
	return out, rows.Err()
}

func marshalIntStringMap(m map[int]string) string {
	if len(m) == 0 {
		return "{}"
	}
	strMap := make(map[string]string, len(m))
	for k, v := range m {
		strMap[strconv.Itoa(k)] = v
	}
	b, _ := json.Marshal(strMap)
	return string(b)
}

func unmarshalIntStringMap(raw string) map[int]string {
	if strings.TrimSpace(raw) == "" {
		return map[int]string{}
	}
	var strMap map[string]string
	if err := json.Unmarshal([]byte(raw), &strMap); err != nil {
		return map[int]string{}
	}
	out := make(map[int]string, len(strMap))
	for k, v := range strMap {
		if n, err := strconv.Atoi(k); err == nil {
			out[n] = v
		}
	}
	return out
}
