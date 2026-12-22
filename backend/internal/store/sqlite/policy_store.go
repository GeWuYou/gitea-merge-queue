package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
)

// HasGlobalPolicy reports whether a global policy row has been persisted.
func (s *Store) HasGlobalPolicy(ctx context.Context) (bool, error) {
	var cnt int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM global_policy WHERE id = 1`).Scan(&cnt)
	return cnt > 0, err
}

// GetGlobalPolicy returns the stored global policy or the default policy when unseeded.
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
	if p.BotAuthors == nil {
		p.BotAuthors = []string{}
	}
	if p.AuthorPriorityWeights == nil {
		p.AuthorPriorityWeights = map[string]int{}
	}
	p.Version = version
	p.UpdatedAt = parseTime(updatedAt)
	return p, nil
}

// SeedGlobalPolicy inserts the initial global policy row if none exists yet.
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

// SaveGlobalPolicy persists a validated global policy using optimistic concurrency control.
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

// ListRunnerPools returns all configured runner pools ordered by name.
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

// UpsertRunnerPool validates and saves a runner pool configuration.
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

// DeleteRunnerPool removes a runner pool by name.
func (s *Store) DeleteRunnerPool(ctx context.Context, name string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM runner_pools WHERE name = ?`, name)
	return err
}

// ListRepoOverrides returns all per-repository policy overrides ordered by repository name.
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

// GetRepoOverride fetches a per-repository policy override by full name (case-insensitive).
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

// UpsertRepoOverride validates and persists a per-repository policy override.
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

// DeleteRepoOverride removes a per-repository policy override by full name.
func (s *Store) DeleteRepoOverride(ctx context.Context, repoFullName string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM repo_overrides WHERE lower(repo_full_name) = lower(?)`, repoFullName)
	return err
}
