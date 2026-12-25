package scheduler

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/runnermon"
)

type stubRunnerMonitor struct {
	mu   sync.RWMutex
	snap runnermon.Snapshot
}

func (s *stubRunnerMonitor) Snapshot() runnermon.Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snap.Clone()
}

func (s *stubRunnerMonitor) Set(snap runnermon.Snapshot) {
	s.mu.Lock()
	s.snap = snap
	s.mu.Unlock()
}

type captureNotifier struct {
	mu     sync.Mutex
	events []string
}

func (c *captureNotifier) Notify(event, _ string, _ map[string]any) {
	c.mu.Lock()
	c.events = append(c.events, event)
	c.mu.Unlock()
}

func (c *captureNotifier) Count(event string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, ev := range c.events {
		if ev == event {
			n++
		}
	}
	return n
}

func TestRunnerBackpressure_CapsSpeculativeDepthWhenWaitingBacklogHigh(t *testing.T) {
	ctx := context.Background()
	gp := trainTestPolicy(2)
	gp.RunnerBackpressureEnabled = true
	gp.RunnerBackpressureWaitingThreshold = 3

	eng, ff, _, st := newTestHarness(t, gp, []domain.RunnerPool{
		{Name: "ci", Enabled: true, MaxActive: 2, RepoPatterns: []string{"lab/*"}},
	})
	protectVerifiedTestRepo(ff)
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR(testVerifiedRepo, forge.PullRequest{
		Number: 1, Title: "PR 1", HeadBranch: "f1", HeadSHA: "s0-head", MergeBase: "base", Mergeable: true, Labels: q,
	})
	eng.WithGitBuilder(newTrainTestBuilder(ff))

	mon := &stubRunnerMonitor{snap: runnermon.Snapshot{
		ProbeScope:       runnermon.ScopeRepoJobsOnly,
		OnlineCount:      1,
		WaitingJobsTotal: 3,
		RepoBacklogs: []runnermon.RepoBacklog{
			{RepoFullName: testVerifiedRepo, WaitingJobs: 3, RunningJobs: 1},
		},
	}}
	eng.WithRunnerMonitor(mon)

	setVerifiedRunState(ff, testVerifiedRepo, 10, 100, 1, "s0-head", "in_progress", "")
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	// Slot 0 starts for PR #1. Now enqueue PR #2 while backlog >= threshold.
	ff.addPR(testVerifiedRepo, forge.PullRequest{
		Number: 2, Title: "PR 2", HeadBranch: "f2", HeadSHA: "s1-head", MergeBase: "base", Mergeable: true, Labels: q,
	})
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("reconcile 2: %v", err)
	}
	if it1, _ := st.GetOpenQueueItem(ctx, testVerifiedRepo, 1); it1 == nil || !it1.State.IsActive() {
		t.Fatalf("expected PR #1 active in slot 0, got %+v", it1)
	}
	if it2, _ := st.GetOpenQueueItem(ctx, testVerifiedRepo, 2); it2 == nil || it2.State != domain.StateQueued {
		t.Fatalf("expected PR #2 held in QUEUED under backpressure, got %+v", it2)
	}
	if batches, _ := st.ListActiveBatchesByRepo(ctx, testVerifiedRepo); len(batches) != 0 {
		t.Fatalf("expected 0 speculative trailing batches while backpressured, got %d", len(batches))
	}

	// Lower waiting backlog below threshold -> trailing speculative slot starts.
	mon.Set(runnermon.Snapshot{
		ProbeScope:       runnermon.ScopeRepoJobsOnly,
		OnlineCount:      1,
		WaitingJobsTotal: 2,
		RepoBacklogs: []runnermon.RepoBacklog{
			{RepoFullName: testVerifiedRepo, WaitingJobs: 2, RunningJobs: 1},
		},
	})
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("reconcile 3: %v", err)
	}
	batches, _ := st.ListActiveBatchesByRepo(ctx, testVerifiedRepo)
	if len(batches) != 1 || batches[0].TrainPosition != 1 {
		t.Fatalf("expected speculative slot 1 to start once backlog drops, got %+v", batches)
	}
}

func TestRunnerBackpressure_ZeroOnlineRunnersPausesAdmissionAndDebouncesAlert(t *testing.T) {
	ctx := context.Background()
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.RunnerBackpressureEnabled = true

	eng, ff, _, st := newTestHarness(t, gp, nil)
	protectVerifiedTestRepo(ff)
	now := time.Date(2026, 12, 22, 18, 0, 0, 0, time.UTC)
	eng.now = func() time.Time { return now }

	notif := &captureNotifier{}
	eng.WithNotifier(notif)
	mon := &stubRunnerMonitor{snap: runnermon.Snapshot{
		ProbeScope:   runnermon.ScopeAdmin,
		OnlineCount:  0,
		OfflineCount: 2,
		StaleCount:   1,
		Runners: []runnermon.RunnerView{
			{ID: 1, Name: "r1", Online: false},
			{ID: 2, Name: "r2", Online: false, Stale: true},
		},
	}}
	eng.WithRunnerMonitor(mon)

	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR(testVerifiedRepo, forge.PullRequest{
		Number: 1, Title: "Wait safely", BaseBranch: "main", HeadBranch: "f1", HeadSHA: "h1", MergeBase: "base", Mergeable: true, Labels: q,
	})

	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	it, _ := st.GetOpenQueueItem(ctx, testVerifiedRepo, 1)
	if it == nil || it.State != domain.StateQueued {
		t.Fatalf("expected PR #1 to stay QUEUED without ejection, got %+v", it)
	}
	if notif.Count(domain.NotifyEventRunnerOffline) != 1 {
		t.Fatalf("expected 1 runner_offline notification, got %d", notif.Count(domain.NotifyEventRunnerOffline))
	}

	// Second reconcile 5 minutes later should NOT emit duplicate alert.
	now = now.Add(5 * time.Minute)
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("reconcile 2: %v", err)
	}
	if notif.Count(domain.NotifyEventRunnerOffline) != 1 {
		t.Fatalf("expected debounced notification count 1, got %d", notif.Count(domain.NotifyEventRunnerOffline))
	}

	// After 15 minutes debounce expires -> emits second alert.
	now = now.Add(11 * time.Minute)
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("reconcile 3: %v", err)
	}
	if notif.Count(domain.NotifyEventRunnerOffline) != 2 {
		t.Fatalf("expected second alert after 15m window, got %d", notif.Count(domain.NotifyEventRunnerOffline))
	}

	// Non-admin degraded scope (repo_jobs_only) must NOT pause admission even if observed runners is 0.
	mon.Set(runnermon.Snapshot{
		ProbeScope:  runnermon.ScopeRepoJobsOnly,
		OnlineCount: 0,
		Runners:     []runnermon.RunnerView{{ID: 9, Name: "old", Online: false, ObservedOnly: true}},
	})
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("reconcile 4: %v", err)
	}
	itAfter, _ := st.GetOpenQueueItem(ctx, testVerifiedRepo, 1)
	if itAfter == nil || !itAfter.State.IsActive() {
		t.Fatalf("expected PR #1 admitted under repo_jobs_only scope, got %+v", itAfter)
	}
}

func TestRunnerBackpressure_AccountsForSiblingRepoInSamePool(t *testing.T) {
	gp := trainTestPolicy(2)
	gp.RunnerBackpressureEnabled = true
	gp.RunnerBackpressureWaitingThreshold = 3

	eng, _, _, _ := newTestHarness(t, gp, []domain.RunnerPool{
		{Name: "ci", Enabled: true, MaxActive: 2, RepoPatterns: []string{"lab/*"}},
		{Name: "other", Enabled: true, MaxActive: 2, RepoPatterns: []string{"other/*"}},
	})
	mon := &stubRunnerMonitor{snap: runnermon.Snapshot{
		ProbeScope:       runnermon.ScopeRepoJobsOnly,
		OnlineCount:      1,
		WaitingJobsTotal: 4,
		RepoBacklogs: []runnermon.RepoBacklog{
			{RepoFullName: "lab/sibling", WaitingJobs: 4, RunningJobs: 1},
		},
	}}
	eng.WithRunnerMonitor(mon)

	eff := domain.EffectivePolicy{GlobalPolicy: gp}
	if !eng.isSpeculativeBackpressured(eff, "lab/game") {
		t.Fatal("expected sibling-repo waiting jobs in the same shared pool to trigger backpressure")
	}

	// Waiting jobs in an unrelated pool must NOT backpressure lab/game.
	mon.Set(runnermon.Snapshot{
		ProbeScope:       runnermon.ScopeRepoJobsOnly,
		OnlineCount:      1,
		WaitingJobsTotal: 5,
		RepoBacklogs: []runnermon.RepoBacklog{
			{RepoFullName: "other/service", WaitingJobs: 5, RunningJobs: 1},
		},
	})
	if eng.isSpeculativeBackpressured(eff, "lab/game") {
		t.Fatal("unrelated pool backlog must not backpressure lab/game")
	}
}
