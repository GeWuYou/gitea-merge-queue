// Package runnermon monitors live Forge Actions runners and queued/running job backlogs
// with non-blocking TTL-cached snapshots and graceful non-admin degradation.
package runnermon

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

// ProbeScope indicates how the latest runner topology snapshot was collected.
const (
	ScopeAdmin        = "admin"
	ScopeOrgRepo      = "org_repo"
	ScopeRepoJobsOnly = "repo_jobs_only"
	ScopeUnavailable  = "unavailable"
)

const (
	defaultRefreshTTL    = 15 * time.Second
	defaultProbeTimeout  = 12 * time.Second
	staleOfflineDuration = 24 * time.Hour
	observedOnlineWindow = 24 * time.Hour
)

// RunnerView describes a single direct or job-observed Actions runner.
type RunnerView struct {
	ID           int64     `json:"id"`
	Name         string    `json:"name"`
	Scope        string    `json:"scope"`
	Labels       []string  `json:"labels"`
	Status       string    `json:"status"`
	Busy         bool      `json:"busy"`
	Online       bool      `json:"online"`
	Stale        bool      `json:"stale"`
	Ephemeral    bool      `json:"ephemeral"`
	Version      string    `json:"version,omitempty"`
	LastOnline   time.Time `json:"last_online,omitempty"`
	ObservedOnly bool      `json:"observed_only"`
}

// LabelBacklog summarizes runner availability and job queue pressure for one runner label.
type LabelBacklog struct {
	Label         string `json:"label"`
	OnlineRunners int    `json:"online_runners"`
	BusyRunners   int    `json:"busy_runners"`
	WaitingJobs   int    `json:"waiting_jobs"`
	RunningJobs   int    `json:"running_jobs"`
	MaxWaitSec    int    `json:"max_wait_sec"`
}

// RepoBacklog summarizes queued and running Actions job backlog for one repository.
type RepoBacklog struct {
	RepoFullName string `json:"repo_full_name"`
	WaitingJobs  int    `json:"waiting_jobs"`
	RunningJobs  int    `json:"running_jobs"`
	MaxWaitSec   int    `json:"max_wait_sec"`
}

// Snapshot is an immutable point-in-time view of Forge runner topology and job pressure.
type Snapshot struct {
	ProbeScope       string         `json:"probe_scope"`
	ObservedAt       time.Time      `json:"observed_at"`
	OnlineCount      int            `json:"online_count"`
	OfflineCount     int            `json:"offline_count"`
	StaleCount       int            `json:"stale_count"`
	WaitingJobsTotal int            `json:"waiting_jobs_total"`
	RunningJobsTotal int            `json:"running_jobs_total"`
	MaxWaitSec       int            `json:"max_wait_sec"`
	Runners          []RunnerView   `json:"runners"`
	LabelBacklogs    []LabelBacklog `json:"label_backlogs"`
	RepoBacklogs     []RepoBacklog  `json:"repo_backlogs"`
}

// RepoWaitingJobs returns the number of waiting jobs observed for repoFullName (case-insensitive).
func (s Snapshot) RepoWaitingJobs(repoFullName string) int {
	for _, rb := range s.RepoBacklogs {
		if strings.EqualFold(rb.RepoFullName, repoFullName) {
			return rb.WaitingJobs
		}
	}
	return 0
}

// Clone returns a deep copy with non-nil slices.
func (s Snapshot) Clone() Snapshot {
	cp := s
	cp.Runners = make([]RunnerView, len(s.Runners))
	for i, r := range s.Runners {
		r.Labels = append([]string(nil), r.Labels...)
		if r.Labels == nil {
			r.Labels = []string{}
		}
		cp.Runners[i] = r
	}
	cp.LabelBacklogs = append([]LabelBacklog{}, s.LabelBacklogs...)
	cp.RepoBacklogs = append([]RepoBacklog{}, s.RepoBacklogs...)
	return cp
}

// Options configures a Monitor instance.
type Options struct {
	ForgeClient    forge.Client
	BotUser        func() (forge.User, bool)
	KnownRepos     func(ctx context.Context) ([]domain.KnownRepo, error)
	GlobalPolicy   func() domain.GlobalPolicy
	Logger         *slog.Logger
	TTL            time.Duration
	Now            func() time.Time
	OnSnapshotFunc func(Snapshot)
}

// Monitor keeps a TTL-cached, stale-while-revalidate Snapshot of Forge Actions runners and jobs.
type Monitor struct {
	inspector  forge.RunnerInspector
	botUser    func() (forge.User, bool)
	knownRepos func(ctx context.Context) ([]domain.KnownRepo, error)
	policyFn   func() domain.GlobalPolicy
	logger     *slog.Logger
	ttl        time.Duration
	now        func() time.Time
	onSnapshot func(Snapshot)

	mu          sync.RWMutex
	snap        Snapshot
	lastRefresh time.Time
	refreshing  bool
	baseCtx     context.Context

	startOnce  sync.Once
	bgMu       sync.Mutex
	bgStopping bool
	stopCancel context.CancelFunc
	bgWG       sync.WaitGroup
}

// New constructs a runner topology Monitor.
func New(opts Options) *Monitor {
	var inspector forge.RunnerInspector
	if opts.ForgeClient != nil {
		inspector, _ = opts.ForgeClient.(forge.RunnerInspector)
	}
	ttl := opts.TTL
	if ttl <= 0 {
		ttl = defaultRefreshTTL
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Monitor{
		inspector:  inspector,
		botUser:    opts.BotUser,
		knownRepos: opts.KnownRepos,
		policyFn:   opts.GlobalPolicy,
		logger:     logger,
		ttl:        ttl,
		now:        nowFn,
		onSnapshot: opts.OnSnapshotFunc,
		snap:       unavailableSnapshot(nowFn()),
	}
}

func (m *Monitor) startBg(fn func()) bool {
	m.bgMu.Lock()
	if m.bgStopping {
		m.bgMu.Unlock()
		return false
	}
	m.bgWG.Add(1)
	m.bgMu.Unlock()
	go func() {
		defer m.bgWG.Done()
		fn()
	}()
	return true
}

// Start runs the background periodic refresh loop until ctx is cancelled or Close is called.
func (m *Monitor) Start(ctx context.Context) {
	if m == nil {
		return
	}
	m.startOnce.Do(func() {
		runCtx, cancel := context.WithCancel(ctx)
		m.bgMu.Lock()
		m.stopCancel = cancel
		stopping := m.bgStopping
		m.bgMu.Unlock()
		if stopping {
			cancel()
			return
		}
		m.mu.Lock()
		m.baseCtx = runCtx
		m.mu.Unlock()
		m.startBg(func() { m.triggerRefresh(runCtx) })
		m.startBg(func() { m.loop(runCtx) })
	})
}

// Close stops background refresh scheduling and cancels any in-flight refresh loop.
func (m *Monitor) Close() {
	if m == nil {
		return
	}
	m.bgMu.Lock()
	m.bgStopping = true
	cancel := m.stopCancel
	m.bgMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Wait stops the monitor and waits for all background refresh goroutines to exit until ctx expires.
func (m *Monitor) Wait(ctx context.Context) error {
	if m == nil {
		return nil
	}
	m.Close()
	done := make(chan struct{})
	go func() {
		m.bgWG.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (m *Monitor) loop(ctx context.Context) {
	ticker := time.NewTicker(m.ttl)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.triggerRefresh(ctx)
		}
	}
}

// Snapshot returns the latest cached Snapshot immediately without making outbound HTTP calls.
// If the cache is stale, an asynchronous refresh is scheduled in the background.
func (m *Monitor) Snapshot() Snapshot {
	if m == nil {
		return unavailableSnapshot(time.Now().UTC())
	}
	now := m.now()
	m.mu.RLock()
	snap := m.snap.Clone()
	stale := m.lastRefresh.IsZero() || now.Sub(m.lastRefresh) >= m.ttl
	refreshing := m.refreshing
	ctx := m.baseCtx
	m.mu.RUnlock()

	if stale && !refreshing && m.inspector != nil && ctx != nil && ctx.Err() == nil {
		m.startBg(func() { m.triggerRefresh(ctx) })
	}
	return snap
}

// RefreshNow synchronously executes one probe cycle and updates the cached Snapshot.
func (m *Monitor) RefreshNow(ctx context.Context) Snapshot {
	if m == nil {
		return unavailableSnapshot(time.Now().UTC())
	}
	return m.triggerRefresh(ctx)
}

func (m *Monitor) triggerRefresh(ctx context.Context) Snapshot {
	m.mu.Lock()
	if m.refreshing {
		snap := m.snap.Clone()
		m.mu.Unlock()
		return snap
	}
	m.refreshing = true
	m.mu.Unlock()

	defer func() {
		m.mu.Lock()
		m.refreshing = false
		m.mu.Unlock()
	}()

	probeCtx, cancel := context.WithTimeout(ctx, defaultProbeTimeout)
	defer cancel()

	next := m.probe(probeCtx)

	m.mu.Lock()
	m.snap = next
	m.lastRefresh = m.now()
	m.mu.Unlock()

	if m.onSnapshot != nil {
		m.onSnapshot(next.Clone())
	}
	return next.Clone()
}

func (m *Monitor) probe(ctx context.Context) Snapshot {
	now := m.now()
	if m.inspector == nil {
		return unavailableSnapshot(now)
	}

	if m.botUser != nil {
		if bot, ok := m.botUser(); ok && bot.IsAdmin {
			if snap, ok := m.probeAdmin(ctx, now); ok {
				return snap
			}
		}
	}
	return m.probeOrgAndRepos(ctx, now)
}

func (m *Monitor) probeAdmin(ctx context.Context, now time.Time) (Snapshot, bool) {
	runners, err := m.inspector.ListAdminRunners(ctx)
	if err != nil {
		if !isIgnorableProbeErr(err) {
			m.logger.Debug("admin runner probe failed; falling back to org/repo probe", "error", err)
		}
		return Snapshot{}, false
	}
	queued, errQ := m.inspector.ListAdminJobs(ctx, "queued", 50)
	if errQ != nil && !isIgnorableProbeErr(errQ) {
		m.logger.Debug("admin queued jobs probe failed", "error", errQ)
	}
	running, errR := m.inspector.ListAdminJobs(ctx, "in_progress", 50)
	if errR != nil && !isIgnorableProbeErr(errR) {
		m.logger.Debug("admin in_progress jobs probe failed", "error", errR)
	}
	return buildSnapshot(ScopeAdmin, now, runners, queued, running), true
}

func (m *Monitor) probeOrgAndRepos(ctx context.Context, now time.Time) Snapshot {
	managed := m.managedRepos(ctx)
	if len(managed) == 0 {
		return unavailableSnapshot(now)
	}

	var (
		directRunners   []forge.ActionRunner
		directRunnersOK bool
		queuedJobs      []forge.ActionQueuedJob
		runningJobs     []forge.ActionQueuedJob
		recentJobs      []forge.ActionQueuedJob
		jobsOK          bool
	)

	seenOrgs := make(map[string]struct{})
	for _, fullName := range managed {
		owner, repo, ok := splitRepo(fullName)
		if !ok {
			continue
		}
		orgKey := strings.ToLower(owner)
		if _, seen := seenOrgs[orgKey]; !seen {
			seenOrgs[orgKey] = struct{}{}
			if orgRunners, err := m.inspector.ListOrgRunners(ctx, owner); err == nil {
				directRunnersOK = true
				directRunners = append(directRunners, orgRunners...)
			}
		}
		if repoRunners, err := m.inspector.ListRepoRunners(ctx, owner, repo); err == nil {
			directRunnersOK = true
			directRunners = append(directRunners, repoRunners...)
		}
		if q, err := m.inspector.ListRepoJobs(ctx, owner, repo, "queued", 50); err == nil {
			jobsOK = true
			queuedJobs = append(queuedJobs, q...)
		}
		if r, err := m.inspector.ListRepoJobs(ctx, owner, repo, "in_progress", 50); err == nil {
			jobsOK = true
			runningJobs = append(runningJobs, r...)
		}
		if recent, err := m.inspector.ListRepoJobs(ctx, owner, repo, "", 20); err == nil {
			jobsOK = true
			recentJobs = append(recentJobs, recent...)
		}
	}

	if directRunnersOK {
		return buildSnapshot(ScopeOrgRepo, now, directRunners, queuedJobs, runningJobs)
	}
	if jobsOK {
		observed := synthesizeObservedRunners(now, runningJobs, recentJobs, queuedJobs)
		return buildSnapshot(ScopeRepoJobsOnly, now, observed, queuedJobs, runningJobs)
	}
	return unavailableSnapshot(now)
}

func (m *Monitor) managedRepos(ctx context.Context) []string {
	if m.knownRepos == nil {
		return nil
	}
	repos, err := m.knownRepos(ctx)
	if err != nil {
		return nil
	}
	var gp domain.GlobalPolicy
	hasPolicy := m.policyFn != nil
	if hasPolicy {
		gp = m.policyFn()
	}
	out := make([]string, 0, len(repos))
	seen := make(map[string]struct{}, len(repos))
	for _, kr := range repos {
		full := strings.TrimSpace(kr.FullName)
		if full == "" {
			continue
		}
		if hasPolicy && !gp.IsRepoAllowed(full) {
			continue
		}
		key := strings.ToLower(full)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, full)
	}
	sort.Strings(out)
	return out
}

func unavailableSnapshot(now time.Time) Snapshot {
	return Snapshot{
		ProbeScope:    ScopeUnavailable,
		ObservedAt:    now,
		Runners:       []RunnerView{},
		LabelBacklogs: []LabelBacklog{},
		RepoBacklogs:  []RepoBacklog{},
	}
}

func isIgnorableProbeErr(err error) bool {
	return errors.Is(err, domain.ErrPermissionDenied) || errors.Is(err, domain.ErrNotFound)
}

func splitRepo(full string) (string, string, bool) {
	parts := strings.SplitN(strings.TrimSpace(full), "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}
