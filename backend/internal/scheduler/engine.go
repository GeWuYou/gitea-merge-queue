package scheduler

import (
	"context"
	"fmt"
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
	"github.com/GeWuYou/mergerail/internal/store"
)

// RepoDiagnostic summarizes live Gitea branch protection and queue status for a repository.
type RepoDiagnostic struct {
	FullName                  string   `json:"full_name"`
	DefaultBranch             string   `json:"default_branch"`
	DefaultMergeStyle         string   `json:"default_merge_style"`
	Managed                   bool     `json:"managed"`
	Paused                    bool     `json:"paused"`
	DryRun                    bool     `json:"dry_run"`
	PoolName                  string   `json:"pool_name"`
	EnrollmentMode            string   `json:"enrollment_mode"`
	HasBranchProtection       bool     `json:"has_branch_protection"`
	StatusCheckEnabled        bool     `json:"status_check_enabled"`
	BlockOnOutdatedBranch     bool     `json:"block_on_outdated_branch"`
	BlockAdminMergeOverride   bool     `json:"block_admin_merge_override"`
	RequiredApprovals         int      `json:"required_approvals"`
	AllowFastForwardOnlyMerge bool     `json:"allow_fast_forward_only_merge"`
	AllowManualMerge          bool     `json:"allow_manual_merge"`
	AutodetectManualMerge     bool     `json:"autodetect_manual_merge"`
	BatchCompatible           bool     `json:"batch_compatible"`
	BatchIncompatibility      string   `json:"batch_incompatibility_reason,omitempty"`
	StatusCheckContexts       []string `json:"status_check_contexts"`
	HTMLURL                   string   `json:"html_url"`
}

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

	bisectMu   sync.Mutex
	bisectCaps map[string]int

	cancelledRunsMu sync.Mutex
	cancelledRuns   map[string]time.Time

	retriggerGraceMu sync.Mutex
	retriggerGrace   map[string]time.Time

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
		store:          st,
		forge:          fc,
		forgeType:      forge.TypeGitea,
		policy:         pm,
		resolver:       res,
		strategy:       SerialPoolStrategy{},
		logger:         logger,
		baseCtx:        context.Background(),
		now:            nowFn,
		startedAt:      nowFn(),
		repoLocks:      make(map[string]*sync.Mutex),
		bisectCaps:     make(map[string]int),
		cancelledRuns:  make(map[string]time.Time),
		retriggerGrace: make(map[string]time.Time),
		wakeCh:         make(chan string, 256),
		queued:         make(map[string]struct{}),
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
				e.statsMu.Lock()
				shouldPrune := now.Sub(e.lastPruneAt) >= 6*time.Hour
				if shouldPrune {
					e.lastPruneAt = now
				}
				e.statsMu.Unlock()
				if shouldPrune {
					webhookDays := 30
					auditDays := 90
					secAuditDays := 365
					if e.settings != nil {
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
					}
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
		_ = e.store.UpsertKnownRepo(runCtx, domain.KnownRepo{
			FullName:          r.FullName,
			DefaultBranch:     r.DefaultBranch,
			DefaultMergeStyle: r.DefaultMergeStyle,
			HTMLURL:           r.HTMLURL,
			LastSeenAt:        e.now(),
		})
		if gp.IsRepoAllowed(r.FullName) {
			if owner, repo, ok := splitRepoFullName(r.FullName); ok {
				if bps, bpErr := e.forge.ListBranchProtections(runCtx, owner, repo); bpErr == nil {
					hasProt := false
					for _, bp := range bps {
						pattern := bp.RuleName
						if pattern == "" {
							pattern = bp.BranchName
						}
						if matchBranchRule(pattern, r.DefaultBranch) {
							hasProt = true
							break
						}
					}
					if !hasProt {
						unprotected++
					}
				}
				e.NotifyRepo(owner, repo)
			}
		}
	}
	e.statsMu.Lock()
	e.unprotectedRepos = unprotected
	e.statsMu.Unlock()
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

// NotifyAllActive schedules reconciliation for repositories with open items or active batches.
func (e *Engine) NotifyAllActive() {
	items, err := e.store.ListOpenQueueItems(e.baseCtx)
	if err != nil {
		e.logger.Warn("list open queue items for reconciliation failed", "error", err)
	}
	batches, err := e.store.ListActiveBatches(e.baseCtx)
	if err != nil {
		e.logger.Warn("list active batches for reconciliation failed", "error", err)
	}
	seen := make(map[string]struct{})
	notify := func(fullName string) {
		k := strings.ToLower(fullName)
		if _, ok := seen[k]; ok {
			return
		}
		seen[k] = struct{}{}
		if owner, repo, ok := splitRepoFullName(fullName); ok {
			e.NotifyRepo(owner, repo)
		}
	}
	for _, it := range items {
		notify(it.RepoFullName)
	}
	for _, batch := range batches {
		notify(batch.RepoFullName)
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
	if item.State == domain.StateMerging && item.MergeAttemptMethod != "" {
		return fmt.Errorf("%w: PR #%d has a pending merge intent", domain.ErrVersionConflict, prNumber)
	}
	if item.BatchID > 0 {
		batches, err := e.store.ListActiveBatchesByRepo(ctx, fullName)
		if err != nil {
			return err
		}
		for _, batch := range batches {
			if batch.ID == item.BatchID && batch.State == domain.BatchMerging && batch.LastError != "" {
				return fmt.Errorf("%w: candidate for PR #%d has a pending merge intent", domain.ErrVersionConflict, prNumber)
			}
		}
	}
	if strings.TrimSpace(reason) == "" {
		reason = "Manually ejected via merge queue console"
	}
	eff := e.policy.Effective(ctx, owner, repo, item.BaseBranch)
	e.eject(ctx, owner, repo, eff, *item, domain.EjectManual, reason, item.LastCIURL)
	return nil
}

// ManualRetry clears the failed label, re-enrolls an open PR (adding the queue label in label mode),
// and triggers an immediate reconciliation.
func (e *Engine) ManualRetry(ctx context.Context, owner, repo string, prNumber int) error {
	fullName := owner + "/" + repo
	mu := e.repoMutex(fullName)
	mu.Lock()
	defer mu.Unlock()

	if existing, err := e.store.GetOpenQueueItem(ctx, fullName, prNumber); err != nil {
		return err
	} else if existing != nil {
		return domain.ErrAlreadyQueued
	}

	pr, err := e.forge.GetPull(ctx, owner, repo, prNumber)
	if err != nil {
		return err
	}
	if pr.Merged || pr.State != "open" {
		return domain.ErrPRNotOpen
	}

	eff := e.policy.Effective(ctx, owner, repo, pr.BaseBranch)
	if !eff.DryRun {
		if eff.Labels.Failed != "" && pr.HasLabel(eff.Labels.Failed) {
			e.removeLabelByName(ctx, owner, repo, prNumber, eff.Labels.Failed)
		}
		if eff.EffectiveEnrollmentMode() == "label" && eff.Labels.Queue != "" && !pr.HasLabel(eff.Labels.Queue) {
			labels, lErr := e.forge.ListLabels(ctx, owner, repo)
			if lErr == nil {
				var queueID int64
				for _, l := range labels {
					if strings.EqualFold(l.Name, eff.Labels.Queue) {
						queueID = l.ID
						break
					}
				}
				if queueID == 0 {
					if created, cErr := e.forge.CreateLabel(ctx, owner, repo, eff.Labels.Queue, "#1d76db", "Enroll pull request into automated merge queue"); cErr == nil {
						queueID = created.ID
					}
				}
				if queueID > 0 {
					if aErr := e.forge.AddIssueLabels(ctx, owner, repo, prNumber, []int64{queueID}); aErr != nil {
						return fmt.Errorf("add queue label on retry: %w", aErr)
					}
				}
			}
		}
	}

	_ = e.store.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName: fullName,
		PRNumber:     prNumber,
		Kind:         string(domain.QueueEventManualRetry),
		HeadSHA:      pr.HeadSHA,
		Actor:        auth.ActorUsername(ctx),
		Message:      fmt.Sprintf("Manually retried PR #%d via console", prNumber),
	})
	e.NotifyRepo(owner, repo)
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
		Kind:         string(domain.QueueEventPromotedPriority),
		FromState:    string(item.State),
		ToState:      string(item.State),
		HeadSHA:      item.HeadSHA,
		Actor:        auth.ActorUsername(ctx),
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

// InspectRepoDiagnostic fetches and audits a single repository's settings and branch protections.
func (e *Engine) InspectRepoDiagnostic(ctx context.Context, owner, repo string) (RepoDiagnostic, error) {
	r, err := e.forge.GetRepo(ctx, owner, repo)
	if err != nil {
		return RepoDiagnostic{}, err
	}
	return e.buildRepoDiagnostic(ctx, e.policy.Global(), r), nil
}

// RepoDiagnostics inspects accessible repositories and audits their Gitea Branch Protection rules.
func (e *Engine) RepoDiagnostics(ctx context.Context) ([]RepoDiagnostic, error) {
	repos, err := e.forge.ListAccessibleRepos(ctx)
	if err != nil {
		return nil, err
	}
	gp := e.policy.Global()
	out := make([]RepoDiagnostic, 0, len(repos))
	unprotected := 0
	for _, r := range repos {
		if _, _, ok := splitRepoFullName(r.FullName); !ok {
			continue
		}
		diag := e.buildRepoDiagnostic(ctx, gp, r)
		if diag.Managed && !diag.HasBranchProtection {
			unprotected++
		}
		out = append(out, diag)
	}
	e.statsMu.Lock()
	e.unprotectedRepos = unprotected
	e.statsMu.Unlock()
	return out, nil
}

func (e *Engine) buildRepoDiagnostic(ctx context.Context, gp domain.GlobalPolicy, r forge.Repository) RepoDiagnostic {
	_ = e.store.UpsertKnownRepo(ctx, domain.KnownRepo{
		FullName:          r.FullName,
		DefaultBranch:     r.DefaultBranch,
		DefaultMergeStyle: r.DefaultMergeStyle,
		HTMLURL:           r.HTMLURL,
		LastSeenAt:        e.now(),
	})
	owner, repo, _ := splitRepoFullName(r.FullName)
	eff := e.policy.Effective(ctx, owner, repo, r.DefaultBranch)
	diag := RepoDiagnostic{
		FullName:                  r.FullName,
		DefaultBranch:             r.DefaultBranch,
		DefaultMergeStyle:         r.DefaultMergeStyle,
		Managed:                   gp.IsRepoAllowed(r.FullName),
		Paused:                    eff.Paused,
		DryRun:                    eff.DryRun,
		PoolName:                  eff.PoolName,
		EnrollmentMode:            eff.EffectiveEnrollmentMode(),
		AllowFastForwardOnlyMerge: r.AllowFastForwardOnlyMerge,
		AllowManualMerge:          r.AllowManualMerge,
		AutodetectManualMerge:     r.AutodetectManualMerge,
		StatusCheckContexts:       []string{},
		HTMLURL:                   r.HTMLURL,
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
				if bp.RequiredApprovals > diag.RequiredApprovals {
					diag.RequiredApprovals = bp.RequiredApprovals
				}
			}
		}
		diag.BatchCompatible, diag.BatchIncompatibility, _ = evaluateBatchCompatibility(r, bps, r.DefaultBranch)
	} else {
		diag.BatchCompatible = false
		diag.BatchIncompatibility = "unable to inspect branch protections"
	}
	return diag
}
