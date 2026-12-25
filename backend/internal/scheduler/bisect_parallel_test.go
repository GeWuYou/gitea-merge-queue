package scheduler

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/runnermon"
)

type staticTestRunnerMon struct {
	snap runnermon.Snapshot
}

func (s staticTestRunnerMon) Snapshot() runnermon.Snapshot { return s.snap }

func TestParallelBisect_LaunchesLeftAndRightWhenPoolCapacityAllows(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMaxSize = 4
	gp.BatchMinWaitSec = 0
	gp.BatchFallbackStrategy = "bisect"
	gp.CancelSupersededMainCI = false

	pools := []domain.RunnerPool{{
		Name:         "parallel",
		MaxActive:    2,
		RepoPatterns: []string{"*"},
		Enabled:      true,
	}}
	eng, ff, _, st := newTestHarness(t, gp, pools)
	eng.WithGitBuilder(newStaticBatchBuilder(ff, ""))

	ff.addRepo("acme/app", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	for _, n := range []int{1, 2, 3, 4} {
		ff.addPR("acme/app", forge.PullRequest{
			Number: n, HeadSHA: fmt.Sprintf("h%d", n), MergeBase: "main-0", Mergeable: true, Labels: q,
		})
	}

	ctx := context.Background()
	// Reconcile 1: launches initial 4-PR batch.
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	initial, err := st.ListActiveBatchesByRepo(ctx, "acme/app")
	if err != nil || len(initial) != 1 || len(initial[0].MemberPRs) != 4 {
		t.Fatalf("expected 1 initial 4-PR batch, got %+v err=%v", initial, err)
	}
	parentID := initial[0].ID

	// Fail CI on the 4-PR batch -> launches BOTH left [#1, #2] and right [#3, #4] in parallel!
	ff.setStatus("acme/app", initial[0].BatchHeadSHA, "CI", "failure")
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 2 (fail -> parallel bisect): %v", err)
	}

	bisects, err := st.ListActiveBatchesByRepo(ctx, "acme/app")
	if err != nil || len(bisects) != 2 {
		t.Fatalf("expected 2 concurrent bisect batches (left + right), got %+v err=%v", bisects, err)
	}

	left, right := bisects[0], bisects[1]
	assertParallelBisectPair(t, left, right, parentID)

	// Left fails CI while Right passes CI: Right must merge independently without being cascade-aborted by Left!
	ff.setStatus("acme/app", left.BatchHeadSHA, "CI", "failure")
	ff.setStatus("acme/app", right.BatchHeadSHA, "CI", "success")
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 3 (left fails, right passes): %v", err)
	}

	for _, n := range []int{3, 4} {
		if !ff.pulls[fmt.Sprintf("acme/app#%d", n)].Merged {
			t.Fatalf("expected right bisect PR #%d merged independently, pull=%+v", n, ff.pulls[fmt.Sprintf("acme/app#%d", n)])
		}
	}
	// Left's members (#1, #2) fell back to ForceSerial after 2-PR bisect failure (or #1 already started serial verification).
	for _, n := range []int{1, 2} {
		it, err := st.GetOpenQueueItem(ctx, "acme/app", n)
		if err != nil || it == nil || !it.ForceSerial {
			t.Fatalf("expected left bisect PR #%d ForceSerial=true after failure, got %+v err=%v", n, it, err)
		}
	}
}

func assertParallelBisectPair(t *testing.T, left, right domain.QueueBatch, parentID string) {
	t.Helper()
	if left.TrainPosition != 0 || left.BisectSide != "left" || !slices.Equal(left.MemberPRs, []int{1, 2}) {
		t.Fatalf("unexpected left bisect batch: %+v", left)
	}
	if right.TrainPosition != 1 || right.BisectSide != "right" || !slices.Equal(right.MemberPRs, []int{3, 4}) {
		t.Fatalf("unexpected right bisect batch: %+v", right)
	}
	for _, b := range []domain.QueueBatch{left, right} {
		if b.CandidateKind != domain.CandidateKindBisect {
			t.Fatalf("expected CandidateKindBisect on %s, got %q", b.BisectSide, b.CandidateKind)
		}
		if b.BisectParentID != parentID || b.BisectDepth != 1 {
			t.Fatalf("expected BisectParentID=%s BisectDepth=1 on %s, got parent=%s depth=%d", parentID, b.BisectSide, b.BisectParentID, b.BisectDepth)
		}
		if b.ParentBatchID != "" || b.BaseSHA != "main-0" {
			t.Fatalf("expected independent baseSHA=main-0 with empty ParentBatchID on %s, got parent=%q base=%q", b.BisectSide, b.ParentBatchID, b.BaseSHA)
		}
	}
}

func TestParallelBisect_RightDefersMergeWhileLeftIsMerging(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMaxSize = 4
	gp.BatchMinWaitSec = 0
	gp.BatchFallbackStrategy = "bisect"
	gp.CancelSupersededMainCI = false

	pools := []domain.RunnerPool{{
		Name:         "parallel",
		MaxActive:    2,
		RepoPatterns: []string{"*"},
		Enabled:      true,
	}}
	eng, ff, _, st := newTestHarness(t, gp, pools)
	eng.WithGitBuilder(newStaticBatchBuilder(ff, ""))

	ff.addRepo("acme/app", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	for _, n := range []int{1, 2, 3, 4} {
		ff.addPR("acme/app", forge.PullRequest{
			Number: n, HeadSHA: fmt.Sprintf("h%d", n), MergeBase: "main-0", Mergeable: true, Labels: q,
		})
	}

	ctx := context.Background()
	_ = eng.ReconcileRepo(ctx, "acme", "app")
	initial, _ := st.ListActiveBatchesByRepo(ctx, "acme/app")
	ff.setStatus("acme/app", initial[0].BatchHeadSHA, "CI", "failure")
	_ = eng.ReconcileRepo(ctx, "acme", "app")

	bisects, _ := st.ListActiveBatchesByRepo(ctx, "acme/app")
	if len(bisects) != 2 {
		t.Fatalf("expected 2 bisect batches, got %+v", bisects)
	}
	left, right := bisects[0], bisects[1]

	// Put Left into pending BatchMerging state; mark Right CI green.
	left.State = domain.BatchMerging
	left.LastError = "Merge write pending candidate PR readback"
	if err := st.UpdateBatch(ctx, left); err != nil {
		t.Fatalf("UpdateBatch left: %v", err)
	}
	ff.setStatus("acme/app", right.BatchHeadSHA, "CI", "success")

	// Advance trailing bisect batches directly — Right must NOT enter MERGING while Left is MERGING.
	eff := eng.policy.Effective(ctx, "acme", "app", "main")
	repoInfo, _ := ff.GetRepo(ctx, "acme", "app")
	openPRs, _ := ff.ListOpenPulls(ctx, "acme", "app")
	items, _ := st.ListOpenQueueItemsByRepo(ctx, "acme/app")
	eng.advanceTrailingBatches(ctx, "acme", "app", repoInfo, eff, indexPullRequests(openPRs), indexQueueItems(items))

	after, _ := st.ListActiveBatchesByRepo(ctx, "acme/app")
	if len(after) != 2 || after[1].ID != right.ID || after[1].State != domain.BatchWaitingCI {
		t.Fatalf("expected right bisect batch to stay WAITING_CI while left is MERGING, got %+v", after)
	}
}

func TestParallelBisect_FallsBackToSerialWhenPoolCapacityOneOrBackpressured(t *testing.T) {
	t.Run("pool MaxActive=1 preserves serial halving and tags bisect", func(t *testing.T) {
		gp := domain.DefaultGlobalPolicy()
		gp.DryRun = false
		gp.BatchEnabled = true
		gp.BatchMaxSize = 4
		gp.BatchMinWaitSec = 0
		gp.BatchFallbackStrategy = "bisect"
		gp.CancelSupersededMainCI = false

		eng, ff, _, st := newTestHarness(t, gp, nil) // default pool MaxActive=1
		eng.WithGitBuilder(newStaticBatchBuilder(ff, ""))

		ff.addRepo("acme/app", "main-0")
		q := []forge.Label{{ID: 1, Name: "merge-queue"}}
		for _, n := range []int{1, 2, 3, 4} {
			ff.addPR("acme/app", forge.PullRequest{
				Number: n, HeadSHA: fmt.Sprintf("h%d", n), MergeBase: "main-0", Mergeable: true, Labels: q,
			})
		}

		ctx := context.Background()
		_ = eng.ReconcileRepo(ctx, "acme", "app")
		initial, _ := st.ListActiveBatchesByRepo(ctx, "acme/app")
		parentID := initial[0].ID

		ff.setStatus("acme/app", initial[0].BatchHeadSHA, "CI", "failure")
		_ = eng.ReconcileRepo(ctx, "acme", "app")
		_ = eng.ReconcileRepo(ctx, "acme", "app")

		batches, _ := st.ListActiveBatchesByRepo(ctx, "acme/app")
		if len(batches) != 1 || len(batches[0].MemberPRs) != 2 {
			t.Fatalf("expected single halved 2-PR batch when MaxActive=1, got %+v", batches)
		}
		if batches[0].CandidateKind != domain.CandidateKindBisect || batches[0].BisectParentID != parentID || batches[0].BisectDepth != 1 {
			t.Fatalf("expected serial bisect metadata persisted, got %+v", batches[0])
		}
	})

	t.Run("runner backpressure falls back to serial halving despite MaxActive>=2", func(t *testing.T) {
		gp := domain.DefaultGlobalPolicy()
		gp.DryRun = false
		gp.BatchEnabled = true
		gp.BatchMaxSize = 4
		gp.BatchMinWaitSec = 0
		gp.BatchFallbackStrategy = "bisect"
		gp.RunnerBackpressureEnabled = true
		gp.RunnerBackpressureWaitingThreshold = 3
		gp.CancelSupersededMainCI = false

		pools := []domain.RunnerPool{{
			Name:         "parallel",
			MaxActive:    2,
			RepoPatterns: []string{"*"},
			Enabled:      true,
		}}
		eng, ff, _, st := newTestHarness(t, gp, pools)
		eng.WithGitBuilder(newStaticBatchBuilder(ff, ""))
		eng.WithRunnerMonitor(staticTestRunnerMon{snap: runnermon.Snapshot{
			ProbeScope:       runnermon.ScopeAdmin,
			OnlineCount:      2,
			WaitingJobsTotal: 5, // exceeds threshold 3 -> backpressure active
		}})

		ff.addRepo("acme/app", "main-0")
		q := []forge.Label{{ID: 1, Name: "merge-queue"}}
		for _, n := range []int{1, 2, 3, 4} {
			ff.addPR("acme/app", forge.PullRequest{
				Number: n, HeadSHA: fmt.Sprintf("h%d", n), MergeBase: "main-0", Mergeable: true, Labels: q,
			})
		}

		ctx := context.Background()
		_ = eng.ReconcileRepo(ctx, "acme", "app")
		initial, _ := st.ListActiveBatchesByRepo(ctx, "acme/app")
		ff.setStatus("acme/app", initial[0].BatchHeadSHA, "CI", "failure")
		_ = eng.ReconcileRepo(ctx, "acme", "app")
		_ = eng.ReconcileRepo(ctx, "acme", "app")

		batches, _ := st.ListActiveBatchesByRepo(ctx, "acme/app")
		if len(batches) != 1 || len(batches[0].MemberPRs) != 2 || batches[0].CandidateKind != domain.CandidateKindBisect {
			t.Fatalf("expected serial halved bisect batch under backpressure, got %+v", batches)
		}
	})
}
