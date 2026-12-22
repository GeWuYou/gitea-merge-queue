// Package scheduler implements MergeRail's merge queue reconciliation engine, speculative batching, and state machine.
package scheduler

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/gitops"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/resolver"
	"github.com/GeWuYou/mergerail/internal/runnermon"
	"github.com/GeWuYou/mergerail/internal/store"
)

// RuntimeSnapshot captures lightweight in-memory engine health and uptime telemetry.
type RuntimeSnapshot struct {
	StartedAt        time.Time
	UptimeSec        int
	LastReconcileAt  *time.Time
	UnprotectedRepos int
}

// EventNotifier dispatches asynchronous outbound operational alerts.
type EventNotifier interface {
	Notify(event, summary string, details map[string]any)
}

// SettingsProvider supplies dynamic runtime settings (e.g. retention windows).
type SettingsProvider interface {
	Current() domain.SystemSettings
}

// RunnerSnapshotProvider supplies cached live Forge runner topology snapshots without outbound HTTP.
type RunnerSnapshotProvider interface {
	Snapshot() runnermon.Snapshot
}

// Engine coordinates webhook wakeups, background reconciliation, per-repo locks, and pool scheduling.
type Engine struct {
	store          store.Store
	forge          forge.Client
	forgeType      string
	forgeURL       string
	forgePublicURL string
	policy         *policy.Manager
	resolver       resolver.ConflictResolver
	gitBuilder     gitops.Builder
	prStatuses     *prStatusPublisher
	notifier       EventNotifier
	settings       SettingsProvider
	runnerMon      RunnerSnapshotProvider
	strategy       SchedulingStrategy
	logger         *slog.Logger

	baseCtx   context.Context
	now       func() time.Time
	startedAt time.Time

	statsMu          sync.RWMutex
	lastReconcileAt  time.Time
	unprotectedRepos int
	lastPruneAt      time.Time
	onReconciled     func()

	repoLocksMu sync.Mutex
	repoLocks   map[string]*sync.Mutex
	admissionMu sync.Mutex

	train *trainState

	cancelledRunsMu sync.Mutex
	cancelledRuns   map[string]time.Time

	retriggerGraceMu sync.Mutex
	retriggerGrace   map[string]time.Time

	flakyRetriesMu sync.Mutex
	flakyRetries   map[string]flakyRetryEntry

	manualRetryBypassMu sync.Mutex
	manualRetryBypass   map[string]string

	runnerOfflineNotifyMu   sync.Mutex
	lastRunnerOfflineNotify time.Time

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
	nowFn := func() time.Time { return time.Now().UTC() }
	e := &Engine{
		store:             st,
		forge:             fc,
		forgeType:         forge.TypeGitea,
		policy:            pm,
		resolver:          res,
		strategy:          SerialPoolStrategy{},
		logger:            logger,
		baseCtx:           context.Background(),
		now:               nowFn,
		startedAt:         nowFn(),
		repoLocks:         make(map[string]*sync.Mutex),
		train:             newTrainState(),
		cancelledRuns:     make(map[string]time.Time),
		retriggerGrace:    make(map[string]time.Time),
		flakyRetries:      make(map[string]flakyRetryEntry),
		manualRetryBypass: make(map[string]string),
		wakeCh:            make(chan string, 256),
		queued:            make(map[string]struct{}),
	}
	if comments, ok := fc.(forge.StatusComments); ok {
		e.prStatuses = newPRStatusPublisher(comments, nil)
	}
	pm.Subscribe(func() {
		e.NotifyAllKnown()
	})
	return e
}

// WithNotifier attaches an optional outbound webhook notifier for ejection and batch fallback alerts.
func (e *Engine) WithNotifier(n EventNotifier) *Engine {
	e.notifier = n
	return e
}

// WithSettingsProvider attaches a dynamic settings provider for retention cleanup schedules.
func (e *Engine) WithSettingsProvider(p SettingsProvider) *Engine {
	e.settings = p
	return e
}

// WithRunnerMonitor attaches a cached live runner topology monitor for adaptive backpressure.
func (e *Engine) WithRunnerMonitor(m RunnerSnapshotProvider) *Engine {
	e.runnerMon = m
	return e
}

// RunnerMonitor returns the attached runner topology monitor, if configured.
func (e *Engine) RunnerMonitor() RunnerSnapshotProvider {
	return e.runnerMon
}

// WithOnReconciled registers an optional callback invoked after a repository reconciliation
// succeeds and updates lastReconcileAt.
func (e *Engine) WithOnReconciled(fn func()) *Engine {
	e.statsMu.Lock()
	e.onReconciled = fn
	e.statsMu.Unlock()
	return e
}

func (e *Engine) notify(event, summary string, details map[string]any) {
	if e != nil && e.notifier != nil {
		e.notifier.Notify(event, summary, details)
	}
}

// WithGitBuilder attaches an optional gitops.Builder to enable speculative batch mode.
func (e *Engine) WithGitBuilder(b gitops.Builder) *Engine {
	e.gitBuilder = b
	return e
}

// WithForgeType configures features that depend on a specific forge's CI contract.
func (e *Engine) WithForgeType(forgeType string) *Engine {
	e.forgeType = forgeType
	return e
}

// WithForgeURLs configures internal and browser-reachable public Forge base URLs for PR comments and links.
func (e *Engine) WithForgeURLs(internalURL, publicURL string) *Engine {
	e.forgeURL = strings.TrimSpace(internalURL)
	e.forgePublicURL = strings.TrimSpace(publicURL)
	return e
}

func (e *Engine) publicForgeURL(raw string) string {
	return auth.RewritePublicForgeURL(raw, e.forgeURL, e.forgePublicURL)
}

// ForgeClient returns the underlying forge provider client.
func (e *Engine) ForgeClient() forge.Client {
	return e.forge
}

// RuntimeSnapshot returns current uptime, last reconciliation time, and cached protection count.
func (e *Engine) RuntimeSnapshot() RuntimeSnapshot {
	now := e.now()
	uptime := int(now.Sub(e.startedAt).Seconds())
	if uptime < 0 {
		uptime = 0
	}
	e.statsMu.RLock()
	lastRec := e.lastReconcileAt
	unprotected := e.unprotectedRepos
	e.statsMu.RUnlock()

	var lastPtr *time.Time
	if !lastRec.IsZero() {
		cp := lastRec
		lastPtr = &cp
	}
	return RuntimeSnapshot{
		StartedAt:        e.startedAt,
		UptimeSec:        uptime,
		LastReconcileAt:  lastPtr,
		UnprotectedRepos: unprotected,
	}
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

	if e.prStatuses != nil {
		go e.prStatuses.run(ctx, e)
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
				e.maybeScheduleRetentionPrune(ctx, now)
			}
		}
	}
}

func (e *Engine) maybeScheduleRetentionPrune(ctx context.Context, now time.Time) {
	e.statsMu.Lock()
	shouldPrune := now.Sub(e.lastPruneAt) >= 6*time.Hour
	if shouldPrune {
		e.lastPruneAt = now
	}
	e.statsMu.Unlock()
	if !shouldPrune {
		return
	}
	webhookDays, auditDays, secAuditDays := e.resolveRetentionDays()
	go func(runNow time.Time, whDays, audDays, secDays int) {
		pruneCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		_ = e.store.PruneWebhookDeliveries(pruneCtx, runNow.Add(-time.Duration(whDays)*24*time.Hour))
		_ = e.store.PruneAuditEvents(pruneCtx, runNow.Add(-time.Duration(audDays)*24*time.Hour))
		_ = e.store.PruneSecurityAudits(pruneCtx, runNow.Add(-time.Duration(secDays)*24*time.Hour))
		_ = e.store.DeleteExpiredAuthSessions(pruneCtx, runNow.Add(-14*24*time.Hour))
		_ = e.store.PruneExpiredCLIAuthRequests(pruneCtx, runNow.Add(-24*time.Hour))
	}(now, webhookDays, auditDays, secAuditDays)
}

func (e *Engine) resolveRetentionDays() (int, int, int) {
	webhookDays, auditDays, secAuditDays := 30, 90, 365
	if e.settings == nil {
		return webhookDays, auditDays, secAuditDays
	}
	cur := e.settings.Current()
	if cur.WebhookRetentionDays >= 1 {
		webhookDays = cur.WebhookRetentionDays
	}
	if cur.AuditRetentionDays >= 7 {
		auditDays = cur.AuditRetentionDays
	}
	if cur.SecurityAuditRetentionDays >= 7 {
		secAuditDays = cur.SecurityAuditRetentionDays
	}
	return webhookDays, auditDays, secAuditDays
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
	unprotected := 0
	for _, r := range repos {
		if e.discoverAndWakeRepo(runCtx, gp, r) {
			unprotected++
		}
	}
	e.statsMu.Lock()
	e.unprotectedRepos = unprotected
	e.statsMu.Unlock()
}

func (e *Engine) discoverAndWakeRepo(ctx context.Context, gp domain.GlobalPolicy, r forge.Repository) bool {
	_ = e.store.UpsertKnownRepo(ctx, domain.KnownRepo{
		FullName:          r.FullName,
		DefaultBranch:     r.DefaultBranch,
		DefaultMergeStyle: r.DefaultMergeStyle,
		HTMLURL:           r.HTMLURL,
		LastSeenAt:        e.now(),
	})
	if !gp.IsRepoAllowed(r.FullName) {
		return false
	}
	owner, repo, ok := splitRepoFullName(r.FullName)
	if !ok {
		return false
	}
	unprotected := false
	if bps, bpErr := e.forge.ListBranchProtections(ctx, owner, repo); bpErr == nil {
		unprotected = !hasMatchingBranchProtection(bps, r.DefaultBranch)
	}
	e.NotifyRepo(owner, repo)
	return unprotected
}

func hasMatchingBranchProtection(bps []forge.BranchProtection, defaultBranch string) bool {
	for _, bp := range bps {
		pattern := bp.RuleName
		if pattern == "" {
			pattern = bp.BranchName
		}
		if matchBranchRule(pattern, defaultBranch) {
			return true
		}
	}
	return false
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
	err := e.reconcileRepoLocked(ctx, owner, repo)
	if err == nil {
		e.statsMu.Lock()
		e.lastReconcileAt = e.now()
		cb := e.onReconciled
		e.statsMu.Unlock()
		if cb != nil {
			cb()
		}
	}
	return err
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
