package runnermon

import (
	"context"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

type fakeInspectorForge struct {
	forge.Client
	adminRunners []forge.ActionRunner
	adminErr     error
	orgRunners   map[string][]forge.ActionRunner
	orgErr       error
	repoRunners  map[string][]forge.ActionRunner
	repoErr      error
	adminJobs    map[string][]forge.ActionQueuedJob
	repoJobs     map[string]map[string][]forge.ActionQueuedJob
	repoJobsErr  error
}

func (f *fakeInspectorForge) ListAdminRunners(context.Context) ([]forge.ActionRunner, error) {
	return f.adminRunners, f.adminErr
}

func (f *fakeInspectorForge) ListOrgRunners(_ context.Context, org string) ([]forge.ActionRunner, error) {
	if f.orgErr != nil {
		return nil, f.orgErr
	}
	return f.orgRunners[org], nil
}

func (f *fakeInspectorForge) ListRepoRunners(_ context.Context, owner, repo string) ([]forge.ActionRunner, error) {
	if f.repoErr != nil {
		return nil, f.repoErr
	}
	return f.repoRunners[owner+"/"+repo], nil
}

func (f *fakeInspectorForge) ListAdminJobs(_ context.Context, status string, _ int) ([]forge.ActionQueuedJob, error) {
	return f.adminJobs[status], nil
}

func (f *fakeInspectorForge) ListRepoJobs(_ context.Context, owner, repo, status string, _ int) ([]forge.ActionQueuedJob, error) {
	if f.repoJobsErr != nil {
		return nil, f.repoJobsErr
	}
	if byStatus, ok := f.repoJobs[owner+"/"+repo]; ok {
		return byStatus[status], nil
	}
	return nil, nil
}

func TestMonitorAdminProbeAndStaleClassification(t *testing.T) {
	now := time.Date(2026, 12, 22, 18, 0, 0, 0, time.UTC)
	fc := &fakeInspectorForge{
		adminRunners: []forge.ActionRunner{
			{ID: 1, Name: "host-a", Scope: "admin", Labels: []string{"ci-general"}, Status: "online", Online: true, Busy: true, LastOnline: now},
			{ID: 2, Name: "host-stale", Scope: "admin", Labels: []string{"ci-general"}, Status: "offline", Online: false, LastOnline: now.Add(-48 * time.Hour)},
		},
		adminJobs: map[string][]forge.ActionQueuedJob{
			"queued": {
				{ID: 101, RepoFullName: "acme/app", Status: "queued", Labels: []string{"ci-general"}, CreatedAt: now.Add(-120 * time.Second)},
				{ID: 102, RepoFullName: "acme/app", Status: "queued", Labels: []string{"ci-general"}, CreatedAt: now.Add(-30 * time.Second)},
			},
			"in_progress": {
				{ID: 100, RepoFullName: "acme/app", Status: "in_progress", Labels: []string{"ci-general"}, RunnerID: 1, RunnerName: "host-a"},
			},
		},
	}

	mon := New(Options{
		ForgeClient: fc,
		BotUser:     func() (forge.User, bool) { return forge.User{Login: "bot", IsAdmin: true}, true },
		Now:         func() time.Time { return now },
	})

	snap := mon.RefreshNow(context.Background())
	if snap.ProbeScope != ScopeAdmin {
		t.Fatalf("expected scope admin, got %q", snap.ProbeScope)
	}
	if snap.OnlineCount != 1 || snap.OfflineCount != 1 || snap.StaleCount != 1 {
		t.Fatalf("unexpected counts: %+v", snap)
	}
	if snap.WaitingJobsTotal != 2 || snap.RunningJobsTotal != 1 || snap.MaxWaitSec != 120 {
		t.Fatalf("unexpected job totals: %+v", snap)
	}
	if snap.RepoWaitingJobs("acme/app") != 2 {
		t.Fatalf("expected 2 waiting jobs for acme/app, got %d", snap.RepoWaitingJobs("acme/app"))
	}
	if len(snap.LabelBacklogs) != 1 || snap.LabelBacklogs[0].WaitingJobs != 2 || snap.LabelBacklogs[0].OnlineRunners != 1 || snap.LabelBacklogs[0].BusyRunners != 1 {
		t.Fatalf("unexpected label backlogs: %+v", snap.LabelBacklogs)
	}
}

func TestMonitorNonAdminDegradesToRepoJobsOnlyObservedRunners(t *testing.T) {
	now := time.Date(2026, 12, 22, 18, 0, 0, 0, time.UTC)
	fc := &fakeInspectorForge{
		orgErr:  domain.ErrPermissionDenied,
		repoErr: domain.ErrPermissionDenied,
		repoJobs: map[string]map[string][]forge.ActionQueuedJob{
			"acme/app": {
				"queued": {
					{ID: 201, RepoFullName: "acme/app", Status: "queued", Labels: []string{"linux"}, CreatedAt: now.Add(-45 * time.Second)},
				},
				"in_progress": {
					{ID: 202, RepoFullName: "acme/app", Status: "in_progress", Labels: []string{"linux"}, RunnerID: 7, RunnerName: "worker-7", StartedAt: now.Add(-10 * time.Second)},
				},
				"": {
					{ID: 200, RepoFullName: "acme/app", Status: "completed", Labels: []string{"docker"}, RunnerID: 7, RunnerName: "worker-7", StartedAt: now.Add(-2 * time.Hour)},
					{ID: 199, RepoFullName: "acme/app", Status: "completed", Labels: []string{"arm64"}, RunnerID: 8, RunnerName: "worker-8", StartedAt: now.Add(-3 * time.Hour)},
					{ID: 198, RepoFullName: "acme/app", Status: "completed", Labels: []string{"ci-heavy"}, RunnerID: 9, RunnerName: "worker-quiet", StartedAt: now.Add(-36 * time.Hour)},
				},
			},
		},
	}

	gp := domain.DefaultGlobalPolicy()
	mon := New(Options{
		ForgeClient: fc,
		BotUser:     func() (forge.User, bool) { return forge.User{Login: "bot", IsAdmin: false}, true },
		KnownRepos: func(context.Context) ([]domain.KnownRepo, error) {
			return []domain.KnownRepo{{FullName: "acme/app"}}, nil
		},
		GlobalPolicy: func() domain.GlobalPolicy { return gp },
		Now:          func() time.Time { return now },
	})

	snap := mon.RefreshNow(context.Background())
	if snap.ProbeScope != ScopeRepoJobsOnly {
		t.Fatalf("expected scope repo_jobs_only, got %q", snap.ProbeScope)
	}
	if snap.OnlineCount != 2 || snap.OfflineCount != 0 || snap.StaleCount != 0 || len(snap.Runners) != 3 {
		t.Fatalf("expected 2 observed online + 1 unverified idle with 0 offline/stale, got %+v", snap)
	}
	if !snap.Runners[0].ObservedOnly || !snap.Runners[0].Busy || snap.Runners[0].ID != 7 {
		t.Fatalf("expected busy observed runner 7 first, got %+v", snap.Runners[0])
	}
	if snap.Runners[2].ID != 9 || snap.Runners[2].Online || snap.Runners[2].Status != "unverified" {
		t.Fatalf("expected quiet >24h observed runner 9 marked unverified (not offline), got %+v", snap.Runners[2])
	}
	if len(snap.Runners[0].Labels) != 2 {
		t.Fatalf("expected merged labels [docker linux], got %v", snap.Runners[0].Labels)
	}
	if snap.WaitingJobsTotal != 1 || snap.RunningJobsTotal != 1 || snap.MaxWaitSec != 45 {
		t.Fatalf("unexpected job totals: %+v", snap)
	}
}

func TestMonitorUnavailableWhenForgeLacksRunnerInspector(t *testing.T) {
	mon := New(Options{
		ForgeClient: nil,
	})
	snap := mon.RefreshNow(context.Background())
	if snap.ProbeScope != ScopeUnavailable {
		t.Fatalf("expected unavailable scope, got %q", snap.ProbeScope)
	}
	if snap.Runners == nil || snap.LabelBacklogs == nil || snap.RepoBacklogs == nil {
		t.Fatalf("expected non-nil empty slices: %+v", snap)
	}
}

func TestMonitorCloseAndWaitDrainsBackgroundGoroutines(t *testing.T) {
	fc := &fakeInspectorForge{
		adminRunners: []forge.ActionRunner{{ID: 1, Name: "r1", Online: true, Status: "online"}},
	}
	mon := New(Options{
		ForgeClient: fc,
		BotUser:     func() (forge.User, bool) { return forge.User{Login: "bot", IsAdmin: true}, true },
		TTL:         50 * time.Millisecond,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mon.Start(ctx)
	_ = mon.Snapshot()

	waitCtx, waitCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer waitCancel()
	if err := mon.Wait(waitCtx); err != nil {
		t.Fatalf("Monitor.Wait failed: %v", err)
	}
}

type parallelLatencyForge struct {
	forge.Client
	delay    time.Duration
	orgCalls map[string]int
	nextID   int64
	mu       chan struct{}
}

func (f *parallelLatencyForge) ListAdminRunners(context.Context) ([]forge.ActionRunner, error) {
	return nil, domain.ErrPermissionDenied
}
func (f *parallelLatencyForge) ListAdminJobs(context.Context, string, int) ([]forge.ActionQueuedJob, error) {
	return nil, domain.ErrPermissionDenied
}
func (f *parallelLatencyForge) ListOrgRunners(ctx context.Context, org string) ([]forge.ActionRunner, error) {
	f.mu <- struct{}{}
	f.orgCalls[org]++
	<-f.mu
	select {
	case <-time.After(f.delay):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return []forge.ActionRunner{{ID: 1, Name: org + "-runner", Online: true, Status: "online"}}, nil
}
func (f *parallelLatencyForge) ListRepoRunners(ctx context.Context, _, _ string) ([]forge.ActionRunner, error) {
	select {
	case <-time.After(f.delay):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return nil, nil
}
func (f *parallelLatencyForge) ListRepoJobs(ctx context.Context, owner, repo, status string, _ int) ([]forge.ActionQueuedJob, error) {
	select {
	case <-time.After(f.delay):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if status == "queued" {
		f.mu <- struct{}{}
		f.nextID++
		id := f.nextID
		<-f.mu
		return []forge.ActionQueuedJob{{ID: id, RepoFullName: owner + "/" + repo, Status: "queued"}}, nil
	}
	return nil, nil
}

func TestMonitorParallelProbesDeduplicatesOrgs(t *testing.T) {
	fc := &parallelLatencyForge{
		delay:    25 * time.Millisecond,
		orgCalls: make(map[string]int),
		mu:       make(chan struct{}, 1),
	}
	repos := make([]domain.KnownRepo, 0, 14)
	for i := range 7 {
		repos = append(repos,
			domain.KnownRepo{FullName: "orgA/repo-" + string(rune('a'+i))},
			domain.KnownRepo{FullName: "orgB/repo-" + string(rune('a'+i))},
		)
	}
	mon := New(Options{
		ForgeClient: fc,
		BotUser:     func() (forge.User, bool) { return forge.User{Login: "bot", IsAdmin: false}, true },
		KnownRepos:  func(context.Context) ([]domain.KnownRepo, error) { return repos, nil },
	})

	start := time.Now()
	snap := mon.RefreshNow(context.Background())
	elapsed := time.Since(start)

	if snap.ProbeScope != ScopeOrgRepo {
		t.Fatalf("expected ScopeOrgRepo, got %q", snap.ProbeScope)
	}
	if snap.WaitingJobsTotal != 14 {
		t.Fatalf("expected 14 waiting jobs across 14 repos, got %d", snap.WaitingJobsTotal)
	}
	if fc.orgCalls["orgA"] != 1 || fc.orgCalls["orgB"] != 1 {
		t.Fatalf("expected deduplicated org runner calls (1 each), got %+v", fc.orgCalls)
	}
	// Sequential 14 repos * 4 calls * 25ms = 1400ms+; parallel 6 workers finishes in ~300ms.
	if elapsed > 900*time.Millisecond {
		t.Fatalf("expected parallel probe to finish well under sequential time, took %v", elapsed)
	}
}
