package scheduler

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/store"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
)

type diagFakeForge struct {
	*fakeForge
	rerunFailedIDs []int64
	rerunFailedErr error
	jobLogs        map[int64]string
}

var _ forge.ActionJobDiagnostics = (*diagFakeForge)(nil)

func newDiagFakeForge() *diagFakeForge {
	return &diagFakeForge{
		fakeForge: newFakeForge(),
		jobLogs:   make(map[int64]string),
	}
}

func (f *diagFakeForge) RerunFailedActionJobs(_ context.Context, _, _ string, runID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rerunFailedIDs = append(f.rerunFailedIDs, runID)
	return f.rerunFailedErr
}

func (f *diagFakeForge) GetActionJobLog(_ context.Context, _, _ string, jobID int64) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if logText, ok := f.jobLogs[jobID]; ok {
		return logText, nil
	}
	return "", domain.ErrNotFound
}

func newJobResilienceEnv(t *testing.T, mutatePolicy func(*domain.GlobalPolicy)) (*Engine, *sqlite.Store, *diagFakeForge, *time.Time) {
	t.Helper()
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "resilience.db")
	st, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.CITimeoutMin = 10
	if mutatePolicy != nil {
		mutatePolicy(&gp)
	}
	if err := st.SeedGlobalPolicy(ctx, gp); err != nil {
		t.Fatalf("seed global policy: %v", err)
	}
	ff := newDiagFakeForge()
	ff.addRepo("acme/app", "base-sha")
	pm, err := policy.NewManager(ctx, st, ff, nil)
	if err != nil {
		t.Fatalf("policy manager: %v", err)
	}
	eng := NewEngine(st, ff, pm, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	curNow := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	eng.now = func() time.Time { return curNow }
	return eng, st, ff, &curNow
}

func TestEarlyFailFastCancelsInProgressRunAndAttachesLogs(t *testing.T) {
	ctx := context.Background()
	eng, st, ff, _ := newJobResilienceEnv(t, func(gp *domain.GlobalPolicy) {
		gp.CIEarlyFailFast = true
		gp.RequiredChecksMode = "explicit"
		gp.ExplicitRequiredChecks = []string{"CI / CI Result (pull_request)"}
	})
	ff.addPR("acme/app", forge.PullRequest{
		Number: 10, Title: "Early fail PR", State: "open", Mergeable: true,
		BaseBranch: "main", BaseSHA: "base-sha", MergeBase: "base-sha",
		HeadBranch: "feat/early", HeadSHA: "head-10",
		Labels: []forge.Label{{ID: 1, Name: "merge-queue"}},
	})
	ff.setStatus("acme/app", "head-10", "CI / CI Result (pull_request)", "pending")
	ff.runs["acme/app"] = []forge.ActionRun{{
		ID: 500, RunNumber: 12, Path: "ci.yml", Event: "pull_request",
		Status: "in_progress", HeadSHA: "head-10", PullNumbers: []int{10},
		HTMLURL: "https://forge.example/acme/app/actions/runs/500",
	}}
	ff.runJobs = map[int64][]forge.ActionJob{
		500: {
			{ID: 501, Name: "backend-test", Status: "completed", Conclusion: "failure", HTMLURL: "https://forge.example/acme/app/actions/runs/500/jobs/501"},
			{ID: 502, Name: "frontend-build", Status: "in_progress"},
			{ID: 503, Name: "CI Result", Status: "queued"},
		},
	}
	ff.jobLogs[501] = "FAIL: TestWidget expected 42 got 0"

	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile failed: %v", err)
	}

	if len(ff.cancelledIDs) != 1 || ff.cancelledIDs[0] != 500 {
		t.Fatalf("expected run 500 to be cancelled early, got %v", ff.cancelledIDs)
	}
	items, total, err := st.ListTerminalQueueItems(ctx, store.HistoryFilter{RepoFullName: "acme/app"})
	if err != nil || total != 1 || items[0].State != domain.StateEjected {
		t.Fatalf("expected PR #10 ejected, got total=%d items=%+v err=%v", total, items, err)
	}
	if len(items[0].CIObservation.FailedJobs) != 1 || items[0].CIObservation.FailedJobs[0].Name != "backend-test" {
		t.Fatalf("expected failed job summary persisted, got %+v", items[0].CIObservation.FailedJobs)
	}
	if !strings.Contains(items[0].CIObservation.FailedJobs[0].LogTail, "TestWidget") {
		t.Fatalf("expected log tail persisted, got %q", items[0].CIObservation.FailedJobs[0].LogTail)
	}
	if len(ff.comments) == 0 || !strings.Contains(ff.comments[len(ff.comments)-1], "<details><summary>Failed job logs (1)</summary>") {
		t.Fatalf("expected collapsible failed job log details in eject comment, got %v", ff.comments)
	}
	evs, _, _ := st.ListEvents(ctx, store.EventFilter{RepoFullName: "acme/app", Kind: string(domain.QueueEventCIEarlyFailFast)})
	if len(evs) != 1 {
		t.Fatalf("expected 1 ci_early_fail_fast audit event, got %d", len(evs))
	}
}

func TestFlakyRetryWaitsForCompletedAndPersistsAcrossRestart(t *testing.T) {
	ctx := context.Background()
	eng, st, ff, curNow := newJobResilienceEnv(t, func(gp *domain.GlobalPolicy) {
		gp.CIEarlyFailFast = true
		gp.CIFlakyRetryMax = 1
		gp.CIFlakyRetryMaxFailedJobs = 2
		gp.CIFlakyRetryJobPatterns = []string{"e2e-*"}
	})
	ff.addPR("acme/app", forge.PullRequest{
		Number: 11, Title: "Flaky PR", State: "open", Mergeable: true,
		BaseBranch: "main", BaseSHA: "base-sha", MergeBase: "base-sha",
		HeadBranch: "feat/flaky", HeadSHA: "head-11",
		Labels: []forge.Label{{ID: 1, Name: "merge-queue"}},
	})
	ff.runs["acme/app"] = []forge.ActionRun{{
		ID: 600, RunNumber: 20, Path: "ci.yml", Event: "pull_request",
		Status: "in_progress", HeadSHA: "head-11", PullNumbers: []int{11},
		HTMLURL: "https://forge.example/acme/app/actions/runs/600",
	}}
	ff.runJobs = map[int64][]forge.ActionJob{
		600: {
			{ID: 601, Name: "e2e-smoke", Status: "completed", Conclusion: "failure", StartedAt: curNow.Add(-time.Minute)},
			{ID: 602, Name: "unit-tests", Status: "in_progress", StartedAt: curNow.Add(-time.Minute)},
		},
	}

	// Step 1: While in_progress and flaky-retry eligible, MUST NOT cancel or call rerun-failed-jobs yet!
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile in_progress failed: %v", err)
	}
	if len(ff.cancelledIDs) != 0 || len(ff.rerunFailedIDs) != 0 {
		t.Fatalf("must not cancel or rerun while in_progress: cancelled=%v rerun=%v", ff.cancelledIDs, ff.rerunFailedIDs)
	}

	// Step 2: Run completes with failure -> calls RerunFailedActionJobs once and keeps PR alive!
	ff.runs["acme/app"][0].Status = "completed"
	ff.runs["acme/app"][0].Conclusion = "failure"
	ff.runJobs[600][1].Status = "completed"
	ff.runJobs[600][1].Conclusion = "success"
	*curNow = curNow.Add(15 * time.Second)

	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile completed failed: %v", err)
	}
	if len(ff.rerunFailedIDs) != 1 || ff.rerunFailedIDs[0] != 600 {
		t.Fatalf("expected 1 rerun-failed call for run 600, got %v", ff.rerunFailedIDs)
	}
	openItem, err := st.GetOpenQueueItem(ctx, "acme/app", 11)
	if err != nil || openItem == nil || openItem.State != domain.StateWaitingCI {
		t.Fatalf("expected PR #11 still WAITING_CI after flaky retry, got %+v err=%v", openItem, err)
	}

	// Step 3: Simulate restart with a fresh Engine sharing SQLite store after cooldown;
	// retry budget (1/1) is already exhausted in audit_events, so next failure ejects PR cleanly!
	pm2, err := policy.NewManager(ctx, st, ff, nil)
	if err != nil {
		t.Fatal(err)
	}
	eng2 := NewEngine(st, ff, pm2, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	*curNow = curNow.Add(45 * time.Second)
	eng2.now = func() time.Time { return *curNow }

	ff.jobLogs[601] = "Playwright timeout waiting for selector"
	if err := eng2.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile after restart failed: %v", err)
	}
	if len(ff.rerunFailedIDs) != 1 {
		t.Fatalf("expected no second rerun after restart (budget 1 exhausted), got %v", ff.rerunFailedIDs)
	}
	if openItem, _ := st.GetOpenQueueItem(ctx, "acme/app", 11); openItem != nil {
		t.Fatalf("expected PR #11 ejected after retry budget exhausted, still open: %+v", openItem)
	}
}

func TestQueueWaitVsExecTimeoutSplit(t *testing.T) {
	ctx := context.Background()
	eng, st, ff, curNow := newJobResilienceEnv(t, func(gp *domain.GlobalPolicy) {
		gp.CITimeoutMin = 10
		gp.CIQueueWaitTimeoutMin = 30
	})
	ff.addPR("acme/app", forge.PullRequest{
		Number: 12, Title: "Queued Runner PR", State: "open", Mergeable: true,
		BaseBranch: "main", BaseSHA: "base-sha", MergeBase: "base-sha",
		HeadBranch: "feat/wait", HeadSHA: "head-12",
		Labels: []forge.Label{{ID: 1, Name: "merge-queue"}},
	})
	ff.runs["acme/app"] = []forge.ActionRun{{
		ID: 700, RunNumber: 30, Path: "ci.yml", Event: "pull_request",
		Status: "queued", HeadSHA: "head-12", PullNumbers: []int{12},
	}}
	ff.runJobs = map[int64][]forge.ActionJob{
		700: {{ID: 701, Name: "build", Status: "queued"}}, // StartedAt is zero -> waiting for runner
	}

	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatal(err)
	}
	// Advance 20 minutes (> ci_timeout_min=10m, < ci_queue_wait_timeout_min=30m): MUST NOT time out!
	*curNow = curNow.Add(20 * time.Minute)
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatal(err)
	}
	it, _ := st.GetOpenQueueItem(ctx, "acme/app", 12)
	if it == nil || !it.CIObservation.WaitingForRunner || it.CIObservation.QueueWaitSec < 1200 {
		t.Fatalf("expected PR #12 still waiting for runner at 20m, got %+v", it)
	}

	// Runner starts executing at T+20m. Advance to T+25m (5m exec < 10m ci_timeout_min): MUST NOT time out!
	ff.runs["acme/app"][0].Status = "in_progress"
	ff.runJobs[700][0].Status = "in_progress"
	ff.runJobs[700][0].StartedAt = *curNow
	*curNow = curNow.Add(5 * time.Minute)
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatal(err)
	}
	if it, _ := st.GetOpenQueueItem(ctx, "acme/app", 12); it == nil || it.CIObservation.WaitingForRunner {
		t.Fatalf("expected PR #12 running at T+25m (5m exec), got %+v", it)
	}

	// Advance another 6 minutes (11m exec >= 10m ci_timeout_min): MUST time out!
	*curNow = curNow.Add(6 * time.Minute)
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatal(err)
	}
	if it, _ := st.GetOpenQueueItem(ctx, "acme/app", 12); it != nil {
		t.Fatalf("expected PR #12 ejected on execution timeout, still open: %+v", it)
	}
}

func TestManualRerunFailed(t *testing.T) {
	ctx := context.Background()
	eng, st, ff, curNow := newJobResilienceEnv(t, nil)

	if err := eng.ManualRerunFailed(ctx, "acme", "app", 99); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for missing open item, got %v", err)
	}

	_, err := st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName: "acme/app", PRNumber: 15, BaseBranch: "main", HeadBranch: "feat/manual",
		HeadSHA: "head-15", State: domain.StateWaitingCI, EnqueuedAt: *curNow, StateEnteredAt: *curNow,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.ManualRerunFailed(ctx, "acme", "app", 15); !errors.Is(err, domain.ErrVersionConflict) {
		t.Fatalf("expected ErrVersionConflict when no completed failed run exists, got %v", err)
	}

	ff.runs["acme/app"] = []forge.ActionRun{{
		ID: 800, RunNumber: 40, Path: "ci.yml", Event: "pull_request",
		Status: "completed", Conclusion: "failure", HeadSHA: "head-15", PullNumbers: []int{15},
	}}
	if err := eng.ManualRerunFailed(ctx, "acme", "app", 15); err != nil {
		t.Fatalf("ManualRerunFailed failed: %v", err)
	}
	if len(ff.rerunFailedIDs) != 1 || ff.rerunFailedIDs[0] != 800 {
		t.Fatalf("expected rerun-failed called for run 800, got %v", ff.rerunFailedIDs)
	}
}

func TestSplitCITimeoutIgnoresEpochSentinelAndStaleRerunJobs(t *testing.T) {
	ctx := context.Background()
	eng, st, ff, curNow := newJobResilienceEnv(t, func(gp *domain.GlobalPolicy) {
		gp.CITimeoutMin = 150
		gp.CIQueueWaitTimeoutMin = 120
	})
	ff.addPR("acme/app", forge.PullRequest{
		Number: 20, Title: "Multi-job Aruhaia-like PR", State: "open", Mergeable: true,
		BaseBranch: "main", BaseSHA: "base-sha", MergeBase: "base-sha",
		HeadBranch: "feat/multi", HeadSHA: "head-20",
		Labels: []forge.Label{{ID: 1, Name: "merge-queue"}},
	})
	ff.runs["acme/app"] = []forge.ActionRun{{
		ID: 900, RunNumber: 50, Path: "ci.yaml", Event: "pull_request",
		Status: "in_progress", HeadSHA: "head-20", PullNumbers: []int{20},
	}}
	// Simulate Gitea returning 1970-01-01T00:00:00Z for an unstarted downstream job AND
	// prior-attempt completed jobs from 4 hours earlier after a rerun-failed-jobs reset.
	ff.runJobs = map[int64][]forge.ActionJob{
		900: {
			{ID: 901, Name: "lint", Status: "completed", Conclusion: "success", StartedAt: curNow.Add(-4 * time.Hour), CompletedAt: curNow.Add(-3*time.Hour - 50*time.Minute)},
			{ID: 902, Name: "e2e-admin", Status: "in_progress", StartedAt: curNow.Add(-2 * time.Second)},
			{ID: 903, Name: "e2e-layout", Status: "queued", StartedAt: time.Unix(0, 0).UTC()},
		},
	}

	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatal(err)
	}
	it, err := st.GetOpenQueueItem(ctx, "acme/app", 20)
	if err != nil || it == nil || it.State != domain.StateWaitingCI {
		t.Fatalf("expected PR #20 to remain WAITING_CI (not falsely timed out), got %+v err=%v", it, err)
	}

	// If only the rerun job is queued (not yet started) while prior passed jobs completed hours ago,
	// waitingForRunner must be true (no premature execution timeout).
	ff.runJobs[900][1] = forge.ActionJob{ID: 902, Name: "e2e-admin", Status: "queued", StartedAt: time.Unix(0, 0).UTC()}
	*curNow = curNow.Add(15 * time.Second)
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatal(err)
	}
	it, err = st.GetOpenQueueItem(ctx, "acme/app", 20)
	if err != nil || it == nil || !it.CIObservation.WaitingForRunner {
		t.Fatalf("expected PR #20 waiting for runner after stale jobs ignored, got %+v err=%v", it, err)
	}
}
