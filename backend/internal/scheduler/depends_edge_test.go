package scheduler

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/gitops"
	"github.com/GeWuYou/mergerail/internal/store"
)

func TestParseDependsOnStripsFencedCodeAndRejectsCrossRepo(t *testing.T) {
	body := strings.Join([]string{
		"Summary of changes.",
		"```markdown",
		"Depends-On: #99",
		"```",
		"~~~text",
		"Depends-On: #98",
		"~~~",
		"Depends-On: other-org/other-repo#42, repo-name#43, repo.name#44, foo/#45",
		"Depends-On: #12, (#13), #12, #5",
	}, "\n")
	got := ParseDependsOn(body, 5)
	want := []int{12, 13}
	if !slices.Equal(got, want) {
		t.Fatalf("ParseDependsOn() = %v, want %v", got, want)
	}
}

func TestDependsOnAddedToQueuedPRTransitionsToWaitingDep(t *testing.T) {
	ctx := context.Background()
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	eng, ff, _, st := newTestHarness(t, gp, nil)

	ff.addRepo("acme/app", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("acme/app", forge.PullRequest{Number: 1, HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("acme/app", forge.PullRequest{Number: 2, HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("acme/app", forge.PullRequest{Number: 99, HeadSHA: "h99", MergeBase: "main-0", Mergeable: true})
	ff.setStatus("acme/app", "h1", "CI", "pending")
	ff.setStatus("acme/app", "h2", "CI", "success")

	// First reconcile: #1 active, #2 QUEUED.
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	if it2, _ := st.GetOpenQueueItem(ctx, "acme/app", 2); it2 == nil || it2.State != domain.StateQueued {
		t.Fatalf("expected #2 QUEUED initially, got %+v", it2)
	}

	// PR #2 body gains Depends-On: #99 while already QUEUED, and #1 completes.
	ff.pulls["acme/app#2"].Body = "Depends-On: #99"
	ff.setStatus("acme/app", "h1", "CI", "success")
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 2: %v", err)
	}
	if ff.pulls["acme/app#2"].Merged {
		t.Fatal("PR #2 merged out of order despite gaining Depends-On: #99")
	}
	it2, _ := st.GetOpenQueueItem(ctx, "acme/app", 2)
	if it2 == nil || it2.State != domain.StateWaitingDep {
		t.Fatalf("expected #2 transitioned QUEUED -> WAITING_DEP, got %+v", it2)
	}
}

func TestDependsOnBatchMemberGainingDepTransitionsToWaitingDepWithoutLoop(t *testing.T) {
	ctx := context.Background()
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMinWaitSec = 0
	eng, ff, _, st := newTestHarness(t, gp, nil)

	ff.addRepo("acme/app", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("acme/app", forge.PullRequest{Number: 1, HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("acme/app", forge.PullRequest{Number: 2, HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("acme/app", forge.PullRequest{Number: 99, HeadSHA: "h99", MergeBase: "main-0", Mergeable: true})
	eng.WithGitBuilder(&fakeGitBuilder{fn: func(_ context.Context, req gitops.BuildBatchRequest) (gitops.BuildBatchResult, error) {
		sha := req.BatchBranch + "-sha"
		ff.branches["acme/app:"+req.BatchBranch] = sha
		included := make([]gitops.BuiltMember, 0, len(req.Items))
		for _, it := range req.Items {
			included = append(included, gitops.BuiltMember{PRNumber: it.PRNumber, HeadSHA: it.HeadSHA, CommitSHA: sha})
		}
		return gitops.BuildBatchResult{BatchHeadSHA: sha, Included: included}, nil
	}})

	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	batches, _ := st.ListActiveBatchesByRepo(ctx, "acme/app")
	if len(batches) != 1 {
		t.Fatalf("expected 1 active batch, got %d", len(batches))
	}
	// Pass CI on batch, but PR #2 gained Depends-On: #99 right before merge.
	ff.setStatus("acme/app", batches[0].BatchHeadSHA, "CI", "success")
	ff.pulls["acme/app#2"].Body = "Depends-On: #99"
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 2: %v", err)
	}
	it2, _ := st.GetOpenQueueItem(ctx, "acme/app", 2)
	if it2 == nil || it2.State != domain.StateWaitingDep {
		t.Fatalf("expected PR #2 transitioned to WAITING_DEP after batch abort, got %+v", it2)
	}
	// Subsequent reconcile must NOT put #2 back in a batch loop.
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 3: %v", err)
	}
	it2After, _ := st.GetOpenQueueItem(ctx, "acme/app", 2)
	if it2After == nil || it2After.State != domain.StateWaitingDep || it2After.BatchID != "" {
		t.Fatalf("expected PR #2 to remain in WAITING_DEP without looping, got %+v", it2After)
	}
}

func TestDependsOnClosedDepEjectsCleanly(t *testing.T) {
	ctx := context.Background()
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	eng, ff, _, st := newTestHarness(t, gp, nil)
	ff.addRepo("acme/app", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("acme/app", forge.PullRequest{Number: 50, State: "closed", Merged: false, HeadSHA: "h50"})
	ff.addPR("acme/app", forge.PullRequest{Number: 2, Body: "Depends-On: #50", HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q})

	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if open, _ := st.GetOpenQueueItem(ctx, "acme/app", 2); open != nil {
		t.Fatalf("expected PR #2 ejected on closed-unmerged dep, got %+v", open)
	}
	hist, _, _ := st.ListTerminalQueueItems(ctx, store.HistoryFilter{RepoFullName: "acme/app"})
	if len(hist) != 1 || hist[0].State != domain.StateEjected || !strings.Contains(hist[0].LastError, "#50") {
		t.Fatalf("expected actionable LastError for closed-unmerged dep, got %+v", hist)
	}
}

func TestDependsOnMissing404DepEjectsCleanly(t *testing.T) {
	ctx := context.Background()
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	eng, ff, _, st := newTestHarness(t, gp, nil)
	ff.addRepo("acme/app", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("acme/app", forge.PullRequest{Number: 3, Body: "Depends-On: #9999", HeadSHA: "h3", MergeBase: "main-0", Mergeable: true, Labels: q})

	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if open, _ := st.GetOpenQueueItem(ctx, "acme/app", 3); open != nil {
		t.Fatalf("expected PR #3 ejected on 404 dep, got %+v", open)
	}
	hist, _, _ := st.ListTerminalQueueItems(ctx, store.HistoryFilter{RepoFullName: "acme/app"})
	if len(hist) != 1 || hist[0].State != domain.StateEjected || !strings.Contains(hist[0].LastError, "#9999") {
		t.Fatalf("expected actionable LastError for 404 dep, got %+v", hist)
	}
}

func TestDependsOnCycleEjectsCleanly(t *testing.T) {
	ctx := context.Background()
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	eng, ff, _, st := newTestHarness(t, gp, nil)
	ff.addRepo("acme/app", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("acme/app", forge.PullRequest{Number: 10, Body: "Depends-On: #11", HeadSHA: "h10", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("acme/app", forge.PullRequest{Number: 11, Body: "Depends-On: #10", HeadSHA: "h11", MergeBase: "main-0", Mergeable: true, Labels: q})

	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if open, _ := st.ListOpenQueueItemsByRepo(ctx, "acme/app"); len(open) != 0 {
		t.Fatalf("expected both cyclic PRs ejected, got open=%+v", open)
	}
	hist, _, _ := st.ListTerminalQueueItems(ctx, store.HistoryFilter{RepoFullName: "acme/app"})
	if len(hist) != 2 {
		t.Fatalf("expected 2 ejected cycle items, got %+v", hist)
	}
	for _, it := range hist {
		if it.State != domain.StateEjected || !strings.Contains(strings.ToLower(it.LastError), "cycle") {
			t.Fatalf("expected cycle ejection error, got %+v", it)
		}
	}
}
