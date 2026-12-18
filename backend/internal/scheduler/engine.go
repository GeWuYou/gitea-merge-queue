package scheduler

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/GeWuYou/gitea-merge-queue/internal/domain"
	"github.com/GeWuYou/gitea-merge-queue/internal/forge"
	"github.com/GeWuYou/gitea-merge-queue/internal/policy"
	"github.com/GeWuYou/gitea-merge-queue/internal/resolver"
	"github.com/GeWuYou/gitea-merge-queue/internal/store"
)

// RepoDiagnostic summarizes live Gitea branch protection and queue status for a repository.
type RepoDiagnostic struct {
	FullName                string   `json:"full_name"`
	DefaultBranch           string   `json:"default_branch"`
	DefaultMergeStyle       string   `json:"default_merge_style"`
	Managed                 bool     `json:"managed"`
	Paused                  bool     `json:"paused"`
	DryRun                  bool     `json:"dry_run"`
	PoolName                string   `json:"pool_name"`
	HasBranchProtection     bool     `json:"has_branch_protection"`
	StatusCheckEnabled      bool     `json:"status_check_enabled"`
	BlockOnOutdatedBranch   bool     `json:"block_on_outdated_branch"`
	BlockAdminMergeOverride bool     `json:"block_admin_merge_override"`
	StatusCheckContexts     []string `json:"status_check_contexts"`
	HTMLURL                 string   `json:"html_url"`
}

// Engine coordinates webhook wakeups, background reconciliation, per-repo locks, and pool scheduling.
type Engine struct {
	store    store.Store
	forge    forge.Client
	policy   *policy.Manager
	resolver resolver.ConflictResolver
	strategy SchedulingStrategy
	logger   *slog.Logger

	baseCtx context.Context
	now     func() time.Time

	repoLocksMu sync.Mutex
	repoLocks   map[string]*sync.Mutex

	wakeCh chan string
	wakeMu sync.Mutex
	queued map[string]struct{}

	botMu    sync.RWMutex
	botUser  forge.User
	botReady bool

	cancelPollDelays []time.Duration
}

// NewEngine creates a Merge Queue engine.
func NewEngine(
	st store.Store,
	fc forge.Client,
	pm *policy.Manager,
	res resolver.ConflictResolver,
	logger *slog.Logger,
) *Engine {
	if res == nil {
		res = resolver.NoopResolver{}
	}
	if logger == nil {
		logger = slog.Default()
	}
	e := &Engine{
		store:     st,
		forge:     fc,
		policy:    pm,
		resolver:  res,
		strategy:  SerialPoolStrategy{},
		logger:    logger,
		baseCtx:   context.Background(),
		now:       func() time.Time { return time.Now().UTC() },
		repoLocks: make(map[string]*sync.Mutex),
		wakeCh:    make(chan string, 256),
		queued:    make(map[string]struct{}),
	}
	pm.Subscribe(func() {
		e.NotifyAllKnown()
	})
	return e
}

// BotUser returns the discovered authenticated Gitea bot account.
func (e *Engine) BotUser() (forge.User, bool) {
	e.botMu.RLock()
	defer e.botMu.RUnlock()
	return e.botUser, e.botReady
}

// ProbeForge verifies Gitea API connectivity and records the bot identity.
func (e *Engine) ProbeForge(ctx context.Context) (forge.User, error) {
	u, err := e.forge.GetCurrentUser(ctx)
	if err != nil {
		return forge.User{}, err
	}
	e.botMu.Lock()
	e.botUser = u
	e.botReady = true
	e.botMu.Unlock()
	return u, nil
}

// Start runs the worker dispatcher and periodic active/idle reconcilers until ctx is cancelled.
func (e *Engine) Start(ctx context.Context) {
	e.baseCtx = ctx
	if u, err := e.ProbeForge(ctx); err != nil {
		e.logger.Warn("initial gitea identity probe failed; will retry", "error", err)
	} else {
		e.logger.Info("authenticated gitea bot identity", "bot_login", u.Login, "bot_id", u.ID, "is_admin", u.IsAdmin)
	}

	// Worker pool processing debounced per-repo wakeups.
	const workers = 4
	for range workers {
		go e.workerLoop(ctx)
	}

	// Periodic active + idle reconciliation loop.
	go e.reconcileLoop(ctx)

	// Trigger immediate initial discovery pass.
	go e.DiscoverAndNotify(ctx)
}

func (e *Engine) workerLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case fullName := <-e.wakeCh:
			e.wakeMu.Lock()
			delete(e.queued, strings.ToLower(fullName))
			e.wakeMu.Unlock()

			owner, repo, ok := splitRepoFullName(fullName)
			if !ok {
				continue
			}
			runCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
			if err := e.ReconcileRepo(runCtx, owner, repo); err != nil {
				e.logger.Warn("reconcile repo failed", "repo", fullName, "error", err)
			}
			cancel()
		}
	}
}

func (e *Engine) reconcileLoop(ctx context.Context) {
	lastActive := time.Time{}
	lastIdle := time.Time{}
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			gp := e.policy.Global()
			now := e.now()
			if now.Sub(lastActive) >= time.Duration(gp.ReconcileActiveSec)*time.Second {
				lastActive = now
				e.NotifyAllActive()
			}
			if now.Sub(lastIdle) >= time.Duration(gp.ReconcileIdleSec)*time.Second {
				lastIdle = now
				go e.DiscoverAndNotify(ctx)
			}
		}
	}
}

// DiscoverAndNotify lists accessible repositories matching allowlist/denylist and wakes them.
func (e *Engine) DiscoverAndNotify(ctx context.Context) {
	runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if _, ready := e.BotUser(); !ready {
		_, _ = e.ProbeForge(runCtx)
	}
	repos, err := e.forge.ListAccessibleRepos(runCtx)
	if err != nil {
		e.logger.Warn("discover accessible repos failed", "error", err)
		return
	}
	gp := e.policy.Global()
	for _, r := range repos {
		_ = e.store.UpsertKnownRepo(runCtx, domain.KnownRepo{
			FullName:          r.FullName,
			DefaultBranch:     r.DefaultBranch,
			DefaultMergeStyle: r.DefaultMergeStyle,
			HTMLURL:           r.HTMLURL,
			LastSeenAt:        e.now(),
		})
		if gp.IsRepoAllowed(r.FullName) {
			if owner, repo, ok := splitRepoFullName(r.FullName); ok {
				e.NotifyRepo(owner, repo)
			}
		}
	}
}

// NotifyRepo queues a debounced asynchronous reconciliation for owner/repo.
func (e *Engine) NotifyRepo(owner, repo string) {
	fullName := strings.TrimSpace(owner) + "/" + strings.TrimSpace(repo)
	key := strings.ToLower(fullName)
	e.wakeMu.Lock()
	if _, exists := e.queued[key]; exists {
		e.wakeMu.Unlock()
		return
	}
	e.queued[key] = struct{}{}
	e.wakeMu.Unlock()

	select {
	case e.wakeCh <- fullName:
	default:
		e.wakeMu.Lock()
		delete(e.queued, key)
		e.wakeMu.Unlock()
	}
}

// NotifyAllActive schedules reconciliation for every repository that currently has open queue items.
func (e *Engine) NotifyAllActive() {
	items, err := e.store.ListOpenQueueItems(e.baseCtx)
	if err != nil {
		return
	}
	seen := make(map[string]struct{})
	for _, it := range items {
		k := strings.ToLower(it.RepoFullName)
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		if owner, repo, ok := splitRepoFullName(it.RepoFullName); ok {
			e.NotifyRepo(owner, repo)
		}
	}
}

// NotifyAllKnown schedules reconciliation for all active queue repos and known allowed repos.
func (e *Engine) NotifyAllKnown() {
	e.NotifyAllActive()
	repos, err := e.store.ListKnownRepos(e.baseCtx)
	if err != nil {
		return
	}
	gp := e.policy.Global()
	for _, r := range repos {
		if !gp.IsRepoAllowed(r.FullName) {
			continue
		}
		if owner, repo, ok := splitRepoFullName(r.FullName); ok {
			e.NotifyRepo(owner, repo)
		}
	}
}

func (e *Engine) scheduleDelayedWake(owner, repo string, delay time.Duration) {
	go func() {
		select {
		case <-e.baseCtx.Done():
			return
		case <-time.After(delay):
			e.NotifyRepo(owner, repo)
		}
	}()
}

// ReconcileRepo synchronously reconciles a single repository under its per-repo mutex.
func (e *Engine) ReconcileRepo(ctx context.Context, owner, repo string) error {
	mu := e.repoMutex(owner + "/" + repo)
	mu.Lock()
	defer mu.Unlock()
	return e.reconcileRepoLocked(ctx, owner, repo)
}

func (e *Engine) repoMutex(fullName string) *sync.Mutex {
	key := strings.ToLower(fullName)
	e.repoLocksMu.Lock()
	defer e.repoLocksMu.Unlock()
	mu, ok := e.repoLocks[key]
	if !ok {
		mu = &sync.Mutex{}
		e.repoLocks[key] = mu
	}
	return mu
}

// ManualEject ejects a tracked PR from the queue by operator action.
func (e *Engine) ManualEject(ctx context.Context, owner, repo string, prNumber int, reason string) error {
	fullName := owner + "/" + repo
	mu := e.repoMutex(fullName)
	mu.Lock()
	defer mu.Unlock()

	item, err := e.store.GetOpenQueueItem(ctx, fullName, prNumber)
	if err != nil {
		return err
	}
	if item == nil {
		return domain.ErrNotFound
	}
	if strings.TrimSpace(reason) == "" {
		reason = "Manually ejected via merge queue console"
	}
	eff := e.policy.Effective(ctx, owner, repo, item.BaseBranch)
	e.eject(ctx, owner, repo, eff, *item, reason, item.LastCIURL)
	return nil
}

// ManualPromote raises a queued PR to top priority weight (-10) without preempting an active head.
func (e *Engine) ManualPromote(ctx context.Context, owner, repo string, prNumber int) error {
	fullName := owner + "/" + repo
	mu := e.repoMutex(fullName)
	mu.Lock()
	defer mu.Unlock()

	item, err := e.store.GetOpenQueueItem(ctx, fullName, prNumber)
	if err != nil {
		return err
	}
	if item == nil {
		return domain.ErrNotFound
	}
	item.PriorityWeight = -10
	item.PriorityLabel = "manual/promoted"
	item.UpdatedAt = e.now()
	if err := e.store.UpdateQueueItem(ctx, *item); err != nil {
		return err
	}
	_ = e.store.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName: fullName,
		PRNumber:     prNumber,
		Kind:         "promoted_priority",
		FromState:    string(item.State),
		ToState:      string(item.State),
		HeadSHA:      item.HeadSHA,
		Message:      fmt.Sprintf("Manually promoted PR #%d to top of waiting queue", prNumber),
	})
	e.NotifyRepo(owner, repo)
	return nil
}

// SyncRepoLabels ensures standard merge-queue labels exist on owner/repo.
func (e *Engine) SyncRepoLabels(ctx context.Context, owner, repo string) (created []string, existing []string, err error) {
	gp := e.policy.Global()
	desired := []struct {
		name, color, desc string
	}{
		{gp.Labels.Queue, "#1d76db", "Enroll pull request into automated merge queue"},
		{gp.Labels.Failed, "#d93f0b", "Pull request was ejected from merge queue"},
		{"priority/urgent", "#b60205", "Highest merge queue priority"},
		{"priority/high", "#fbca04", "High merge queue priority"},
		{"priority/low", "#c2e0c6", "Low merge queue priority"},
	}
	current, err := e.forge.ListLabels(ctx, owner, repo)
	if err != nil {
		return nil, nil, err
	}
	have := make(map[string]bool, len(current))
	for _, l := range current {
		have[strings.ToLower(l.Name)] = true
	}
	created = make([]string, 0)
	existing = make([]string, 0)
	for _, d := range desired {
		if strings.TrimSpace(d.name) == "" {
			continue
		}
		if have[strings.ToLower(d.name)] {
			existing = append(existing, d.name)
			continue
		}
		if _, cErr := e.forge.CreateLabel(ctx, owner, repo, d.name, d.color, d.desc); cErr != nil {
			return created, existing, fmt.Errorf("create label %q: %w", d.name, cErr)
		}
		created = append(created, d.name)
	}
	return created, existing, nil
}

// RepoDiagnostics inspects accessible repositories and audits their Gitea Branch Protection rules.
func (e *Engine) RepoDiagnostics(ctx context.Context) ([]RepoDiagnostic, error) {
	repos, err := e.forge.ListAccessibleRepos(ctx)
	if err != nil {
		return nil, err
	}
	gp := e.policy.Global()
	out := make([]RepoDiagnostic, 0, len(repos))
	for _, r := range repos {
		_ = e.store.UpsertKnownRepo(ctx, domain.KnownRepo{
			FullName:          r.FullName,
			DefaultBranch:     r.DefaultBranch,
			DefaultMergeStyle: r.DefaultMergeStyle,
			HTMLURL:           r.HTMLURL,
			LastSeenAt:        e.now(),
		})
		owner, repo, ok := splitRepoFullName(r.FullName)
		if !ok {
			continue
		}
		eff := e.policy.Effective(ctx, owner, repo, r.DefaultBranch)
		diag := RepoDiagnostic{
			FullName:            r.FullName,
			DefaultBranch:       r.DefaultBranch,
			DefaultMergeStyle:   r.DefaultMergeStyle,
			Managed:             gp.IsRepoAllowed(r.FullName),
			Paused:              eff.Paused,
			DryRun:              eff.DryRun,
			PoolName:            eff.PoolName,
			StatusCheckContexts: []string{},
			HTMLURL:             r.HTMLURL,
		}
		if bps, bpErr := e.forge.ListBranchProtections(ctx, owner, repo); bpErr == nil {
			for _, bp := range bps {
				pattern := bp.RuleName
				if pattern == "" {
					pattern = bp.BranchName
				}
				if matchBranchRule(pattern, r.DefaultBranch) {
					diag.HasBranchProtection = true
					if bp.EnableStatusCheck {
						diag.StatusCheckEnabled = true
						diag.StatusCheckContexts = append(diag.StatusCheckContexts, bp.StatusCheckContexts...)
					}
					if bp.BlockOnOutdatedBranch {
						diag.BlockOnOutdatedBranch = true
					}
					if bp.BlockAdminMergeOverride {
						diag.BlockAdminMergeOverride = true
					}
				}
			}
		}
		out = append(out, diag)
	}
	return out, nil
}
