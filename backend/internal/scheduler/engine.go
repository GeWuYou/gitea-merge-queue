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

// reconcileRepoTimeout exceeds gitops.GitCommandTimeout (90s) so local git
// fetch/merge/push calls finish cleanly instead of being cut off mid-operation.
const reconcileRepoTimeout = 120 * time.Second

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
	maxGitCacheBytes int64
	maxDBBytes       int64

	repoLocksMu sync.Mutex
	repoLocks   map[string]*sync.Mutex
	admissionMu sync.Mutex

	train       *trainState
	autoResolve *autoResolveTracker
	freezeWake  *freezeWakeTracker
	etaCache    *repoETACache

	cancelledRunsMu    sync.Mutex
	cancelledRuns      map[string]time.Time
	auditedCancelledMu sync.Mutex
	auditedCancelled   map[string]time.Time

	retriggerGraceMu sync.Mutex
	retriggerGrace   map[string]time.Time

	flakyRetriesMu sync.Mutex
	flakyRetries   map[string]flakyRetryEntry

	manualRetryBypassMu sync.Mutex
	manualRetryBypass   map[string]string

	runnerOfflineNotifyMu   sync.Mutex
	lastRunnerOfflineNotify time.Time

	wakeCh            chan string
	wakeMu            sync.Mutex
	queued            map[string]struct{}
	reconciling       map[string]bool
	dirty             map[string]bool
	wakeTimers        map[string]*time.Timer
	wakeCoalesceDelay time.Duration

	botMu    sync.RWMutex
	botUser  forge.User
	botReady bool

	bgMu       sync.Mutex
	bgStopping bool
	bgWG       sync.WaitGroup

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
		autoResolve:       newAutoResolveTracker(),
		freezeWake:        newFreezeWakeTracker(),
		etaCache:          newRepoETACache(),
		cancelledRuns:     make(map[string]time.Time),
		auditedCancelled:  make(map[string]time.Time),
		retriggerGrace:    make(map[string]time.Time),
		flakyRetries:      make(map[string]flakyRetryEntry),
		manualRetryBypass: make(map[string]string),
		wakeCh:            make(chan string, 256),
		queued:            make(map[string]struct{}),
		reconciling:       make(map[string]bool),
		dirty:             make(map[string]bool),
		wakeTimers:        make(map[string]*time.Timer),
		wakeCoalesceDelay: 300 * time.Millisecond,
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

func (e *Engine) startBg(fn func()) bool {
	e.bgMu.Lock()
	if e.bgStopping {
		e.bgMu.Unlock()
		return false
	}
	e.bgWG.Add(1)
	e.bgMu.Unlock()
	go func() {
		defer e.bgWG.Done()
		fn()
	}()
	return true
}

// Start runs the worker dispatcher and periodic active/idle reconcilers until ctx is cancelled.
func (e *Engine) Start(ctx context.Context) {
	e.bgMu.Lock()
	e.bgStopping = false
	e.bgMu.Unlock()

	e.baseCtx = ctx
	if u, err := e.ProbeForge(ctx); err != nil {
		e.logger.Warn("initial gitea identity probe failed; will retry", "error", err)
	} else {
		e.logger.Info("authenticated gitea bot identity", "bot_login", u.Login, "bot_id", u.ID, "is_admin", u.IsAdmin)
	}

	if e.prStatuses != nil {
		e.startBg(func() { e.prStatuses.run(ctx, e) })
	}

	// Worker pool processing debounced per-repo wakeups.
	const workers = 4
	for range workers {
		e.startBg(func() { e.workerLoop(ctx) })
	}

	// Periodic active + idle reconciliation loop.
	e.startBg(func() { e.reconcileLoop(ctx) })

	// Trigger immediate initial discovery pass.
	e.startBg(func() { e.DiscoverAndNotify(ctx) })

	// Stop any pending debounce timers on shutdown.
	e.startBg(func() {
		<-ctx.Done()
		e.stopWakeTimers()
	})
}

// Wait stops scheduling new background tasks, cancels pending debounce timers,
// and waits for all background goroutines to exit until ctx expires.
func (e *Engine) Wait(ctx context.Context) error {
	e.bgMu.Lock()
	e.bgStopping = true
	e.bgMu.Unlock()
	e.stopWakeTimers()

	done := make(chan struct{})
	go func() {
		e.bgWG.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Shutdown aliases Wait for graceful termination callers.
func (e *Engine) Shutdown(ctx context.Context) error {
	return e.Wait(ctx)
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
			runCtx, cancel := context.WithTimeout(ctx, reconcileRepoTimeout)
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
				e.startBg(func() { e.DiscoverAndNotify(ctx) })
				e.maybeScheduleRetentionPrune(ctx, now)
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
