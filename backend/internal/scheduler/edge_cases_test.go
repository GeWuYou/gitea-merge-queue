package scheduler

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/gitops"
	"github.com/GeWuYou/mergerail/internal/store"
)

func TestMultiPRBatchHonorsOnActivePushEject(t *testing.T) {
	ctx := context.Background()
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMinWaitSec = 0
	gp.OnActivePush = "eject"
	eng, ff, _, st := newTestHarness(t, gp, nil)
	ff.addRepo("acme/app", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("acme/app", forge.PullRequest{Number: 1, HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("acme/app", forge.PullRequest{Number: 2, HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q})
	eng.WithGitBuilder(newBatchStubBuilder(ff, "acme/app"))

	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	ff.pulls["acme/app#2"].HeadSHA = "h2-pushed"
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 2: %v", err)
	}
	if open2, _ := st.GetOpenQueueItem(ctx, "acme/app", 2); open2 != nil {
		t.Fatalf("expected PR #2 ejected on active push in 2-PR batch, got %+v", open2)
	}
	hist, _, _ := st.ListTerminalQueueItems(ctx, store.HistoryFilter{RepoFullName: "acme/app"})
	if len(hist) != 1 || hist[0].PRNumber != 2 || hist[0].EjectCategory != domain.EjectActivePush {
		t.Fatalf("expected EjectActivePush for PR #2, got %+v", hist)
	}
}

func TestMultiPRBatchHonorsOnActivePushRequeueTail(t *testing.T) {
	ctx := context.Background()
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMinWaitSec = 0
	gp.OnActivePush = "requeue_tail"
	eng, ff, _, st := newTestHarness(t, gp, nil)
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	eng.now = func() time.Time { return now }

	ff.addRepo("acme/app", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("acme/app", forge.PullRequest{Number: 1, HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("acme/app", forge.PullRequest{Number: 2, HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q})
	eng.WithGitBuilder(newBatchStubBuilder(ff, "acme/app"))

	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	now = now.Add(time.Minute)
	ff.pulls["acme/app#1"].HeadSHA = "h1-pushed"
	eng.WithGitBuilder(nil)
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 2: %v", err)
	}
	it1, _ := st.GetOpenQueueItem(ctx, "acme/app", 1)
	if it1 == nil || it1.AuthorPushCount != 1 || it1.HeadSHA != "h1-pushed" {
		t.Fatalf("expected PR #1 updated with AuthorPushCount=1, got it1=%+v", it1)
	}
	evs, _, _ := st.ListEvents(ctx, store.EventFilter{RepoFullName: "acme/app", PRNumber: 1, Kind: string(domain.QueueEventAuthorPushRequeued)})
	if len(evs) != 1 {
		t.Fatalf("expected 1 author_push_requeued event for PR #1, got %d", len(evs))
	}
}

func TestMultiPRBatchHonorsOnActivePushReverifyLimit(t *testing.T) {
	t.Run("reverify enforces max_active_push_retries across multi-PR batches", func(t *testing.T) {
		ctx := context.Background()
		gp := domain.DefaultGlobalPolicy()
		gp.DryRun = false
		gp.BatchEnabled = true
		gp.BatchMinWaitSec = 0
		gp.OnActivePush = "reverify"
		gp.MaxActivePushRetries = 1
		eng, ff, _, st := newTestHarness(t, gp, nil)

		ff.addRepo("acme/app", "main-0")
		q := []forge.Label{{ID: 1, Name: "merge-queue"}}
		ff.addPR("acme/app", forge.PullRequest{Number: 1, HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})
		ff.addPR("acme/app", forge.PullRequest{Number: 2, HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q})
		eng.WithGitBuilder(newBatchStubBuilder(ff, "acme/app"))

		if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
			t.Fatalf("reconcile 1: %v", err)
		}
		// 1st push -> within limit (1/1) -> author_push_reverify + rebuilt batch.
		ff.pulls["acme/app#2"].HeadSHA = "h2-push-1"
		if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
			t.Fatalf("reconcile 2: %v", err)
		}
		// 2nd push -> exceeds limit (2 > 1) -> author_push_limit_requeued!
		ff.pulls["acme/app#2"].HeadSHA = "h2-push-2"
		if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
			t.Fatalf("reconcile 3: %v", err)
		}
		it2, _ := st.GetOpenQueueItem(ctx, "acme/app", 2)
		if it2 == nil || it2.AuthorPushCount != 2 {
			t.Fatalf("expected AuthorPushCount=2, got %+v", it2)
		}
		reverifyEvs, _, _ := st.ListEvents(ctx, store.EventFilter{RepoFullName: "acme/app", PRNumber: 2, Kind: string(domain.QueueEventAuthorPushReverify)})
		limitEvs, _, _ := st.ListEvents(ctx, store.EventFilter{RepoFullName: "acme/app", PRNumber: 2, Kind: string(domain.QueueEventAuthorPushLimitRequeued)})
		if len(reverifyEvs) != 1 || len(limitEvs) != 1 {
			t.Fatalf("expected 1 reverify and 1 limit_requeued event, got reverify=%d limit=%d", len(reverifyEvs), len(limitEvs))
		}
	})
}

func TestSpeculativeTrailingSlotHonorsOnActivePush(t *testing.T) {
	ctx := context.Background()
	gp := trainTestPolicy(2)
	gp.OnActivePush = "eject"
	eng, ff, _, st := newTestHarness(t, gp, []domain.RunnerPool{
		{Name: "ci", Enabled: true, MaxActive: 2, RepoPatterns: []string{"lab/*"}},
	})
	protectVerifiedTestRepo(ff)
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR(testVerifiedRepo, forge.PullRequest{Number: 1, HeadBranch: "f1", HeadSHA: "s0-head", MergeBase: "base", Mergeable: true, Labels: q})
	eng.WithGitBuilder(newTrainTestBuilder(ff))
	setVerifiedRunState(ff, testVerifiedRepo, 10, 100, 1, "s0-head", "in_progress", "")

	// Reconcile 1: PR #1 takes serial slot 0.
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	// Reconcile 2: PR #2 joins and launches trailing speculative train slot 1.
	ff.addPR(testVerifiedRepo, forge.PullRequest{Number: 2, HeadBranch: "f2", HeadSHA: "s1-head", MergeBase: "base", Mergeable: true, Labels: q})
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("reconcile 2: %v", err)
	}
	batches, _ := st.ListActiveBatchesByRepo(ctx, testVerifiedRepo)
	if len(batches) != 1 || batches[0].TrainPosition != 1 {
		t.Fatalf("expected active trailing train slot 1, got %+v", batches)
	}

	// Push to trailing slot member PR #2 -> must abort trailing slot AND eject PR #2.
	ff.pulls[testVerifiedRepo+"#2"].HeadSHA = "s1-pushed"
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("reconcile 3: %v", err)
	}
	if open2, _ := st.GetOpenQueueItem(ctx, testVerifiedRepo, 2); open2 != nil {
		t.Fatalf("expected trailing member PR #2 ejected on active push, got %+v", open2)
	}
	hist, _, _ := st.ListTerminalQueueItems(ctx, store.HistoryFilter{RepoFullName: testVerifiedRepo})
	if len(hist) != 1 || hist[0].PRNumber != 2 || hist[0].EjectCategory != domain.EjectActivePush {
		t.Fatalf("expected EjectActivePush for trailing PR #2, got %+v", hist)
	}
}

func TestSquashBatchCompatibilityAndTrainSquashFidelity(t *testing.T) {
	t.Run("evaluateBatchCompatibilityDetails requires AllowManualMerge for squash", func(t *testing.T) {
		repo := forge.Repository{
			AllowFastForwardOnlyMerge: true,
			AllowManualMerge:          false,
			AutodetectManualMerge:     true,
		}
		okMerge, _, _, _, _ := evaluateBatchCompatibilityDetails(repo, nil, "main", "merge")
		if !okMerge {
			t.Fatal("merge batch style should be compatible with AutodetectManualMerge=true")
		}
		okSquash, reason, code, _, _ := evaluateBatchCompatibilityDetails(repo, nil, "main", "squash")
		if okSquash || code != domain.BatchIncompatManualMergeDisabled || !strings.Contains(reason, "allow_manual_merge") {
			t.Fatalf("squash batch style must require AllowManualMerge=true, got ok=%v code=%q reason=%q", okSquash, code, reason)
		}
		repo.AllowManualMerge = true
		okSquash2, _, _, _, _ := evaluateBatchCompatibilityDetails(repo, nil, "main", "squash")
		if !okSquash2 {
			t.Fatal("squash batch style should be compatible when AllowManualMerge=true")
		}
	})

	t.Run("train slot honors squash when AllowManualMerge enabled and disables train when disabled", func(t *testing.T) {
		ctx := context.Background()
		gp := trainTestPolicy(2)
		gp.BatchCommitStyle = "squash"
		eng, ff, _, st := newTestHarness(t, gp, []domain.RunnerPool{
			{Name: "ci", Enabled: true, MaxActive: 2, RepoPatterns: []string{"lab/*"}},
		})
		protectVerifiedTestRepo(ff)
		q := []forge.Label{{ID: 1, Name: "merge-queue"}}
		ff.addPR(testVerifiedRepo, forge.PullRequest{Number: 1, HeadBranch: "f1", HeadSHA: "s0-head", MergeBase: "base", Mergeable: true, Labels: q})
		ff.addPR(testVerifiedRepo, forge.PullRequest{Number: 2, HeadBranch: "f2", HeadSHA: "s1-head", MergeBase: "base", Mergeable: true, Labels: q})
		builder := newTrainTestBuilder(ff)
		eng.WithGitBuilder(builder)
		setVerifiedRunState(ff, testVerifiedRepo, 10, 100, 1, "s0-head", "in_progress", "")

		// With AllowManualMerge=false, speculative train slot 1 must NOT start (no silent --no-ff fallback).
		r := ff.repos[testVerifiedRepo]
		r.AllowManualMerge = false
		ff.repos[testVerifiedRepo] = r
		if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
			t.Fatalf("reconcile disabled squash train: %v", err)
		}
		if batches, _ := st.ListActiveBatchesByRepo(ctx, testVerifiedRepo); len(batches) != 0 {
			t.Fatalf("expected 0 speculative train batches when squash lacks AllowManualMerge, got %+v", batches)
		}

		// Enable AllowManualMerge=true -> slot 1 starts with CommitStyle=="squash"!
		r.AllowManualMerge = true
		ff.repos[testVerifiedRepo] = r
		if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
			t.Fatalf("reconcile enabled squash train: %v", err)
		}
		if len(builder.calls) != 1 || builder.calls[0].CommitStyle != "squash" {
			t.Fatalf("expected train slot 1 to use CommitStyle=squash, got calls=%+v", builder.calls)
		}
	})
}

func TestSerialWaitingCIReverifyStaleMergeBaseUpdatesBeforeCI(t *testing.T) {
	ctx := context.Background()
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.OnActivePush = "reverify"
	gp.MaxActivePushRetries = 2
	eng, ff, _, st := newTestHarness(t, gp, nil)

	ff.addRepo("acme/app", "main-1")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("acme/app", forge.PullRequest{Number: 1, HeadSHA: "h1", MergeBase: "main-1", Mergeable: true, Labels: q})
	ff.setStatus("acme/app", "h1", "CI", "pending")

	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	// Author force-pushes commit based on stale main-0 (behind main-1!).
	ff.pulls["acme/app#1"].HeadSHA = "h1-stale-rebase"
	ff.pulls["acme/app#1"].MergeBase = "main-0"
	ff.setStatus("acme/app", "h1-stale-rebase", "CI", "success")

	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 2: %v", err)
	}
	if ff.pulls["acme/app#1"].Merged {
		t.Fatal("must not merge PR on stale MergeBase after reverify push")
	}
	if len(ff.updateCalls) != 1 {
		t.Fatalf("expected branch update call for stale MergeBase under reverify, got %v", ff.updateCalls)
	}
	it, _ := st.GetOpenQueueItem(ctx, "acme/app", 1)
	if it == nil || it.State != domain.StateWaitingCI || it.BotUpdatedSHA == "" || it.HeadSHA == "h1-stale-rebase" {
		t.Fatalf("expected updated SHA in WAITING_CI with BotUpdatedSHA recorded, got %+v", it)
	}
}

type flakyUpdateReadbackForge struct {
	*fakeForge
	staleGetPulls int
	errGetPulls   int
	pendingHead   string
}

func (f *flakyUpdateReadbackForge) UpdatePullBranch(_ context.Context, owner, repo string, number int, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := f.prKey(owner, repo, number)
	f.updateCalls = append(f.updateCalls, k)
	f.pendingHead = "bot-updated-sha"
	return nil
}

func (f *flakyUpdateReadbackForge) GetPull(ctx context.Context, owner, repo string, number int) (forge.PullRequest, error) {
	f.mu.Lock()
	if f.pendingHead != "" {
		if f.errGetPulls > 0 {
			f.errGetPulls--
			f.mu.Unlock()
			return forge.PullRequest{}, errors.New("temporary 502")
		}
		if f.staleGetPulls > 0 {
			f.staleGetPulls--
			f.mu.Unlock()
			return f.fakeForge.GetPull(ctx, owner, repo, number)
		}
		k := f.prKey(owner, repo, number)
		f.pulls[k].HeadSHA = f.pendingHead
		f.pulls[k].MergeBase = f.branches[f.key(owner, repo)+":"+f.pulls[k].BaseBranch]
		f.pendingHead = ""
	}
	f.mu.Unlock()
	return f.fakeForge.GetPull(ctx, owner, repo, number)
}

func TestStepUpdatingBoundedRetryPreservesBotUpdatedSHA(t *testing.T) {
	ctx := context.Background()
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.OnActivePush = "eject" // If BotUpdatedSHA were empty, the bot commit would wrongly eject the PR!
	eng, ff, pm, st := newTestHarness(t, gp, nil)

	flaky := &flakyUpdateReadbackForge{fakeForge: ff, errGetPulls: 1, staleGetPulls: 1}
	eng = NewEngine(st, flaky, pm, nil, eng.logger)
	ff.addRepo("acme/app", "main-1")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("acme/app", forge.PullRequest{Number: 1, HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})

	// Pass 1: UpdatePullBranch runs, immediate GetPull errors -> item stays in UPDATING (not WAITING_CI!).
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	it1, _ := st.GetOpenQueueItem(ctx, "acme/app", 1)
	if it1 == nil || it1.State != domain.StateUpdating || len(ff.updateCalls) != 1 {
		t.Fatalf("expected item to stay in StateUpdating after readback error, got %+v updates=%d", it1, len(ff.updateCalls))
	}

	// Pass 2: GetPull still returns pre-update HeadSHA -> still in UPDATING without duplicate UpdatePullBranch!
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 2: %v", err)
	}
	it2, _ := st.GetOpenQueueItem(ctx, "acme/app", 1)
	if it2 == nil || it2.State != domain.StateUpdating || len(ff.updateCalls) != 1 {
		t.Fatalf("expected item to stay in StateUpdating on stale HeadSHA without re-updating, got %+v updates=%d", it2, len(ff.updateCalls))
	}

	// Pass 3: GetPull returns new bot-updated SHA -> advances to WAITING_CI with BotUpdatedSHA set!
	ff.setStatus("acme/app", "bot-updated-sha", "CI", "pending")
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 3: %v", err)
	}
	it3, _ := st.GetOpenQueueItem(ctx, "acme/app", 1)
	if it3 == nil || it3.State != domain.StateWaitingCI || it3.BotUpdatedSHA != "bot-updated-sha" || it3.HeadSHA != "bot-updated-sha" {
		t.Fatalf("expected WAITING_CI with BotUpdatedSHA=bot-updated-sha, got %+v", it3)
	}

	// Pass 4: Next reconcile with on_active_push=eject must NOT misclassify bot commit as author push!
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 4: %v", err)
	}
	it4, _ := st.GetOpenQueueItem(ctx, "acme/app", 1)
	if it4 == nil || it4.State != domain.StateWaitingCI {
		t.Fatalf("bot-updated commit must not be ejected as author push, got %+v", it4)
	}
}

func TestMultiBranchBatchFairnessDoesNotStarveOtherBranch(t *testing.T) {
	ctx := context.Background()
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMinWaitSec = 60
	eng, ff, _, st := newTestHarness(t, gp, []domain.RunnerPool{
		{Name: "default", Enabled: true, MaxActive: 2, RepoPatterns: []string{"*"}},
	})
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	eng.now = func() time.Time { return now }

	ff.addRepo("acme/app", "main-0")
	ff.branches["acme/app:release-1.x"] = "rel-0"
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	// main has 1 high-priority PR waiting on batch_min_wait_sec.
	ff.addPR("acme/app", forge.PullRequest{
		Number: 1, BaseBranch: "main", HeadSHA: "h1", MergeBase: "main-0", Mergeable: true,
		Labels: []forge.Label{{ID: 1, Name: "merge-queue"}, {ID: 3, Name: "priority/high"}},
	})
	// release-1.x has 2 ready PRs eligible to batch immediately!
	ff.addPR("acme/app", forge.PullRequest{Number: 2, BaseBranch: "release-1.x", HeadSHA: "h2", MergeBase: "rel-0", Mergeable: true, Labels: q})
	ff.addPR("acme/app", forge.PullRequest{Number: 3, BaseBranch: "release-1.x", HeadSHA: "h3", MergeBase: "rel-0", Mergeable: true, Labels: q})
	eng.WithGitBuilder(newBatchStubBuilder(ff, "acme/app"))

	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	batches, _ := st.ListActiveBatchesByRepo(ctx, "acme/app")
	if len(batches) != 1 || batches[0].BaseBranch != "release-1.x" {
		t.Fatalf("expected release-1.x batch to launch while main waits on batch_min_wait_sec, got %+v", batches)
	}
	it1, _ := st.GetOpenQueueItem(ctx, "acme/app", 1)
	if it1 == nil || it1.State != domain.StateQueued {
		t.Fatalf("expected main PR #1 to keep waiting in QUEUED for batch_min_wait_sec, got %+v", it1)
	}
}

func TestReconcileTimeoutExceedsGitCommandTimeout(t *testing.T) {
	if reconcileRepoTimeout <= gitops.GitCommandTimeout {
		t.Fatalf("reconcileRepoTimeout (%v) must exceed gitops.GitCommandTimeout (%v)", reconcileRepoTimeout, gitops.GitCommandTimeout)
	}
}

func newBatchStubBuilder(ff *fakeForge, fullName string) *fakeGitBuilder {
	return &fakeGitBuilder{fn: func(_ context.Context, req gitops.BuildBatchRequest) (gitops.BuildBatchResult, error) {
		sha := req.BatchBranch + "-sha"
		ff.branches[fullName+":"+req.BatchBranch] = sha
		included := make([]gitops.BuiltMember, 0, len(req.Items))
		for _, it := range req.Items {
			included = append(included, gitops.BuiltMember{PRNumber: it.PRNumber, HeadSHA: it.HeadSHA, CommitSHA: sha})
		}
		return gitops.BuildBatchResult{BatchHeadSHA: sha, Included: included}, nil
	}}
}
