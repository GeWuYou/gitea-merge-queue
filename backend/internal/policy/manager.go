// Package policy manages layered global, repository, and runner-pool merge queue policies.
package policy

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/GeWuYou/mergerail/internal/config"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/store"
)

// OnChangeFunc is invoked asynchronously after any live policy mutation.
type OnChangeFunc func()

// Manager owns hot-reloadable runtime policy (Global -> Repo TOML -> Live DB Override) and Runner Pools.
type Manager struct {
	store      store.Store
	forge      forge.Client
	repoCache  *repoConfigCache
	onChangeMu sync.RWMutex
	onChange   []OnChangeFunc

	mu        sync.RWMutex
	global    domain.GlobalPolicy
	pools     []domain.RunnerPool
	overrides map[string]domain.RepoOverride
}

// NewManager initializes the runtime policy manager, seeding from optional bootstrap config on first boot.
func NewManager(ctx context.Context, st store.Store, fc forge.Client, bootstrap *config.BootstrapPolicy) (*Manager, error) {
	m := &Manager{
		store:     st,
		forge:     fc,
		repoCache: newRepoConfigCache(60 * time.Second),
		overrides: make(map[string]domain.RepoOverride),
	}
	if err := m.seedIfEmpty(ctx, bootstrap); err != nil {
		return nil, err
	}
	if err := m.Reload(ctx); err != nil {
		return nil, err
	}
	return m, nil
}

// Subscribe registers a callback invoked whenever policies or pools change.
func (m *Manager) Subscribe(fn OnChangeFunc) {
	m.onChangeMu.Lock()
	m.onChange = append(m.onChange, fn)
	m.onChangeMu.Unlock()
}

func (m *Manager) notifyChanged() {
	m.onChangeMu.RLock()
	fns := append([]OnChangeFunc(nil), m.onChange...)
	m.onChangeMu.RUnlock()
	for _, fn := range fns {
		go fn()
	}
}

func (m *Manager) seedIfEmpty(ctx context.Context, bootstrap *config.BootstrapPolicy) error {
	exists, err := m.store.HasGlobalPolicy(ctx)
	if err != nil {
		return fmt.Errorf("check global policy: %w", err)
	}
	if exists {
		return nil
	}
	gp := domain.DefaultGlobalPolicy()
	var pools []domain.RunnerPool
	var repos []domain.RepoOverride
	if bootstrap != nil {
		gp = bootstrap.Global
		pools = bootstrap.Pools
		repos = bootstrap.Repos
	}
	if len(pools) == 0 {
		pools = []domain.RunnerPool{{
			Name:         "default",
			MaxActive:    1,
			RepoPatterns: []string{"*"},
			Enabled:      true,
		}}
	}
	if err := m.store.SeedGlobalPolicy(ctx, gp); err != nil {
		return fmt.Errorf("seed global policy: %w", err)
	}
	for _, pool := range pools {
		if _, err := m.store.UpsertRunnerPool(ctx, pool); err != nil {
			return fmt.Errorf("seed pool %q: %w", pool.Name, err)
		}
	}
	for _, ro := range repos {
		if _, err := m.store.UpsertRepoOverride(ctx, ro); err != nil {
			return fmt.Errorf("seed repo override %q: %w", ro.RepoFullName, err)
		}
	}
	return nil
}

// Reload refreshes the in-memory policy snapshot from persistent storage.
func (m *Manager) Reload(ctx context.Context) error {
	gp, err := m.store.GetGlobalPolicy(ctx)
	if err != nil {
		return err
	}
	pools, err := m.store.ListRunnerPools(ctx)
	if err != nil {
		return err
	}
	overrides, err := m.store.ListRepoOverrides(ctx)
	if err != nil {
		return err
	}
	ovMap := make(map[string]domain.RepoOverride, len(overrides))
	for _, ov := range overrides {
		ovMap[strings.ToLower(ov.RepoFullName)] = ov
	}
	m.mu.Lock()
	m.global = gp
	m.pools = pools
	m.overrides = ovMap
	m.mu.Unlock()
	return nil
}

// Global returns the current global policy snapshot.
func (m *Manager) Global() domain.GlobalPolicy {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.global
}

// UpdateGlobal validates and saves the global policy using CAS version locking, then hot-reloads.
func (m *Manager) UpdateGlobal(ctx context.Context, next domain.GlobalPolicy) (domain.GlobalPolicy, error) {
	saved, err := m.store.SaveGlobalPolicy(ctx, next, next.Version)
	if err != nil {
		return domain.GlobalPolicy{}, err
	}
	m.mu.Lock()
	m.global = saved
	m.mu.Unlock()
	m.notifyChanged()
	return saved, nil
}

// Pools returns all configured runner pools.
func (m *Manager) Pools() []domain.RunnerPool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]domain.RunnerPool, len(m.pools))
	copy(out, m.pools)
	return out
}

// UpsertPool creates or updates a runner pool and hot-reloads.
func (m *Manager) UpsertPool(ctx context.Context, pool domain.RunnerPool) (domain.RunnerPool, error) {
	saved, err := m.store.UpsertRunnerPool(ctx, pool)
	if err != nil {
		return domain.RunnerPool{}, err
	}
	if err := m.Reload(ctx); err != nil {
		return domain.RunnerPool{}, err
	}
	m.notifyChanged()
	return saved, nil
}

// DeletePool deletes a runner pool and hot-reloads.
func (m *Manager) DeletePool(ctx context.Context, name string) error {
	if err := m.store.DeleteRunnerPool(ctx, name); err != nil {
		return err
	}
	if err := m.Reload(ctx); err != nil {
		return err
	}
	m.notifyChanged()
	return nil
}

// RepoOverrides returns all DB-persisted repository overrides.
func (m *Manager) RepoOverrides() []domain.RepoOverride {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]domain.RepoOverride, 0, len(m.overrides))
	for _, ov := range m.overrides {
		out = append(out, ov)
	}
	return out
}

// UpsertRepoOverride creates or updates a repository override and hot-reloads.
func (m *Manager) UpsertRepoOverride(ctx context.Context, ov domain.RepoOverride) (domain.RepoOverride, error) {
	saved, err := m.store.UpsertRepoOverride(ctx, ov)
	if err != nil {
		return domain.RepoOverride{}, err
	}
	m.repoCache.InvalidateRepo(ov.RepoFullName)
	if err := m.Reload(ctx); err != nil {
		return domain.RepoOverride{}, err
	}
	m.notifyChanged()
	return saved, nil
}

// DeleteRepoOverride deletes a repository override and hot-reloads.
func (m *Manager) DeleteRepoOverride(ctx context.Context, repoFullName string) error {
	if err := m.store.DeleteRepoOverride(ctx, repoFullName); err != nil {
		return err
	}
	m.repoCache.InvalidateRepo(repoFullName)
	if err := m.Reload(ctx); err != nil {
		return err
	}
	m.notifyChanged()
	return nil
}

// SetRepoPaused toggles the per-repository pause flag cleanly while preserving other override fields.
func (m *Manager) SetRepoPaused(ctx context.Context, repoFullName string, paused bool) error {
	existing, err := m.store.GetRepoOverride(ctx, repoFullName)
	if err != nil {
		return err
	}
	ov := domain.RepoOverride{RepoFullName: repoFullName}
	if existing != nil {
		ov = *existing
	}
	ov.Paused = paused
	p := paused
	ov.PausedOverride = &p
	_, err = m.UpsertRepoOverride(ctx, ov)
	return err
}

// RepoConfigError returns the latest cached parse/validation error for an in-repo
// TOML config (e.g., .mergerail.toml), or empty string if none is recorded.
func (m *Manager) RepoConfigError(owner, repo, defaultBranch string) string {
	if defaultBranch == "" {
		defaultBranch = "main"
	}
	return m.repoCache.ConfigError(owner, repo, defaultBranch)
}

// ResolvePool finds the highest-priority enabled runner pool matching repoFullName.
// Specific patterns take precedence over catch-all "*" pools.
func (m *Manager) ResolvePool(repoFullName string) *domain.RunnerPool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return ResolveRunnerPool(m.pools, repoFullName)
}

// ResolveRunnerPool resolves a repository against one snapshot of pool configuration.
func ResolveRunnerPool(pools []domain.RunnerPool, repoFullName string) *domain.RunnerPool {
	var fallback *domain.RunnerPool
	for _, pool := range pools {
		if !pool.Enabled {
			continue
		}
		for _, pat := range pool.RepoPatterns {
			if pat == "*" || pat == "*/*" {
				if fallback == nil {
					fallback = &pool
				}
				continue
			}
			if domain.MatchRepoPattern(pat, repoFullName) {
				return &pool
			}
		}
	}
	return fallback
}

// Effective computes the 3-layer effective policy for repoFullName:
// Global Defaults -> Optional Repo .gitea/merge-queue.toml -> Live DB Override.
func (m *Manager) Effective(ctx context.Context, owner, repo, defaultBranch string) domain.EffectivePolicy {
	fullName := owner + "/" + repo
	m.mu.RLock()
	gp := m.global
	dbOv, hasDBOv := m.overrides[strings.ToLower(fullName)]
	m.mu.RUnlock()

	eff := domain.EffectivePolicy{GlobalPolicy: gp}
	if pool := m.ResolvePool(fullName); pool != nil {
		eff.PoolName = pool.Name
	}
	if tomlOv := m.repoCache.Fetch(ctx, m.forge, owner, repo, defaultBranch); tomlOv != nil {
		eff = eff.ApplyOverride(tomlOv)
	}
	if hasDBOv {
		eff = eff.ApplyOverride(&dbOv)
	}
	return eff
}

// EffectiveLocal computes the effective policy using only local in-memory state and any cached repo TOML.
// It never performs synchronous Gitea HTTP requests, making it safe for high-frequency analytics and metrics endpoints.
func (m *Manager) EffectiveLocal(owner, repo, defaultBranch string) domain.EffectivePolicy {
	fullName := owner + "/" + repo
	m.mu.RLock()
	gp := m.global
	dbOv, hasDBOv := m.overrides[strings.ToLower(fullName)]
	m.mu.RUnlock()

	eff := domain.EffectivePolicy{GlobalPolicy: gp}
	if pool := m.ResolvePool(fullName); pool != nil {
		eff.PoolName = pool.Name
	}
	if defaultBranch == "" {
		defaultBranch = "main"
	}
	if tomlOv := m.repoCache.Peek(owner, repo, defaultBranch); tomlOv != nil {
		eff = eff.ApplyOverride(tomlOv)
	}
	if hasDBOv {
		eff = eff.ApplyOverride(&dbOv)
	}
	return eff
}
