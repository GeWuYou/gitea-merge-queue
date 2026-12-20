package sqlite

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/store"
	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// Store implements store.Store backed by pure-Go SQLite in WAL mode.
type Store struct {
	db *sql.DB
}

var _ store.Store = (*Store)(nil)
var _ store.KnownRepoChangeTracker = (*Store)(nil)

// Open initializes the SQLite database, enables WAL & foreign keys, and runs forward-only migrations.
func Open(ctx context.Context, dbPath string) (*Store, error) {
	if dbPath != ":memory:" && !strings.HasPrefix(dbPath, "file:") {
		if dir := filepath.Dir(dbPath); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o750); err != nil {
				return nil, fmt.Errorf("create sqlite directory %s: %w", dir, err)
			}
		}
	}
	dsn := dbPath
	if !strings.Contains(dsn, "?") {
		dsn += "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_pragma=synchronous(NORMAL)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// Serializing connections eliminates SQLITE_BUSY under concurrent webhook + reconciler goroutines.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	s := &Store{db: db}
	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate sqlite: %w", err)
	}
	return s, nil
}

func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		return err
	}
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		return err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		version := entry.Name()
		var exists int
		err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM schema_migrations WHERE version = ?`, version).Scan(&exists)
		if err != nil {
			return err
		}
		if exists > 0 {
			continue
		}
		raw, err := migrationsFS.ReadFile("migrations/" + version)
		if err != nil {
			return err
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, string(raw)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply migration %s: %w", version, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`, version, formatTime(time.Now().UTC())); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }
func (s *Store) Close() error                   { return s.db.Close() }

// Backup creates a consistent WAL-safe SQLite snapshot at destPath using VACUUM INTO.
func (s *Store) Backup(ctx context.Context, destPath string) error {
	clean := filepath.Clean(strings.TrimSpace(destPath))
	if clean == "" || clean == "." {
		return errors.New("backup destination path is required")
	}
	if err := os.MkdirAll(filepath.Dir(clean), 0o750); err != nil {
		return fmt.Errorf("create backup directory: %w", err)
	}
	if err := os.Remove(clean); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("clear existing backup file: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, clean); err != nil {
		return fmt.Errorf("sqlite vacuum backup: %w", err)
	}
	return nil
}

func (s *Store) HasGlobalPolicy(ctx context.Context) (bool, error) {
	var cnt int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM global_policy WHERE id = 1`).Scan(&cnt)
	return cnt > 0, err
}

func (s *Store) GetGlobalPolicy(ctx context.Context) (domain.GlobalPolicy, error) {
	var version int
	var raw, updatedAt string
	err := s.db.QueryRowContext(ctx, `SELECT version, policy_json, updated_at FROM global_policy WHERE id = 1`).Scan(&version, &raw, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.DefaultGlobalPolicy(), nil
	}
	if err != nil {
		return domain.GlobalPolicy{}, err
	}
	p := domain.DefaultGlobalPolicy()
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return domain.GlobalPolicy{}, fmt.Errorf("unmarshal global policy: %w", err)
	}
	if strings.TrimSpace(p.EnrollmentMode) == "" {
		p.EnrollmentMode = "label"
	}
	if p.HoldLabels == nil {
		p.HoldLabels = []string{}
	}
	p.Version = version
	p.UpdatedAt = parseTime(updatedAt)
	return p, nil
}

func (s *Store) SeedGlobalPolicy(ctx context.Context, p domain.GlobalPolicy) error {
	exists, err := s.HasGlobalPolicy(ctx)
	if err != nil || exists {
		return err
	}
	p.Version = 1
	now := time.Now().UTC()
	p.UpdatedAt = now
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO global_policy (id, version, policy_json, updated_at) VALUES (1, 1, ?, ?)`,
		string(raw), formatTime(now))
	return err
}

func (s *Store) SaveGlobalPolicy(ctx context.Context, p domain.GlobalPolicy, expectedVersion int) (domain.GlobalPolicy, error) {
	if err := p.Validate(); err != nil {
		return domain.GlobalPolicy{}, err
	}
	now := time.Now().UTC()
	nextVersion := expectedVersion + 1
	p.Version = nextVersion
	p.UpdatedAt = now
	raw, err := json.Marshal(p)
	if err != nil {
		return domain.GlobalPolicy{}, err
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE global_policy SET version = ?, policy_json = ?, updated_at = ? WHERE id = 1 AND version = ?`,
		nextVersion, string(raw), formatTime(now), expectedVersion)
	if err != nil {
		return domain.GlobalPolicy{}, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return domain.GlobalPolicy{}, err
	}
	if affected == 0 {
		exists, existsErr := s.HasGlobalPolicy(ctx)
		if existsErr != nil {
			return domain.GlobalPolicy{}, existsErr
		}
		if !exists && expectedVersion == 0 {
			p.Version = 1
			raw, _ = json.Marshal(p)
			_, err = s.db.ExecContext(ctx,
				`INSERT INTO global_policy (id, version, policy_json, updated_at) VALUES (1, 1, ?, ?)`,
				string(raw), formatTime(now))
			return p, err
		}
		return domain.GlobalPolicy{}, domain.ErrVersionConflict
	}
	return p, nil
}

func (s *Store) ListRunnerPools(ctx context.Context) ([]domain.RunnerPool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name, max_active, repo_patterns_json, enabled, updated_at FROM runner_pools ORDER BY name ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	pools := make([]domain.RunnerPool, 0)
	for rows.Next() {
		var p domain.RunnerPool
		var patternsRaw, updatedAt string
		var enabledInt int
		if err := rows.Scan(&p.Name, &p.MaxActive, &patternsRaw, &enabledInt, &updatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(patternsRaw), &p.RepoPatterns)
		if p.RepoPatterns == nil {
			p.RepoPatterns = []string{}
		}
		p.Enabled = enabledInt != 0
		p.UpdatedAt = parseTime(updatedAt)
		pools = append(pools, p)
	}
	return pools, rows.Err()
}

func (s *Store) UpsertRunnerPool(ctx context.Context, pool domain.RunnerPool) (domain.RunnerPool, error) {
	if err := pool.Validate(); err != nil {
		return domain.RunnerPool{}, err
	}
	if pool.RepoPatterns == nil {
		pool.RepoPatterns = []string{}
	}
	now := time.Now().UTC()
	pool.UpdatedAt = now
	patternsRaw, err := json.Marshal(pool.RepoPatterns)
	if err != nil {
		return domain.RunnerPool{}, err
	}
	enabledInt := 0
	if pool.Enabled {
		enabledInt = 1
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO runner_pools (name, max_active, repo_patterns_json, enabled, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(name) DO UPDATE SET
			max_active = excluded.max_active,
			repo_patterns_json = excluded.repo_patterns_json,
			enabled = excluded.enabled,
			updated_at = excluded.updated_at`,
		pool.Name, pool.MaxActive, string(patternsRaw), enabledInt, formatTime(now))
	return pool, err
}

func (s *Store) DeleteRunnerPool(ctx context.Context, name string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM runner_pools WHERE name = ?`, name)
	return err
}

func (s *Store) ListRepoOverrides(ctx context.Context) ([]domain.RepoOverride, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT repo_full_name, paused, override_json, updated_at FROM repo_overrides ORDER BY repo_full_name ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]domain.RepoOverride, 0)
	for rows.Next() {
		var name, raw, updatedAt string
		var pausedInt int
		if err := rows.Scan(&name, &pausedInt, &raw, &updatedAt); err != nil {
			return nil, err
		}
		var o domain.RepoOverride
		if err := json.Unmarshal([]byte(raw), &o); err != nil {
			return nil, err
		}
		o.RepoFullName = name
		o.Paused = pausedInt != 0
		o.UpdatedAt = parseTime(updatedAt)
		out = append(out, o)
	}
	return out, rows.Err()
}

func (s *Store) GetRepoOverride(ctx context.Context, repoFullName string) (*domain.RepoOverride, error) {
	var raw, updatedAt string
	var pausedInt int
	err := s.db.QueryRowContext(ctx,
		`SELECT paused, override_json, updated_at FROM repo_overrides WHERE lower(repo_full_name) = lower(?)`,
		repoFullName).Scan(&pausedInt, &raw, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var o domain.RepoOverride
	if err := json.Unmarshal([]byte(raw), &o); err != nil {
		return nil, err
	}
	o.RepoFullName = repoFullName
	o.Paused = pausedInt != 0
	o.UpdatedAt = parseTime(updatedAt)
	return &o, nil
}

func (s *Store) UpsertRepoOverride(ctx context.Context, override domain.RepoOverride) (domain.RepoOverride, error) {
	if err := override.Validate(); err != nil {
		return domain.RepoOverride{}, err
	}
	now := time.Now().UTC()
	override.UpdatedAt = now
	raw, err := json.Marshal(override)
	if err != nil {
		return domain.RepoOverride{}, err
	}
	pausedInt := 0
	if override.Paused {
		pausedInt = 1
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO repo_overrides (repo_full_name, paused, override_json, updated_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(repo_full_name) DO UPDATE SET
			paused = excluded.paused,
			override_json = excluded.override_json,
			updated_at = excluded.updated_at`,
		override.RepoFullName, pausedInt, string(raw), formatTime(now))
	return override, err
}

func (s *Store) DeleteRepoOverride(ctx context.Context, repoFullName string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM repo_overrides WHERE lower(repo_full_name) = lower(?)`, repoFullName)
	return err
}

const openStatesSQL = `('QUEUED', 'WAITING_DEP', 'CHECKING_HEAD', 'UPDATING', 'AUTO_RESOLVE', 'WAITING_CI', 'MERGING')`
const terminalStatesSQL = `('MERGED', 'EJECTED', 'REMOVED')`
const queueItemSelectCols = `id, repo_full_name, pr_number, base_branch, head_branch, head_sha, base_sha, bot_updated_sha,
       title, author, html_url, state, priority_weight, priority_label, depends_on_json,
       author_push_count, conflict_check_count, branch_update_count, batch_id, force_serial, eject_category, merged_by_queue,
       last_error, last_ci_summary, last_ci_url, merge_attempt_method,
       enqueued_at, promoted_at, ci_started_at, completed_at, state_entered_at, updated_at, ci_observation_json`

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
	depsJSON := marshalInts(item.DependsOn)
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO queue_items (
			repo_full_name, pr_number, base_branch, head_branch, head_sha, base_sha, bot_updated_sha,
			title, author, html_url, state, priority_weight, priority_label, depends_on_json,
			author_push_count, conflict_check_count, branch_update_count, batch_id, force_serial, eject_category, merged_by_queue,
			last_error, last_ci_summary, last_ci_url, merge_attempt_method,
			enqueued_at, promoted_at, ci_started_at, completed_at, state_entered_at, updated_at, ci_observation_json
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		item.RepoFullName, item.PRNumber, item.BaseBranch, item.HeadBranch, item.HeadSHA, item.BaseSHA, item.BotUpdatedSHA,
		item.Title, item.Author, item.HTMLURL, string(item.State), item.PriorityWeight, item.PriorityLabel, depsJSON,
		item.AuthorPushCount, item.ConflictCheckCount, item.BranchUpdateCount, item.BatchID, boolToInt(item.ForceSerial), string(item.EjectCategory), boolToInt(item.MergedByQueue),
		item.LastError, item.LastCISummary, item.LastCIURL, item.MergeAttemptMethod,
		formatTime(item.EnqueuedAt), formatOptionalTime(item.PromotedAt), formatOptionalTime(item.CIStartedAt), formatOptionalTime(item.CompletedAt), formatTime(item.StateEnteredAt), formatTime(item.UpdatedAt), marshalCIObservation(item.CIObservation))
	if err != nil {
		if strings.Contains(err.Error(), "idx_queue_items_single_active") ||
			strings.Contains(err.Error(), "queue_items.repo_full_name, queue_items.base_branch") {
			return domain.QueueItem{}, domain.ErrActiveHeadExists
		}
		return domain.QueueItem{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return domain.QueueItem{}, err
	}
	item.ID = id
	return item, nil
}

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
			last_error = ?, last_ci_summary = ?, last_ci_url = ?, merge_attempt_method = ?,
			promoted_at = ?, ci_started_at = ?, completed_at = ?,
			state_entered_at = ?, updated_at = ?, ci_observation_json = ?
		WHERE id = ?`,
		item.BaseBranch, item.HeadBranch, item.HeadSHA, item.BaseSHA, item.BotUpdatedSHA,
		item.Title, item.Author, item.HTMLURL, string(item.State), item.PriorityWeight, item.PriorityLabel,
		depsJSON, item.AuthorPushCount, item.ConflictCheckCount,
		item.BranchUpdateCount, item.BatchID, boolToInt(item.ForceSerial), string(item.EjectCategory), boolToInt(item.MergedByQueue),
		item.LastError, item.LastCISummary, item.LastCIURL, item.MergeAttemptMethod,
		formatOptionalTime(item.PromotedAt), formatOptionalTime(item.CIStartedAt), formatOptionalTime(item.CompletedAt),
		formatTime(item.StateEnteredAt), formatTime(item.UpdatedAt), marshalCIObservation(item.CIObservation), item.ID)
	if err != nil && (strings.Contains(err.Error(), "idx_queue_items_single_active") ||
		strings.Contains(err.Error(), "queue_items.repo_full_name, queue_items.base_branch")) {
		return domain.ErrActiveHeadExists
	}
	return err
}

func (s *Store) ListTerminalQueueItems(ctx context.Context, filter store.HistoryFilter) ([]domain.QueueItem, int, error) {
	conds := []string{"state IN " + terminalStatesSQL}
	var args []any
	if strings.TrimSpace(filter.RepoFullName) != "" {
		conds = append(conds, "lower(repo_full_name) = lower(?)")
		args = append(args, strings.TrimSpace(filter.RepoFullName))
	}
	if strings.TrimSpace(filter.State) != "" {
		conds = append(conds, "state = ?")
		args = append(args, strings.TrimSpace(filter.State))
	}
	where := "WHERE " + strings.Join(conds, " AND ")
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM queue_items `+where, args...).Scan(&total); err != nil {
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
	queryArgs := append(append([]any{}, args...), limit, offset)
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+queueItemSelectCols+`
		FROM queue_items `+where+`
		ORDER BY COALESCE(NULLIF(completed_at, ''), updated_at) DESC, id DESC
		LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	items, err := scanQueueItems(rows)
	return items, total, err
}

func (s *Store) ListCompletedItemsSince(ctx context.Context, since *time.Time, repoFullName string) ([]domain.QueueItem, error) {
	conds := []string{"state IN " + terminalStatesSQL}
	var args []any
	if since != nil {
		conds = append(conds, "COALESCE(NULLIF(completed_at, ''), updated_at) >= ?")
		args = append(args, formatTime(since.UTC()))
	}
	if strings.TrimSpace(repoFullName) != "" {
		conds = append(conds, "lower(repo_full_name) = lower(?)")
		args = append(args, strings.TrimSpace(repoFullName))
	}
	where := "WHERE " + strings.Join(conds, " AND ")
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+queueItemSelectCols+`
		FROM queue_items `+where+`
		ORDER BY COALESCE(NULLIF(completed_at, ''), updated_at) ASC, id ASC`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanQueueItems(rows)
}

func (s *Store) CountEventsSince(ctx context.Context, kind string, since time.Time) (int, error) {
	var cnt int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM audit_events WHERE kind = ? AND created_at >= ?`,
		kind, formatTime(since.UTC())).Scan(&cnt)
	return cnt, err
}

func (s *Store) AppendEvent(ctx context.Context, ev domain.AuditEvent) error {
	if ev.CreatedAt.IsZero() {
		ev.CreatedAt = time.Now().UTC()
	}
	if ev.DetailsJSON == "" {
		ev.DetailsJSON = "{}"
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO audit_events (repo_full_name, pr_number, kind, from_state, to_state, head_sha, actor, message, details_json, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ev.RepoFullName, ev.PRNumber, ev.Kind, ev.FromState, ev.ToState, ev.HeadSHA, ev.Actor, ev.Message, ev.DetailsJSON, formatTime(ev.CreatedAt))
	return err
}

func (s *Store) ListEvents(ctx context.Context, filter store.EventFilter) ([]domain.AuditEvent, int, error) {
	var conds []string
	var args []any
	if repo := strings.TrimSpace(filter.RepoFullName); repo != "" {
		if strings.Contains(repo, "/") {
			conds = append(conds, "repo_full_name COLLATE NOCASE = ?")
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
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	queryArgs := append(append([]any{}, args...), limit, offset)
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, repo_full_name, pr_number, kind, from_state, to_state, head_sha, actor, message, details_json, created_at
		FROM audit_events `+where+`
		ORDER BY id DESC
		LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	events := make([]domain.AuditEvent, 0)
	for rows.Next() {
		var ev domain.AuditEvent
		var createdAt string
		if err := rows.Scan(&ev.ID, &ev.RepoFullName, &ev.PRNumber, &ev.Kind, &ev.FromState, &ev.ToState, &ev.HeadSHA, &ev.Actor, &ev.Message, &ev.DetailsJSON, &createdAt); err != nil {
			return nil, 0, err
		}
		ev.CreatedAt = parseTime(createdAt)
		events = append(events, ev)
	}
	return events, total, rows.Err()
}

func (s *Store) ListAnalyticsEvents(ctx context.Context, since *time.Time, repoFullName string) ([]domain.AuditEvent, error) {
	var conds []string
	var args []any
	if since != nil {
		conds = append(conds, "created_at >= ?")
		args = append(args, formatTime(since.UTC()))
	}
	if strings.TrimSpace(repoFullName) != "" {
		conds = append(conds, "lower(repo_full_name) = lower(?)")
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

func (s *Store) GetWebhookStats(ctx context.Context, since time.Time) (domain.WebhookStats, error) {
	var st domain.WebhookStats
	rows, err := s.db.QueryContext(ctx, `
		SELECT outcome, COUNT(1)
		FROM webhook_deliveries
		WHERE created_at >= ?
		GROUP BY outcome`, formatTime(since.UTC()))
	if err != nil {
		return st, err
	}
	for rows.Next() {
		var outcome string
		var cnt int
		if err := rows.Scan(&outcome, &cnt); err != nil {
			_ = rows.Close()
			return st, err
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
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return st, err
	}
	_ = rows.Close()

	var lastEvent, lastRepo, lastOutcome, lastAt string
	err = s.db.QueryRowContext(ctx, `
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

func (s *Store) PruneWebhookDeliveries(ctx context.Context, before time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM webhook_deliveries WHERE created_at < ?`, formatTime(before.UTC()))
	return err
}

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

func scanQueueItems(rows *sql.Rows) ([]domain.QueueItem, error) {
	items := make([]domain.QueueItem, 0)
	for rows.Next() {
		var it domain.QueueItem
		var stateStr, depsRaw, ejectCat, enqAt, promAt, ciAt, compAt, stateAt, updAt, ciRaw string
		var forceSerialInt, mergedByQueueInt int
		if err := rows.Scan(
			&it.ID, &it.RepoFullName, &it.PRNumber, &it.BaseBranch, &it.HeadBranch, &it.HeadSHA, &it.BaseSHA, &it.BotUpdatedSHA,
			&it.Title, &it.Author, &it.HTMLURL, &stateStr, &it.PriorityWeight, &it.PriorityLabel, &depsRaw,
			&it.AuthorPushCount, &it.ConflictCheckCount, &it.BranchUpdateCount, &it.BatchID, &forceSerialInt, &ejectCat, &mergedByQueueInt,
			&it.LastError, &it.LastCISummary, &it.LastCIURL, &it.MergeAttemptMethod,
			&enqAt, &promAt, &ciAt, &compAt, &stateAt, &updAt, &ciRaw,
		); err != nil {
			return nil, err
		}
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

func marshalCIObservation(obs domain.CIObservation) string {
	if obs.Reason == "" {
		return ""
	}
	b, _ := json.Marshal(obs)
	return string(b)
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func formatOptionalTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return formatTime(t)
}

func parseOptionalTime(s string) time.Time {
	if strings.TrimSpace(s) == "" {
		return time.Time{}
	}
	return parseTime(s)
}

func marshalInts(v []int) string {
	if len(v) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t, _ = time.Parse(time.RFC3339, s)
	}
	return t
}
