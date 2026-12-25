package scheduler

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/store"
)

func TestPriorityLane_UrgentPRsIsolateAndLaunchWithoutMinWait(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMaxSize = 4
	gp.BatchMinWaitSec = 60 // High wait window — urgent PR must NOT wait for normal PRs!
	gp.CancelSupersededMainCI = false

	eng, ff, _, st := newTestHarness(t, gp, nil)
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	eng.now = func() time.Time { return now }
	eng.WithGitBuilder(newStaticBatchBuilder(ff, ""))

	ff.addRepo("acme/app", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	urgentLabels := []forge.Label{{ID: 1, Name: "merge-queue"}, {ID: 2, Name: "priority/urgent"}}
	ff.addPR("acme/app", forge.PullRequest{Number: 1, Title: "Normal 1", HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("acme/app", forge.PullRequest{Number: 2, Title: "Normal 2", HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("acme/app", forge.PullRequest{Number: 3, Title: "Urgent Hotfix", HeadSHA: "h3", MergeBase: "main-0", Mergeable: true, Labels: urgentLabels})

	ctx := context.Background()
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	batches, err := st.ListActiveBatchesByRepo(ctx, "acme/app")
	if err != nil || len(batches) != 1 {
		t.Fatalf("expected 1 active priority batch, got %+v err=%v", batches, err)
	}
	b := batches[0]
	if b.CandidateKind != domain.CandidateKindPriority {
		t.Fatalf("expected CandidateKindPriority, got %q", b.CandidateKind)
	}
	if !slices.Equal(b.MemberPRs, []int{3}) {
		t.Fatalf("expected urgent PR #3 isolated from normal PRs, got members %v", b.MemberPRs)
	}

	// Normal PRs #1 and #2 must remain QUEUED (not mixed into the priority candidate).
	for _, n := range []int{1, 2} {
		it, err := st.GetOpenQueueItem(ctx, "acme/app", n)
		if err != nil || it == nil || it.State != domain.StateQueued {
			t.Fatalf("expected normal PR #%d to remain QUEUED, got %+v err=%v", n, it, err)
		}
	}
}

func TestPriorityLane_MultipleUrgentPRsBatchTogetherWithoutNormalPRs(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMaxSize = 4
	gp.BatchMinWaitSec = 60
	gp.CancelSupersededMainCI = false

	eng, ff, _, st := newTestHarness(t, gp, nil)
	eng.WithGitBuilder(newStaticBatchBuilder(ff, ""))

	ff.addRepo("acme/app", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	urgentLabels := []forge.Label{{ID: 1, Name: "merge-queue"}, {ID: 2, Name: "priority/urgent"}}
	ff.addPR("acme/app", forge.PullRequest{Number: 1, Title: "Normal 1", HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("acme/app", forge.PullRequest{Number: 2, Title: "Urgent 2", HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: urgentLabels})
	ff.addPR("acme/app", forge.PullRequest{Number: 3, Title: "Urgent 3", HeadSHA: "h3", MergeBase: "main-0", Mergeable: true, Labels: urgentLabels})

	ctx := context.Background()
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	batches, err := st.ListActiveBatchesByRepo(ctx, "acme/app")
	if err != nil || len(batches) != 1 {
		t.Fatalf("expected 1 active priority batch, got %+v err=%v", batches, err)
	}
	if batches[0].CandidateKind != domain.CandidateKindPriority {
		t.Fatalf("expected CandidateKindPriority, got %q", batches[0].CandidateKind)
	}
	if !slices.Equal(batches[0].MemberPRs, []int{2, 3}) {
		t.Fatalf("expected urgent PRs [#2, #3], got %v", batches[0].MemberPRs)
	}
}

func TestPreemptOnUrgent_DisabledDoesNotPreemptWaitingCIBatch(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMaxSize = 3
	gp.BatchMinWaitSec = 0
	gp.PreemptOnUrgent = false
	gp.CancelSupersededMainCI = false

	eng, ff, _, st := newTestHarness(t, gp, nil)
	eng.WithGitBuilder(newStaticBatchBuilder(ff, ""))

	ff.addRepo("acme/app", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("acme/app", forge.PullRequest{Number: 1, HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("acme/app", forge.PullRequest{Number: 2, HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q})

	ctx := context.Background()
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	initialBatches, _ := st.ListActiveBatchesByRepo(ctx, "acme/app")
	if len(initialBatches) != 1 || initialBatches[0].State != domain.BatchWaitingCI {
		t.Fatalf("expected 1 WAITING_CI batch, got %+v", initialBatches)
	}
	initialBatchID := initialBatches[0].ID

	// Urgent PR #3 arrives while PreemptOnUrgent=false.
	ff.addPR("acme/app", forge.PullRequest{
		Number: 3, HeadSHA: "h3", MergeBase: "main-0", Mergeable: true,
		Labels: []forge.Label{{ID: 1, Name: "merge-queue"}, {ID: 2, Name: "priority/urgent"}},
	})
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 2: %v", err)
	}

	afterBatches, _ := st.ListActiveBatchesByRepo(ctx, "acme/app")
	if len(afterBatches) != 1 || afterBatches[0].ID != initialBatchID {
		t.Fatalf("expected original batch %s undisturbed when PreemptOnUrgent=false, got %+v", initialBatchID, afterBatches)
	}
	it3, _ := st.GetOpenQueueItem(ctx, "acme/app", 3)
	if it3 == nil || it3.State != domain.StateQueued {
		t.Fatalf("expected urgent PR #3 to wait in QUEUED when PreemptOnUrgent=false, got %+v", it3)
	}
}

func TestPreemptOnUrgent_EnabledPreemptsWaitingCIBatchAndPromotesUrgent(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMaxSize = 3
	gp.BatchMinWaitSec = 0
	gp.PreemptOnUrgent = true
	gp.CancelSupersededMainCI = false

	eng, ff, _, st := newTestHarness(t, gp, nil)
	eng.WithGitBuilder(newStaticBatchBuilder(ff, ""))

	ff.addRepo("acme/app", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("acme/app", forge.PullRequest{Number: 1, HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("acme/app", forge.PullRequest{Number: 2, HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q})

	ctx := context.Background()
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	initialBatches, _ := st.ListActiveBatchesByRepo(ctx, "acme/app")
	if len(initialBatches) != 1 || initialBatches[0].State != domain.BatchWaitingCI {
		t.Fatalf("expected 1 WAITING_CI normal batch, got %+v", initialBatches)
	}
	preemptedBatch := initialBatches[0]
	// Register an active CI run on the normal batch PR so we verify candidate CI cancellation too.
	ff.mu.Lock()
	ff.runs["acme/app"] = []forge.ActionRun{{
		ID:          701,
		RunNumber:   12,
		HeadSHA:     preemptedBatch.BatchHeadSHA,
		Event:       "pull_request",
		Status:      "in_progress",
		PullNumbers: []int{preemptedBatch.BatchPRNumber},
	}}
	ff.mu.Unlock()

	// Urgent PR #3 arrives while PreemptOnUrgent=true -> preempts normal batch and launches immediately!
	ff.addPR("acme/app", forge.PullRequest{
		Number: 3, Title: "Hotfix", HeadSHA: "h3", MergeBase: "main-0", Mergeable: true,
		Labels: []forge.Label{{ID: 1, Name: "merge-queue"}, {ID: 2, Name: "priority/urgent"}},
	})
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 2: %v", err)
	}

	// Old batch PR closed, branch deleted, and candidate run cancelled.
	if !slices.Contains(ff.closedPulls, preemptedBatch.BatchPRNumber) {
		t.Fatalf("expected preempted batch PR #%d closed, got %v", preemptedBatch.BatchPRNumber, ff.closedPulls)
	}
	if !slices.Contains(ff.deletedBranches, preemptedBatch.BatchBranch) {
		t.Fatalf("expected preempted batch branch %q deleted, got %v", preemptedBatch.BatchBranch, ff.deletedBranches)
	}
	if !slices.Contains(ff.cancelledIDs, int64(701)) {
		t.Fatalf("expected preempted batch CI run 701 cancelled, got %v", ff.cancelledIDs)
	}

	// Normal PRs #1 and #2 cleanly requeued to QUEUED without ForceSerial.
	for _, n := range []int{1, 2} {
		it, err := st.GetOpenQueueItem(ctx, "acme/app", n)
		if err != nil || it == nil || it.State != domain.StateQueued || it.BatchID != "" || it.ForceSerial {
			t.Fatalf("expected normal PR #%d cleanly requeued, got %+v err=%v", n, it, err)
		}
	}

	// Urgent PR #3 is now active in a CandidateKindPriority batch!
	afterBatches, _ := st.ListActiveBatchesByRepo(ctx, "acme/app")
	if len(afterBatches) != 1 || afterBatches[0].ID == preemptedBatch.ID {
		t.Fatalf("expected new active priority batch for urgent PR #3, got %+v", afterBatches)
	}
	if afterBatches[0].CandidateKind != domain.CandidateKindPriority || !slices.Equal(afterBatches[0].MemberPRs, []int{3}) {
		t.Fatalf("expected CandidateKindPriority with [#3], got %+v", afterBatches[0])
	}

	// Verify QueueEventBatchPreempted audit event with event_msg.batch_preempted key was recorded.
	events, _, err := st.ListEvents(ctx, store.EventFilter{
		RepoFullName: "acme/app",
		Kind:         string(domain.QueueEventBatchPreempted),
		Limit:        10,
	})
	if err != nil || len(events) == 0 {
		t.Fatalf("expected batch_preempted audit events, got %+v err=%v", events, err)
	}
	if events[0].MessageKey != "event_msg.batch_preempted" {
		t.Fatalf("expected MessageKey event_msg.batch_preempted, got %q", events[0].MessageKey)
	}
}

func TestPreemptOnUrgent_NeverPreemptsMergingOrAlreadyPriorityBatch(t *testing.T) {
	t.Run("never preempts MERGING batch", testNeverPreemptMergingBatch)
	t.Run("never preempts already-urgent priority batch", testNeverPreemptPriorityBatch)
}

func testNeverPreemptMergingBatch(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMaxSize = 3
	gp.BatchMinWaitSec = 0
	gp.PreemptOnUrgent = true
	gp.CancelSupersededMainCI = false

	eng, ff, _, st := newTestHarness(t, gp, nil)
	eng.WithGitBuilder(newStaticBatchBuilder(ff, ""))

	ff.addRepo("acme/app", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("acme/app", forge.PullRequest{Number: 1, HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("acme/app", forge.PullRequest{Number: 2, HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q})

	ctx := context.Background()
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	batches, _ := st.ListActiveBatchesByRepo(ctx, "acme/app")
	if len(batches) != 1 {
		t.Fatalf("expected 1 active batch, got %+v", batches)
	}
	mergingBatch := batches[0]
	mergingBatch.State = domain.BatchMerging
	mergingBatch.LastError = "Merge write pending candidate PR readback"
	if err := st.UpdateBatch(ctx, mergingBatch); err != nil {
		t.Fatalf("UpdateBatch: %v", err)
	}
	for _, n := range []int{1, 2} {
		it, _ := st.GetOpenQueueItem(ctx, "acme/app", n)
		it.State = domain.StateMerging
		_ = st.UpdateQueueItem(ctx, *it)
	}

	// Urgent PR #3 arrives while batch is MERGING -> MUST NOT preempt!
	ff.addPR("acme/app", forge.PullRequest{
		Number: 3, HeadSHA: "h3", MergeBase: "main-0", Mergeable: true,
		Labels: []forge.Label{{ID: 1, Name: "merge-queue"}, {ID: 2, Name: "priority/urgent"}},
	})
	eff := eng.policy.Effective(ctx, "acme", "app", "main")
	eng.maybePreemptForUrgent(ctx, "acme", "app", eff)

	afterBatches, _ := st.ListActiveBatchesByRepo(ctx, "acme/app")
	if len(afterBatches) != 1 || afterBatches[0].ID != mergingBatch.ID || afterBatches[0].State != domain.BatchMerging {
		t.Fatalf("MERGING batch must NEVER be preempted, got %+v", afterBatches)
	}
	if len(ff.closedPulls) > 0 {
		t.Fatalf("expected zero closed PRs when batch is MERGING, got %v", ff.closedPulls)
	}
}

func testNeverPreemptPriorityBatch(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMaxSize = 3
	gp.BatchMinWaitSec = 0
	gp.PreemptOnUrgent = true
	gp.CancelSupersededMainCI = false

	eng, ff, _, st := newTestHarness(t, gp, nil)
	eng.WithGitBuilder(newStaticBatchBuilder(ff, ""))

	ff.addRepo("acme/app", "main-0")
	urgentLabels := []forge.Label{{ID: 1, Name: "merge-queue"}, {ID: 2, Name: "priority/urgent"}}
	ff.addPR("acme/app", forge.PullRequest{Number: 1, HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: urgentLabels})

	ctx := context.Background()
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	batches, _ := st.ListActiveBatchesByRepo(ctx, "acme/app")
	if len(batches) != 1 || batches[0].CandidateKind != domain.CandidateKindPriority {
		t.Fatalf("expected 1 priority batch, got %+v", batches)
	}
	firstPriorityID := batches[0].ID

	// Second urgent PR #2 arrives -> MUST NOT preempt the running priority batch!
	ff.addPR("acme/app", forge.PullRequest{Number: 2, HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: urgentLabels})
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 2: %v", err)
	}
	afterBatches, _ := st.ListActiveBatchesByRepo(ctx, "acme/app")
	if len(afterBatches) != 1 || afterBatches[0].ID != firstPriorityID {
		t.Fatalf("priority batch %s must NEVER be preempted by another urgent PR, got %+v", firstPriorityID, afterBatches)
	}
}
