package scheduler

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/gitops"
	"github.com/GeWuYou/mergerail/internal/store"
)

type fakeGitBuilder struct {
	firstParent bool
	fn          func(ctx context.Context, req gitops.BuildBatchRequest) (gitops.BuildBatchResult, error)
	calls       []gitops.BuildBatchRequest
}

func (f *fakeGitBuilder) BuildBatchBranch(ctx context.Context, req gitops.BuildBatchRequest) (gitops.BuildBatchResult, error) {
	f.calls = append(f.calls, req)
	if f.fn != nil {
		return f.fn(ctx, req)
	}
	res := gitops.BuildBatchResult{
		BatchHeadSHA: fmt.Sprintf("batch-sha-%s", req.BatchBranch),
	}
	for _, it := range req.Items {
		res.Included = append(res.Included, gitops.BuiltMember{
			PRNumber:  it.PRNumber,
			HeadSHA:   it.HeadSHA,
			CommitSHA: fmt.Sprintf("commit-%d-%s", it.PRNumber, req.BatchBranch),
		})
	}
	return res, nil
}

func (f *fakeGitBuilder) HasFirstParent(context.Context, string, string, string, string, gitops.BatchPRInput) (bool, error) {
	return f.firstParent, nil
}

func TestBatchMode_HappyPathFastForwardAndManuallyMerged(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMaxSize = 3
	gp.BatchMinWaitSec = 0
	gp.CancelSupersededMainCI = false

	eng, ff, _, st := newTestHarness(t, gp, nil)
	gb := &fakeGitBuilder{
		fn: func(_ context.Context, req gitops.BuildBatchRequest) (gitops.BuildBatchResult, error) {
			sha := "batch-sha-1"
			ff.mu.Lock()
			ff.branches[req.Owner+"/"+req.Repo+":"+req.BatchBranch] = sha
			ff.mu.Unlock()
			var included []gitops.BuiltMember
			for _, it := range req.Items {
				included = append(included, gitops.BuiltMember{
					PRNumber:  it.PRNumber,
					HeadSHA:   it.HeadSHA,
					CommitSHA: fmt.Sprintf("mc-%d", it.PRNumber),
				})
			}
			return gitops.BuildBatchResult{BatchHeadSHA: sha, Included: included}, nil
		},
	}
	eng.WithGitBuilder(gb)

	ff.addRepo("gewuyou/CoreGrid", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 1, Title: "PR 1", HeadBranch: "f1", HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 2, Title: "PR 2", HeadBranch: "f2", HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 3, Title: "PR 3", HeadBranch: "f3", HeadSHA: "h3", MergeBase: "main-0", Mergeable: true, Labels: q})

	ctx := context.Background()
	// Reconcile 1: creates speculative batch #1 covering #1, #2, #3.
	if err := eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	activeBatches, err := st.ListActiveBatchesByRepo(ctx, "gewuyou/CoreGrid")
	if err != nil || len(activeBatches) != 1 {
		t.Fatalf("expected 1 active batch, got %d err=%v", len(activeBatches), err)
	}
	b := activeBatches[0]
	if len(b.MemberPRs) != 3 || b.State != domain.BatchWaitingCI {
		t.Fatalf("unexpected active batch: %+v", b)
	}

	// Mark single batch CI green -> Reconcile 2 merges batch via FF-only and closes all 3 member PRs!
	ff.setStatus("gewuyou/CoreGrid", b.BatchHeadSHA, "CI / verify", "success")
	if err := eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid"); err != nil {
		t.Fatalf("reconcile 2: %v", err)
	}
	for _, n := range []int{1, 2, 3} {
		if !ff.pulls[fmt.Sprintf("gewuyou/CoreGrid#%d", n)].Merged {
			t.Fatalf("expected PR #%d marked merged after batch merge", n)
		}
	}
	if len(ff.manuallyMerged) != 3 {
		t.Fatalf("expected 3 MarkPullManuallyMerged calls, got %v", ff.manuallyMerged)
	}
	if len(ff.deletedBranches) == 0 {
		t.Fatal("expected ephemeral batch branch cleaned up")
	}
	activeBatches, _ = st.ListActiveBatchesByRepo(ctx, "gewuyou/CoreGrid")
	if len(activeBatches) != 0 {
		t.Fatalf("expected zero active batches after merge, got %d", len(activeBatches))
	}
}

func TestBatchMode_ConflictSingleEjectionKeepsHealthyMembers(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMaxSize = 3
	gp.BatchMinWaitSec = 0

	eng, ff, _, st := newTestHarness(t, gp, nil)
	gb := &fakeGitBuilder{
		fn: func(_ context.Context, req gitops.BuildBatchRequest) (gitops.BuildBatchResult, error) {
			sha := "batch-clean-1-3"
			ff.mu.Lock()
			ff.branches[req.Owner+"/"+req.Repo+":"+req.BatchBranch] = sha
			ff.mu.Unlock()
			return gitops.BuildBatchResult{
				BatchHeadSHA: sha,
				Included: []gitops.BuiltMember{
					{PRNumber: 1, HeadSHA: "h1", CommitSHA: "c1"},
					{PRNumber: 3, HeadSHA: "h3", CommitSHA: "c3"},
				},
				Conflicted: []gitops.ConflictedMember{
					{PRNumber: 2, HeadSHA: "h2", Reason: "CONFLICT (content): Merge conflict in app.go"},
				},
			}, nil
		},
	}
	eng.WithGitBuilder(gb)

	ff.addRepo("gewuyou/CoreGrid", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 1, Title: "PR 1", HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 2, Title: "PR 2 Bad", HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 3, Title: "PR 3", HeadSHA: "h3", MergeBase: "main-0", Mergeable: true, Labels: q})

	ctx := context.Background()
	if err := eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid"); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	// PR #2 must be ejected; PR #1 and #3 must stay active in the batch.
	if it2, _ := st.GetOpenQueueItem(ctx, "gewuyou/CoreGrid", 2); it2 != nil {
		t.Fatalf("expected conflicted PR #2 ejected, still open: %+v", it2)
	}
	batches, _ := st.ListActiveBatchesByRepo(ctx, "gewuyou/CoreGrid")
	if len(batches) != 1 || len(batches[0].MemberPRs) != 2 || batches[0].MemberPRs[0] != 1 || batches[0].MemberPRs[1] != 3 {
		t.Fatalf("expected batch with [#1, #3], got %+v", batches)
	}
}

func TestBatchMode_CIFailureFallbackSerialAndBisect(t *testing.T) {
	t.Run("serial fallback for 3 PRs", testBatchSerialFallback)
	t.Run("bisect fallback halves batch size for 4 PRs", testBatchBisectFallback)
}

func testBatchSerialFallback(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMaxSize = 3
	gp.BatchMinWaitSec = 0
	gp.BatchFallbackStrategy = "serial"

	eng, ff, _, st := newTestHarness(t, gp, nil)
	eng.WithGitBuilder(newStaticBatchBuilder(ff, "batch-fail-sha"))

	ff.addRepo("gewuyou/CoreGrid", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	for _, n := range []int{1, 2, 3} {
		ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: n, HeadSHA: fmt.Sprintf("h%d", n), MergeBase: "main-0", Mergeable: true, Labels: q})
	}

	ctx := context.Background()
	_ = eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid")
	ff.setStatus("gewuyou/CoreGrid", "batch-fail-sha", "CI", "failure")
	_ = eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid")

	if len(ff.closedPulls) == 0 || len(ff.deletedBranches) == 0 {
		t.Fatalf("expected batch PR closed & branch deleted, closed=%v deleted=%v", ff.closedPulls, ff.deletedBranches)
	}
	it1, _ := st.GetOpenQueueItem(ctx, "gewuyou/CoreGrid", 1)
	if it1 == nil || !it1.ForceSerial || it1.BatchID != "" {
		t.Fatalf("expected PR #1 forced serial after batch failure, got %+v", it1)
	}
}

func testBatchBisectFallback(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMaxSize = 4
	gp.BatchMinWaitSec = 0
	gp.BatchFallbackStrategy = "bisect"

	eng, ff, _, st := newTestHarness(t, gp, nil)
	eng.WithGitBuilder(newStaticBatchBuilder(ff, ""))

	ff.addRepo("gewuyou/CoreGrid", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	for _, n := range []int{1, 2, 3, 4} {
		ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: n, HeadSHA: fmt.Sprintf("h%d", n), MergeBase: "main-0", Mergeable: true, Labels: q})
	}

	ctx := context.Background()
	_ = eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid")
	batches, _ := st.ListActiveBatchesByRepo(ctx, "gewuyou/CoreGrid")
	if len(batches) != 1 || len(batches[0].MemberPRs) != 4 {
		t.Fatalf("expected initial 4-PR batch, got %+v", batches)
	}
	ff.setStatus("gewuyou/CoreGrid", batches[0].BatchHeadSHA, "CI", "failure")
	_ = eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid")
	_ = eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid")
	batches, _ = st.ListActiveBatchesByRepo(ctx, "gewuyou/CoreGrid")
	if len(batches) != 1 || len(batches[0].MemberPRs) != 2 {
		t.Fatalf("expected bisected 2-PR sub-batch, got %+v", batches)
	}
}

func newStaticBatchBuilder(ff *fakeForge, fixedSHA string) *fakeGitBuilder {
	return &fakeGitBuilder{
		fn: func(_ context.Context, req gitops.BuildBatchRequest) (gitops.BuildBatchResult, error) {
			sha := fixedSHA
			if sha == "" {
				sha = "sha-" + req.BatchBranch
			}
			ff.mu.Lock()
			ff.branches[req.Owner+"/"+req.Repo+":"+req.BatchBranch] = sha
			ff.mu.Unlock()
			var inc []gitops.BuiltMember
			for _, it := range req.Items {
				inc = append(inc, gitops.BuiltMember{PRNumber: it.PRNumber, HeadSHA: it.HeadSHA, CommitSHA: "c"})
			}
			return gitops.BuildBatchResult{BatchHeadSHA: sha, Included: inc}, nil
		},
	}
}

func TestBatchMode_RequiredApprovalsDegradesToSerial(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMaxSize = 3
	gp.BatchMinWaitSec = 0

	eng, ff, _, st := newTestHarness(t, gp, nil)
	gb := &fakeGitBuilder{}
	eng.WithGitBuilder(gb)

	ff.addRepo("gewuyou/CoreGrid", "main-0")
	ff.protections["gewuyou/CoreGrid"] = []forge.BranchProtection{{
		RuleName:          "main",
		RequiredApprovals: 1,
	}}
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 1, HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 2, HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.setStatus("gewuyou/CoreGrid", "h1", "CI", "pending")

	ctx := context.Background()
	_ = eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid")
	if len(gb.calls) != 0 {
		t.Fatalf("expected zero batch build calls when required_approvals > 0, got %d", len(gb.calls))
	}
	it1, _ := st.GetOpenQueueItem(ctx, "gewuyou/CoreGrid", 1)
	if it1 == nil || it1.State != domain.StateWaitingCI || it1.BatchID != "" {
		t.Fatalf("expected PR #1 promoted serially, got %+v", it1)
	}
}

func TestBatchMode_ManualAbortAndEnablePrerequisites(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMaxSize = 3
	gp.BatchMinWaitSec = 0

	eng, ff, _, st := newTestHarness(t, gp, nil)
	eng.WithGitBuilder(&fakeGitBuilder{})

	ff.addRepo("gewuyou/CoreGrid", "main-0")
	r := ff.repos["gewuyou/CoreGrid"]
	r.AllowManualMerge = false
	r.AutodetectManualMerge = false
	ff.repos["gewuyou/CoreGrid"] = r

	ctx := context.Background()
	updated, err := eng.EnableBatchPrerequisites(ctx, "gewuyou", "CoreGrid")
	if err != nil {
		t.Fatalf("EnableBatchPrerequisites: %v", err)
	}
	if !updated.AllowFastForwardOnlyMerge || !updated.AllowManualMerge || !updated.AutodetectManualMerge {
		t.Fatalf("expected all 3 batch flags enabled, got %+v", updated)
	}

	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 1, HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 2, HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q})
	_ = eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid")

	if err := eng.ManualAbortBatch(ctx, "gewuyou", "CoreGrid"); err != nil {
		t.Fatalf("ManualAbortBatch: %v", err)
	}
	batches, _ := st.ListActiveBatchesByRepo(ctx, "gewuyou/CoreGrid")
	if len(batches) != 0 {
		t.Fatalf("expected 0 active batches after manual abort, got %d", len(batches))
	}
	it1, _ := st.GetOpenQueueItem(ctx, "gewuyou/CoreGrid", 1)
	if it1 == nil || it1.State != domain.StateQueued || !it1.ForceSerial {
		t.Fatalf("expected PR #1 back in QUEUED with ForceSerial=true, got %+v", it1)
	}
}

func TestCancelQueuedPRCI_CancelsOnlyWaitingRuns(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.CancelQueuedPRCI = true
	gp.CancelSupersededMainCI = false

	eng, ff, _, st := newTestHarness(t, gp, nil)
	ff.addRepo("gewuyou/CoreGrid", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 1, HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 2, HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 3, Body: "Depends-On: #1", HeadSHA: "h3", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.setStatus("gewuyou/CoreGrid", "h1", "CI", "pending")
	ff.runs["gewuyou/CoreGrid"] = []forge.ActionRun{
		{ID: 701, RunNumber: 1, Path: "ci.yml", Event: "pull_request", HeadSHA: "h1", Status: "in_progress"},
		{ID: 702, RunNumber: 2, Path: "ci.yml", Event: "pull_request", HeadSHA: "h2", Status: "queued"},
		{ID: 703, RunNumber: 3, Path: "ci.yml", Event: "pull_request_sync", HeadSHA: "h3", Status: "in_progress"},
		{ID: 704, RunNumber: 4, Path: "ci.yml", Event: "push", HeadSHA: "h2", Status: "queued"},
	}

	ctx := context.Background()
	if err := eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid"); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	ff.mu.Lock()
	cancelled := append([]int64(nil), ff.cancelledIDs...)
	ff.mu.Unlock()
	if len(cancelled) != 2 || cancelled[0] != 702 || cancelled[1] != 703 {
		t.Fatalf("expected only queued PR runs [702, 703] cancelled (never active 701 or push 704), got %v", cancelled)
	}
	events, _, _ := st.ListEvents(ctx, store.EventFilter{RepoFullName: "gewuyou/CoreGrid", Limit: 20})
	var cancelEvents int
	for _, ev := range events {
		if ev.Kind == "queued_pr_ci_cancelled" {
			cancelEvents++
		}
	}
	if cancelEvents != 2 {
		t.Fatalf("expected 2 queued_pr_ci_cancelled audit events, got %d", cancelEvents)
	}
}

func TestEvaluateChecksDeduplicatesLatestRunPerWorkflow(t *testing.T) {
	ff := newFakeForge()
	ff.addRepo("acme/app", "main-0")
	ff.protections["acme/app"] = []forge.BranchProtection{{
		RuleName:              "main",
		EnableStatusCheck:     true,
		StatusCheckContexts:   []string{"CI / test"},
		BlockOnOutdatedBranch: true,
	}}
	ff.setStatus("acme/app", "sha-pr2", "CI / test", "success")
	// Older cancelled run #10 + newer succeeded run #11 for the same workflow path.
	ff.runs["acme/app"] = []forge.ActionRun{
		{ID: 100, RunNumber: 10, Path: ".gitea/workflows/ci.yml@refs/pull/2/merge", Event: "pull_request", HeadSHA: "sha-pr2", Status: "completed", Conclusion: "cancelled"},
		{ID: 101, RunNumber: 11, Path: ".gitea/workflows/ci.yml@refs/pull/2/merge", Event: "pull_request", HeadSHA: "sha-pr2", Status: "completed", Conclusion: "success"},
	}

	now := time.Now().UTC()
	eff := domain.EffectivePolicy{GlobalPolicy: domain.DefaultGlobalPolicy()}
	eval, err := EvaluateChecks(context.Background(), ff, "acme", "app", "main", "sha-pr2", now.Add(-time.Minute), eff, now)
	if err != nil {
		t.Fatalf("EvaluateChecks: %v", err)
	}
	if eval.Outcome != ChecksPassed {
		t.Fatalf("expected ChecksPassed when latest run succeeded despite older cancelled run, got %s (%s)", eval.Outcome, eval.Summary)
	}

	// If latest run #12 is in_progress, must be ChecksPending (not ChecksFailed).
	ff.runs["acme/app"] = append(ff.runs["acme/app"], forge.ActionRun{
		ID: 102, RunNumber: 12, Path: ".gitea/workflows/ci.yml@refs/pull/2/merge", Event: "pull_request", HeadSHA: "sha-pr2", Status: "in_progress", Conclusion: "",
	})
	eval2, err := EvaluateChecks(context.Background(), ff, "acme", "app", "main", "sha-pr2", now.Add(-time.Minute), eff, now)
	if err != nil {
		t.Fatalf("EvaluateChecks pending: %v", err)
	}
	if eval2.Outcome != ChecksPending {
		t.Fatalf("expected ChecksPending when latest run is in_progress, got %s (%s)", eval2.Outcome, eval2.Summary)
	}
}

func TestCancelQueuedPRCIIsRetriggeredOnUpToDatePromotion(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.CancelQueuedPRCI = true
	gp.CancelSupersededMainCI = false

	eng, ff, _, st := newTestHarness(t, gp, nil)
	ff.addRepo("acme/app", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("acme/app", forge.PullRequest{Number: 1, HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("acme/app", forge.PullRequest{Number: 2, HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.setStatus("acme/app", "h1", "CI", "pending")
	ff.runs["acme/app"] = []forge.ActionRun{
		{ID: 801, RunNumber: 1, Path: ".gitea/workflows/ci.yml", Event: "pull_request", HeadSHA: "h1", Status: "in_progress"},
		{ID: 802, RunNumber: 2, Path: ".gitea/workflows/ci.yml", Event: "pull_request", HeadSHA: "h2", Status: "queued"},
	}

	ctx := context.Background()
	// Reconcile 1: PR #1 becomes head; PR #2's queued CI run 802 gets cancelled.
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	// Simulate Gitea marking run 802 as completed+cancelled and PR #1 failing CI.
	ff.mu.Lock()
	ff.runs["acme/app"] = []forge.ActionRun{
		{ID: 801, RunNumber: 1, Path: ".gitea/workflows/ci.yml", Event: "pull_request", HeadSHA: "h1", Status: "completed", Conclusion: "failure"},
		{ID: 802, RunNumber: 2, Path: ".gitea/workflows/ci.yml", Event: "pull_request", HeadSHA: "h2", Status: "completed", Conclusion: "cancelled"},
	}
	ff.mu.Unlock()
	ff.setStatus("acme/app", "h1", "CI", "failure")

	// Reconcile 2: PR #1 ejects (main stays main-0); PR #2 is promoted while still up-to-date.
	// Instead of falsely ejecting PR #2 on its cancelled run 802, engine must call RerunActionRun(802)
	// and keep PR #2 in WAITING_CI!
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 2: %v", err)
	}
	ff.mu.Lock()
	reruns := append([]int64(nil), ff.rerunIDs...)
	ff.mu.Unlock()
	if len(reruns) != 1 || reruns[0] != 802 {
		t.Fatalf("expected RerunActionRun(802) on promoted up-to-date PR #2, got %v", reruns)
	}
	it2, err := st.GetOpenQueueItem(ctx, "acme/app", 2)
	if err != nil || it2 == nil || it2.State != domain.StateWaitingCI {
		t.Fatalf("expected PR #2 kept open in WAITING_CI (not falsely ejected), got %+v (err=%v)", it2, err)
	}
	evs, _, _ := st.ListEvents(ctx, store.EventFilter{RepoFullName: "acme/app", PRNumber: 2, Kind: "queued_pr_ci_retriggered", Limit: 5})
	if len(evs) != 1 {
		t.Fatalf("expected 1 queued_pr_ci_retriggered event for PR #2, got %d", len(evs))
	}
}

func TestBatchMode_MemberBranchCleanup(t *testing.T) {
	t.Run("autodetect merged members delete remaining head branches and skip already-deleted refs", testBatchCleanupAutodetect)
	t.Run("manually-merged fallback also ensures member branches deleted", testBatchCleanupManualFallback)
	t.Run("delete_branch_after_merge false preserves member branches", testBatchCleanupDisabled)
	t.Run("fork PR and base branch never deleted", testBatchCleanupForkAndBase)
}

func newMemberCleanupBatchBuilder(ff *fakeForge) *fakeGitBuilder {
	return &fakeGitBuilder{
		fn: func(_ context.Context, req gitops.BuildBatchRequest) (gitops.BuildBatchResult, error) {
			sha := "batch-sha-" + req.BatchBranch
			ff.mu.Lock()
			ff.branches[req.Owner+"/"+req.Repo+":"+req.BatchBranch] = sha
			ff.mu.Unlock()
			var included []gitops.BuiltMember
			for _, it := range req.Items {
				included = append(included, gitops.BuiltMember{
					PRNumber:  it.PRNumber,
					HeadSHA:   it.HeadSHA,
					CommitSHA: fmt.Sprintf("mc-%d", it.PRNumber),
				})
			}
			return gitops.BuildBatchResult{BatchHeadSHA: sha, Included: included}, nil
		},
	}
}

func runBatchMergeCleanupHarness(t *testing.T, deletePolicy string, prs []forge.PullRequest, setup func(*fakeForge)) (*fakeForge, string) {
	t.Helper()
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMaxSize = 3
	gp.BatchMinWaitSec = 0
	gp.DeleteBranchAfterMerge = deletePolicy
	gp.CancelSupersededMainCI = false

	eng, ff, _, st := newTestHarness(t, gp, nil)
	eng.WithGitBuilder(newMemberCleanupBatchBuilder(ff))
	ff.addRepo("acme/app", "main-0")
	for _, pr := range prs {
		ff.addPR("acme/app", pr)
	}
	if setup != nil {
		setup(ff)
	}

	ctx := context.Background()
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	batches, _ := st.ListActiveBatchesByRepo(ctx, "acme/app")
	batchBranch := batches[0].BatchBranch
	ff.setStatus("acme/app", batches[0].BatchHeadSHA, "CI / verify", "success")
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 2: %v", err)
	}
	return ff, batchBranch
}

func testBatchCleanupAutodetect(t *testing.T) {
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff, _ := runBatchMergeCleanupHarness(t, "", []forge.PullRequest{
		{Number: 1, HeadBranch: "f1", HeadRepoFullName: "acme/app", BaseRepoFullName: "acme/app", HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q},
		{Number: 2, HeadBranch: "feat/f2", HeadRepoFullName: "acme/app", BaseRepoFullName: "acme/app", HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q},
		{Number: 3, HeadBranch: "f3", HeadRepoFullName: "acme/app", BaseRepoFullName: "acme/app", HeadSHA: "h3", MergeBase: "main-0", Mergeable: true, Labels: q},
	}, func(ff *fakeForge) {
		ff.onMergePull = func(_, _ string, _ int) {
			ff.mu.Lock()
			defer ff.mu.Unlock()
			ff.pulls["acme/app#1"].Merged, ff.pulls["acme/app#1"].State = true, "closed"
			ff.pulls["acme/app#2"].Merged, ff.pulls["acme/app#2"].State = true, "closed"
			ff.pulls["acme/app#3"].Merged, ff.pulls["acme/app#3"].State = true, "closed"
			ff.pulls["acme/app#3"].HeadBranch = "refs/pull/3/head"
		}
	})
	if len(ff.manuallyMerged) != 0 {
		t.Fatalf("expected 0 MarkPullManuallyMerged calls for autodetect-merged PRs, got %v", ff.manuallyMerged)
	}
	if !slices.Contains(ff.deletedBranches, "f1") || !slices.Contains(ff.deletedBranches, "feat/f2") {
		t.Fatalf("expected member branches f1 and feat/f2 deleted, got %v", ff.deletedBranches)
	}
	if slices.Contains(ff.deletedBranches, "refs/pull/3/head") || slices.Contains(ff.deletedBranches, "f3") {
		t.Fatalf("expected already-deleted refs/pull/3/head skipped, got %v", ff.deletedBranches)
	}
}

func testBatchCleanupManualFallback(t *testing.T) {
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff, _ := runBatchMergeCleanupHarness(t, "true", []forge.PullRequest{
		{Number: 1, HeadBranch: "f1", HeadRepoFullName: "acme/app", BaseRepoFullName: "acme/app", HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q},
		{Number: 2, HeadBranch: "f2", HeadRepoFullName: "acme/app", BaseRepoFullName: "acme/app", HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q},
	}, nil)
	if len(ff.manuallyMerged) != 2 {
		t.Fatalf("expected 2 MarkPullManuallyMerged calls, got %v", ff.manuallyMerged)
	}
	if !slices.Contains(ff.deletedBranches, "f1") || !slices.Contains(ff.deletedBranches, "f2") {
		t.Fatalf("expected member branches f1 and f2 deleted after manually-merged, got %v", ff.deletedBranches)
	}
}

func testBatchCleanupDisabled(t *testing.T) {
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff, batchBranch := runBatchMergeCleanupHarness(t, "false", []forge.PullRequest{
		{Number: 1, HeadBranch: "f1", HeadRepoFullName: "acme/app", BaseRepoFullName: "acme/app", HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q},
		{Number: 2, HeadBranch: "f2", HeadRepoFullName: "acme/app", BaseRepoFullName: "acme/app", HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q},
	}, nil)
	if !slices.Contains(ff.deletedBranches, batchBranch) {
		t.Fatalf("expected ephemeral batch branch %q deleted, got %v", batchBranch, ff.deletedBranches)
	}
	if slices.Contains(ff.deletedBranches, "f1") || slices.Contains(ff.deletedBranches, "f2") {
		t.Fatalf("expected member branches preserved when delete_branch_after_merge=false, got %v", ff.deletedBranches)
	}
}

func testBatchCleanupForkAndBase(t *testing.T) {
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff, _ := runBatchMergeCleanupHarness(t, "true", []forge.PullRequest{
		{Number: 1, HeadBranch: "main", HeadRepoFullName: "contrib/app", BaseRepoFullName: "acme/app", HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q},
		{Number: 2, HeadBranch: "feat/safe", HeadRepoFullName: "acme/app", BaseRepoFullName: "acme/app", HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q},
	}, nil)
	if !slices.Contains(ff.deletedBranches, "feat/safe") {
		t.Fatalf("expected same-repo branch feat/safe deleted, got %v", ff.deletedBranches)
	}
	if slices.Contains(ff.deletedBranches, "main") {
		t.Fatalf("must never delete base/fork branch main, got %v", ff.deletedBranches)
	}
}

func TestCancelQueuedPRCI_CancelsBatchMemberDuplicateCIAndRetriggersOnFallback(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMaxSize = 3
	gp.BatchMinWaitSec = 0
	gp.BatchFallbackStrategy = "serial"
	gp.CancelQueuedPRCI = true
	gp.CancelSupersededMainCI = false

	eng, ff, _, st := newTestHarness(t, gp, nil)
	eng.WithGitBuilder(&fakeGitBuilder{
		fn: func(_ context.Context, req gitops.BuildBatchRequest) (gitops.BuildBatchResult, error) {
			sha := "batch-sha-1"
			ff.mu.Lock()
			ff.branches[req.Owner+"/"+req.Repo+":"+req.BatchBranch] = sha
			ff.mu.Unlock()
			var inc []gitops.BuiltMember
			for _, it := range req.Items {
				inc = append(inc, gitops.BuiltMember{PRNumber: it.PRNumber, HeadSHA: it.HeadSHA, CommitSHA: "c-" + it.HeadSHA})
			}
			return gitops.BuildBatchResult{BatchHeadSHA: sha, Included: inc}, nil
		},
	})

	ff.addRepo("acme/app", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("acme/app", forge.PullRequest{Number: 1, HeadBranch: "f1", HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("acme/app", forge.PullRequest{Number: 2, HeadBranch: "f2", HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.runs["acme/app"] = []forge.ActionRun{
		{ID: 901, RunNumber: 1, Path: ".gitea/workflows/ci.yml", Event: "pull_request", HeadSHA: "h1", Status: "in_progress"},
		{ID: 902, RunNumber: 2, Path: ".gitea/workflows/ci.yml", Event: "pull_request_sync", HeadSHA: "h2", Status: "queued"},
		{ID: 903, RunNumber: 3, Path: ".gitea/workflows/ci.yml", Event: "pull_request", HeadSHA: "batch-sha-1", Status: "in_progress"},
		{ID: 904, RunNumber: 4, Path: ".gitea/workflows/ci.yml", Event: "push", HeadSHA: "h1", Status: "queued"},
	}

	ctx := context.Background()
	// Reconcile 1: starts Batch #1 and cancels redundant standalone member runs [901, 902],
	// never cancelling the batch PR run 903 or push run 904.
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	ff.mu.Lock()
	cancelled := append([]int64(nil), ff.cancelledIDs...)
	ff.mu.Unlock()
	if len(cancelled) != 2 || cancelled[0] != 901 || cancelled[1] != 902 {
		t.Fatalf("expected only batch member runs [901, 902] cancelled, got %v", cancelled)
	}

	// Simulate batch CI failure and Gitea marking member run 901 as completed+cancelled.
	ff.mu.Lock()
	ff.runs["acme/app"] = []forge.ActionRun{
		{ID: 901, RunNumber: 1, Path: ".gitea/workflows/ci.yml", Event: "pull_request", HeadSHA: "h1", Status: "completed", Conclusion: "cancelled"},
		{ID: 902, RunNumber: 2, Path: ".gitea/workflows/ci.yml", Event: "pull_request_sync", HeadSHA: "h2", Status: "completed", Conclusion: "cancelled"},
		{ID: 903, RunNumber: 3, Path: ".gitea/workflows/ci.yml", Event: "pull_request", HeadSHA: "batch-sha-1", Status: "completed", Conclusion: "failure"},
	}
	ff.mu.Unlock()
	ff.setStatus("acme/app", "batch-sha-1", "CI", "failure")

	// Reconcile 2: batch fails, falls back to serial (ForceSerial=true), and immediately
	// promotes PR #1 while still up-to-date -> must retrigger run 901 cleanly.
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 2: %v", err)
	}
	ff.mu.Lock()
	reruns := append([]int64(nil), ff.rerunIDs...)
	ff.mu.Unlock()
	if len(reruns) != 1 || reruns[0] != 901 {
		t.Fatalf("expected RerunActionRun(901) on serial fallback promotion of PR #1, got %v", reruns)
	}
	it1, err := st.GetOpenQueueItem(ctx, "acme/app", 1)
	if err != nil || it1 == nil || it1.State != domain.StateWaitingCI {
		t.Fatalf("expected PR #1 in WAITING_CI after fallback retrigger, got %+v (err=%v)", it1, err)
	}
	it2, err := st.GetOpenQueueItem(ctx, "acme/app", 2)
	if err != nil || it2 == nil || it2.State != domain.StateQueued || !it2.ForceSerial {
		t.Fatalf("expected PR #2 queued with ForceSerial=true, got %+v (err=%v)", it2, err)
	}
}

func TestPoolCountingDoesNotDoubleCountOrStarveDefaultPool(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.CancelSupersededMainCI = false
	gp.CancelQueuedPRCI = false

	pools := []domain.RunnerPool{
		{Name: "default", MaxActive: 1, Enabled: true, RepoPatterns: []string{"*"}},
		{Name: "gewuyou-ci", MaxActive: 2, Enabled: true, RepoPatterns: []string{"gewuyou/CoreGrid", "gewuyou/EmberDelve"}},
	}
	eng, ff, pm, st := newTestHarness(t, gp, pools)
	ff.addRepo("gewuyou/CoreGrid", "main-0")
	ff.addRepo("other/svc", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 1, HeadSHA: "cg-1", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("other/svc", forge.PullRequest{Number: 10, HeadSHA: "os-10", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.setStatus("gewuyou/CoreGrid", "cg-1", "CI", "pending")
	ff.setStatus("other/svc", "os-10", "CI", "pending")

	ctx := context.Background()
	if err := eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid"); err != nil {
		t.Fatalf("reconcile CoreGrid: %v", err)
	}
	openItems, err := st.ListOpenQueueItems(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defaultPool := pm.ResolvePool("other/svc")
	cgPool := pm.ResolvePool("gewuyou/CoreGrid")
	if got := CountPoolActive(openItems, nil, cgPool, pm.ResolvePool); got != 1 {
		t.Fatalf("expected gewuyou-ci active_count=1, got %d", got)
	}
	if got := CountPoolActive(openItems, nil, defaultPool, pm.ResolvePool); got != 0 {
		t.Fatalf("expected default active_count=0 when only gewuyou/CoreGrid is active, got %d", got)
	}

	// Reconciling other/svc (in default pool) must promote PR #10 instead of being starved by gewuyou-ci!
	if err := eng.ReconcileRepo(ctx, "other", "svc"); err != nil {
		t.Fatalf("reconcile other/svc: %v", err)
	}
	it10, err := st.GetOpenQueueItem(ctx, "other/svc", 10)
	if err != nil || it10 == nil || it10.State != domain.StateWaitingCI {
		t.Fatalf("expected other/svc PR #10 promoted to WAITING_CI (not starved by gewuyou-ci), got %+v (err=%v)", it10, err)
	}
}

func TestCancelQueuedPRCIDeduplicatesWithinCooldown(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.CancelQueuedPRCI = true
	gp.CancelSupersededMainCI = false

	eng, ff, _, st := newTestHarness(t, gp, nil)
	ff.addRepo("gewuyou/CoreGrid", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 1, HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 2, HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.setStatus("gewuyou/CoreGrid", "h1", "CI", "pending")
	ff.runs["gewuyou/CoreGrid"] = []forge.ActionRun{
		{ID: 655, RunNumber: 655, Path: "ci.yml", Event: "pull_request", HeadSHA: "h1", Status: "in_progress"},
		{ID: 656, RunNumber: 656, Path: "ci.yml", Event: "pull_request", HeadSHA: "h2", Status: "in_progress"},
	}

	ctx := context.Background()
	for range 3 {
		if err := eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid"); err != nil {
			t.Fatalf("reconcile: %v", err)
		}
	}
	ff.mu.Lock()
	cancelled := append([]int64(nil), ff.cancelledIDs...)
	ff.mu.Unlock()
	if len(cancelled) != 1 || cancelled[0] != 656 {
		t.Fatalf("expected run 656 cancelled exactly once within cooldown, got %v", cancelled)
	}
	evs, _, _ := st.ListEvents(ctx, store.EventFilter{RepoFullName: "gewuyou/CoreGrid", Kind: "queued_pr_ci_cancelled", Limit: 20})
	if len(evs) != 1 {
		t.Fatalf("expected 1 queued_pr_ci_cancelled audit event, got %d", len(evs))
	}
}

func TestRetriggerPreemptedCIWaitsForStoppingRunAndRespectsGraceWindow(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.CancelQueuedPRCI = true
	gp.CancelSupersededMainCI = false

	eng, ff, _, st := newTestHarness(t, gp, nil)
	ff.addRepo("acme/app", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("acme/app", forge.PullRequest{Number: 1, HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("acme/app", forge.PullRequest{Number: 2, HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.setStatus("acme/app", "h1", "CI", "pending")
	ff.runs["acme/app"] = []forge.ActionRun{
		{ID: 801, RunNumber: 1, Path: ".gitea/workflows/ci.yml", Event: "pull_request", HeadSHA: "h1", Status: "in_progress"},
		{ID: 802, RunNumber: 2, Path: ".gitea/workflows/ci.yml", Event: "pull_request", HeadSHA: "h2", Status: "in_progress"},
	}

	ctx := context.Background()
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}

	// PR #1 fails while PR #2's cancelled run 802 is still shutting down (in_progress).
	ff.mu.Lock()
	ff.runs["acme/app"] = []forge.ActionRun{
		{ID: 801, RunNumber: 1, Path: ".gitea/workflows/ci.yml", Event: "pull_request", HeadSHA: "h1", Status: "completed", Conclusion: "failure"},
		{ID: 802, RunNumber: 2, Path: ".gitea/workflows/ci.yml", Event: "pull_request", HeadSHA: "h2", Status: "in_progress"},
	}
	ff.mu.Unlock()
	ff.setStatus("acme/app", "h1", "CI", "failure")

	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 2: %v", err)
	}
	it2, err := st.GetOpenQueueItem(ctx, "acme/app", 2)
	if err != nil || it2 == nil || it2.State != domain.StateCheckingHead {
		t.Fatalf("expected PR #2 to remain in CHECKING_HEAD while cancelled run is stopping, got %+v (err=%v)", it2, err)
	}

	// Now run 802 finishes stopping as completed/cancelled -> next reconcile triggers RerunActionRun(802) and moves to WAITING_CI.
	ff.mu.Lock()
	ff.runs["acme/app"] = []forge.ActionRun{
		{ID: 802, RunNumber: 2, Path: ".gitea/workflows/ci.yml", Event: "pull_request", HeadSHA: "h2", Status: "completed", Conclusion: "cancelled"},
	}
	ff.mu.Unlock()
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 3: %v", err)
	}
	it2, err = st.GetOpenQueueItem(ctx, "acme/app", 2)
	if err != nil || it2 == nil || it2.State != domain.StateWaitingCI {
		t.Fatalf("expected PR #2 in WAITING_CI after rerun, got %+v (err=%v)", it2, err)
	}

	// Even if a reconcile arrives immediately while Gitea still reports completed/cancelled during the 30s grace window, PR #2 must NOT be ejected!
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 4 (grace window): %v", err)
	}
	it2, err = st.GetOpenQueueItem(ctx, "acme/app", 2)
	if err != nil || it2 == nil || it2.State != domain.StateWaitingCI {
		t.Fatalf("expected PR #2 protected from false eject during rerun grace window, got %+v (err=%v)", it2, err)
	}
}

func TestEjectCommentRewritesInternalAndRelativeCIURLs(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.CancelSupersededMainCI = false

	eng, ff, _, _ := newTestHarness(t, gp, nil)
	eng.WithForgeURLs("http://gitea:3000", "https://gitea.girigirilove.com")
	ff.addRepo("gewuyou/CoreGrid", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 398, HeadSHA: "h398", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.runs["gewuyou/CoreGrid"] = []forge.ActionRun{
		{ID: 2571, RunNumber: 636, Path: "ci.yml@refs/pull/398/head", Event: "pull_request", HeadSHA: "h398", Status: "completed", Conclusion: "failure", HTMLURL: "http://gitea:3000/gewuyou/CoreGrid/actions/runs/2571"},
	}

	if err := eng.ReconcileRepo(context.Background(), "gewuyou", "CoreGrid"); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	ff.mu.Lock()
	comments := append([]string(nil), ff.comments...)
	ff.mu.Unlock()
	if len(comments) == 0 {
		t.Fatal("expected eject comment")
	}
	if strings.Contains(comments[0], "http://gitea:3000") || !strings.Contains(comments[0], "https://gitea.girigirilove.com/gewuyou/CoreGrid/actions/runs/2571") {
		t.Fatalf("expected eject comment to contain public URL, got: %s", comments[0])
	}
}

func TestBatchTimeout_SingleMemberEjectsAsCITimeout(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.MergeMethod = verifiedMergeMethod
	gp.BatchEnabled = true
	gp.BatchMaxSize = 3
	gp.BatchMinWaitSec = 0
	gp.CITimeoutMin = 10
	gp.CancelSupersededMainCI = false

	eng, ff, _, st := newTestHarness(t, gp, nil)
	now := time.Date(2026, 12, 22, 11, 0, 0, 0, time.UTC)
	eng.now = func() time.Time { return now }
	protectVerifiedTestRepo(ff)
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR(testVerifiedRepo, forge.PullRequest{
		Number: 1, Title: "Single behind PR", HeadBranch: "f1", HeadSHA: "h1", MergeBase: "old-base", Mergeable: true, Labels: q,
	})
	gb := newStaticBatchBuilder(ff, "single-timeout-sha")
	gb.firstParent = false
	eng.WithGitBuilder(gb)

	ctx := context.Background()
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	batches, _ := st.ListActiveBatchesByRepo(ctx, testVerifiedRepo)
	if len(batches) != 1 || len(batches[0].MemberPRs) != 1 {
		t.Fatalf("expected single-PR batch, got %+v", batches)
	}

	now = now.Add(11 * time.Minute)
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("reconcile 2 (timeout): %v", err)
	}
	hist, _, err := st.ListTerminalQueueItems(ctx, store.HistoryFilter{RepoFullName: testVerifiedRepo, Limit: 10})
	if err != nil || len(hist) != 1 {
		t.Fatalf("expected 1 terminal history item, got %+v err=%v", hist, err)
	}
	if hist[0].State != domain.StateEjected || hist[0].EjectCategory != domain.EjectCITimeout {
		t.Fatalf("expected EjectCategory=%s on single-member batch timeout, got state=%s category=%s", domain.EjectCITimeout, hist[0].State, hist[0].EjectCategory)
	}
}

func TestBatchMissingChecks_SingleMemberEjectsAsCIMissing(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.MergeMethod = verifiedMergeMethod
	gp.BatchEnabled = true
	gp.BatchMaxSize = 3
	gp.BatchMinWaitSec = 0
	gp.CIAppearTimeoutSec = 30
	gp.CancelSupersededMainCI = false

	eng, ff, _, st := newTestHarness(t, gp, nil)
	now := time.Date(2026, 12, 22, 11, 0, 0, 0, time.UTC)
	eng.now = func() time.Time { return now }
	protectVerifiedTestRepo(ff)
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR(testVerifiedRepo, forge.PullRequest{
		Number: 1, Title: "Single missing checks", HeadBranch: "f1", HeadSHA: "h1", MergeBase: "old-base", Mergeable: true, Labels: q,
	})
	gb := newStaticBatchBuilder(ff, "single-missing-sha")
	gb.firstParent = false
	eng.WithGitBuilder(gb)

	ctx := context.Background()
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	now = now.Add(45 * time.Second)
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("reconcile 2 (checks missing): %v", err)
	}
	hist, _, err := st.ListTerminalQueueItems(ctx, store.HistoryFilter{RepoFullName: testVerifiedRepo, Limit: 10})
	if err != nil || len(hist) != 1 {
		t.Fatalf("expected 1 terminal item, got %+v err=%v", hist, err)
	}
	if hist[0].State != domain.StateEjected || hist[0].EjectCategory != domain.EjectCIMissing {
		t.Fatalf("expected EjectCategory=%s on missing checks, got state=%s category=%s", domain.EjectCIMissing, hist[0].State, hist[0].EjectCategory)
	}
}

func TestBatchTimeout_MultiMemberRetriesWithoutBisectOrForceSerial(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMaxSize = 4
	gp.BatchMinWaitSec = 0
	gp.BatchFallbackStrategy = "bisect"
	gp.CITimeoutMin = 15
	gp.CancelSupersededMainCI = false

	eng, ff, _, st := newTestHarness(t, gp, nil)
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	eng.now = func() time.Time { return now }
	eng.WithGitBuilder(newStaticBatchBuilder(ff, ""))

	ff.addRepo("acme/app", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	for _, n := range []int{1, 2, 3, 4} {
		ff.addPR("acme/app", forge.PullRequest{Number: n, HeadSHA: fmt.Sprintf("h%d", n), MergeBase: "main-0", Mergeable: true, Labels: q})
	}

	ctx := context.Background()
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	batches, _ := st.ListActiveBatchesByRepo(ctx, "acme/app")
	if len(batches) != 1 || len(batches[0].MemberPRs) != 4 {
		t.Fatalf("expected 4-PR batch, got %+v", batches)
	}

	// Simulate runner congestion timeout on the 4-PR batch.
	now = now.Add(16 * time.Minute)
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 2 (timeout): %v", err)
	}
	if capSize := eng.getBisectCap("acme/app", "main"); capSize != 0 {
		t.Fatalf("timeout must NOT set bisectCap, got %d", capSize)
	}
	for _, n := range []int{1, 2, 3, 4} {
		it, err := st.GetOpenQueueItem(ctx, "acme/app", n)
		if err != nil || it == nil || it.State != domain.StateQueued || it.ForceSerial || it.BatchID != "" {
			t.Fatalf("PR #%d must return to QUEUED with ForceSerial=false after timeout, got %+v err=%v", n, it, err)
		}
	}
	events, _, _ := st.ListEvents(ctx, store.EventFilter{RepoFullName: "acme/app", Limit: 20})
	foundTimeoutKey := false
	for _, ev := range events {
		if ev.MessageKey == "event_msg.batch_timeout_retry" {
			foundTimeoutKey = true
			break
		}
	}
	if !foundTimeoutKey {
		t.Fatalf("expected audit event with event_msg.batch_timeout_retry, got %+v", events)
	}

	// Advance past the 30s timeout retry backoff -> rebuilds a full 4-PR batch (not bisected to 2).
	now = now.Add(31 * time.Second)
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 3 (retry): %v", err)
	}
	batches, _ = st.ListActiveBatchesByRepo(ctx, "acme/app")
	if len(batches) != 1 || len(batches[0].MemberPRs) != 4 {
		t.Fatalf("expected full 4-PR retry batch without bisect, got %+v", batches)
	}
}

func TestFastForward_CancelsSupersededMainCIWhenQueueHasMorePRs(t *testing.T) {
	ctx := context.Background()
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.MergeMethod = verifiedMergeMethod
	gp.BatchEnabled = false
	gp.CancelSupersededMainCI = true
	gp.SupersededMainWorkflow = []string{"ci.yml"}

	eng, ff, _, _ := newTestHarness(t, gp, nil)
	gb := &fakeGitBuilder{firstParent: true}
	eng.WithGitBuilder(gb)
	protectVerifiedTestRepo(ff)
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR(testVerifiedRepo, forge.PullRequest{Number: 1, HeadBranch: "f1", HeadSHA: "ff-h1", MergeBase: "base", Mergeable: true, Labels: q})
	ff.addPR(testVerifiedRepo, forge.PullRequest{Number: 2, HeadBranch: "f2", HeadSHA: "ff-h2", MergeBase: "base", Mergeable: true, Labels: q})

	setVerifiedRunSuccess(ff, testVerifiedRepo, 70, 700, 1, "ff-h1")
	ff.mu.Lock()
	ff.runs[testVerifiedRepo] = append(ff.runs[testVerifiedRepo],
		forge.ActionRun{ID: 701, RunNumber: 71, Path: "ci.yml@refs/heads/main", Event: "push", HeadBranch: "main", HeadSHA: "ff-h1", Status: "queued"},
		forge.ActionRun{ID: 702, RunNumber: 72, Path: "release.yml@refs/heads/main", Event: "push", HeadBranch: "main", HeadSHA: "ff-h1", Status: "queued"},
	)
	ff.mu.Unlock()

	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	time.Sleep(50 * time.Millisecond)

	ff.mu.Lock()
	cancelled := append([]int64(nil), ff.cancelledIDs...)
	ff.mu.Unlock()
	if len(cancelled) != 1 || cancelled[0] != 701 {
		t.Fatalf("expected superseded main push run 701 cancelled under fast-forward-only, got %v", cancelled)
	}

	// Now merge the final PR #2 (after rebase onto ff-h1) -> its main push CI must be preserved.
	ff.mu.Lock()
	ff.pulls[testVerifiedRepo+"#2"].MergeBase = "ff-h1"
	ff.runs[testVerifiedRepo] = append(ff.runs[testVerifiedRepo],
		forge.ActionRun{ID: 703, RunNumber: 73, Path: "ci.yml@refs/heads/main", Event: "push", HeadBranch: "main", HeadSHA: "ff-h2", Status: "queued"},
	)
	ff.mu.Unlock()
	setVerifiedRunSuccess(ff, testVerifiedRepo, 74, 704, 2, "ff-h2")
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("reconcile 2: %v", err)
	}
	time.Sleep(50 * time.Millisecond)

	ff.mu.Lock()
	cancelled = append([]int64(nil), ff.cancelledIDs...)
	ff.mu.Unlock()
	if len(cancelled) != 1 {
		t.Fatalf("final PR main push run must NOT be cancelled when queue drains, got %v", cancelled)
	}
}
