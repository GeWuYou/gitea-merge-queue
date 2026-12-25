package scheduler

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/store"
)

type countingRunsForge struct {
	*diagFakeForge
	listRunsCalls atomic.Int32
}

func (f *countingRunsForge) ListActionRuns(ctx context.Context, owner, repo string, limit int) ([]forge.ActionRun, error) {
	f.listRunsCalls.Add(1)
	return f.diagFakeForge.ListActionRuns(ctx, owner, repo, limit)
}

func TestReconcileSharesActionRunsCacheAcrossPhases(t *testing.T) {
	ctx := context.Background()
	eng, _, baseFF, _ := newJobResilienceEnv(t, func(gp *domain.GlobalPolicy) {
		gp.CIEarlyFailFast = true
		gp.CIQueueWaitTimeoutMin = 30
		gp.AutoReadySkipFailedCI = true
		gp.EnrollmentMode = "auto_ready"
		gp.CancelQueuedPRCI = true
	})
	cff := &countingRunsForge{diagFakeForge: baseFF}
	eng.forge = cff

	// Active head PR #1 + queued PR #2 with no preemptable active run -> all phases read the same cached snapshot.
	cff.addPR("acme/app", forge.PullRequest{
		Number: 1, Title: "Active PR", State: "open", Mergeable: true,
		BaseBranch: "main", BaseSHA: "base-sha", MergeBase: "base-sha",
		HeadBranch: "feat/one", HeadSHA: "head-1",
	})
	cff.addPR("acme/app", forge.PullRequest{
		Number: 2, Title: "Queued PR", State: "open", Mergeable: true,
		BaseBranch: "main", BaseSHA: "base-sha", MergeBase: "base-sha",
		HeadBranch: "feat/two", HeadSHA: "head-2",
	})
	cff.runs["acme/app"] = []forge.ActionRun{{
		ID: 401, RunNumber: 1, Path: "ci.yml", Event: "pull_request",
		Status: "in_progress", HeadSHA: "head-1", PullNumbers: []int{1},
	}}
	cff.runJobs = map[int64][]forge.ActionJob{
		401: {{ID: 4001, Name: "verify", Status: "in_progress", StartedAt: eng.now().Add(-10 * time.Second)}},
	}

	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile failed: %v", err)
	}
	if got := cff.listRunsCalls.Load(); got != 1 {
		t.Fatalf("expected exactly 1 ListActionRuns call across all reconcile phases, got %d", got)
	}
}

func TestQueuedPRCICancelDeduplicatesAuditEventsAcrossCooldown(t *testing.T) {
	ctx := context.Background()
	eng, st, ff, curNow := newJobResilienceEnv(t, func(gp *domain.GlobalPolicy) {
		gp.CancelQueuedPRCI = true
	})

	_, err := st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName: "acme/app", PRNumber: 1, BaseBranch: "main", HeadBranch: "feat/head",
		HeadSHA: "head-1", State: domain.StateWaitingCI, EnqueuedAt: *curNow, StateEnteredAt: *curNow,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName: "acme/app", PRNumber: 2, BaseBranch: "main", HeadBranch: "feat/queued",
		HeadSHA: "head-2", State: domain.StateQueued, EnqueuedAt: curNow.Add(time.Second), StateEnteredAt: curNow.Add(time.Second),
	})
	if err != nil {
		t.Fatal(err)
	}
	ff.runs["acme/app"] = []forge.ActionRun{{
		ID: 555, RunNumber: 9, Path: "ci.yml", Event: "pull_request",
		Status: "in_progress", HeadSHA: "head-2", PullNumbers: []int{2},
	}}

	// First cancel triggers API call + 1 audit event.
	eng.cancelPreemptedRepoQueuedCI(ctx, "acme", "app")
	if len(ff.cancelledIDs) != 1 {
		t.Fatalf("expected 1 cancel call, got %v", ff.cancelledIDs)
	}
	// Within 5m cooldown (e.g. +95s): must NOT call cancel again.
	*curNow = curNow.Add(95 * time.Second)
	eng.cancelPreemptedRepoQueuedCI(ctx, "acme", "app")
	if len(ff.cancelledIDs) != 1 {
		t.Fatalf("expected cooldown to suppress cancel at +95s, got %v", ff.cancelledIDs)
	}
	// After 5m cooldown (+6m): retries cancel if still running, but MUST NOT duplicate audit event.
	*curNow = curNow.Add(5 * time.Minute)
	eng.cancelPreemptedRepoQueuedCI(ctx, "acme", "app")
	if len(ff.cancelledIDs) != 2 {
		t.Fatalf("expected retry cancel after 5m cooldown, got %v", ff.cancelledIDs)
	}
	evs, _, err := st.ListEvents(ctx, store.EventFilter{
		RepoFullName: "acme/app",
		PRNumber:     2,
		Kind:         string(domain.QueueEventQueuedPRCICancelled),
	})
	if err != nil || len(evs) != 1 {
		t.Fatalf("expected 1 deduplicated queued_pr_ci_cancelled audit event, got %d (err=%v)", len(evs), err)
	}
}
