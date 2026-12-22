package scheduler

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/gitops"
	"github.com/GeWuYou/mergerail/internal/store"
)

func setVerifiedRunSuccess(ff *fakeForge, repo string, runID int64, jobID int64, prNum int, sha string) {
	ff.mu.Lock()
	defer ff.mu.Unlock()
	runURL := fmt.Sprintf("https://gitea.example/%s/actions/runs/%d", repo, runID)
	ff.runs[repo] = append(ff.runs[repo], forge.ActionRun{
		ID: runID, RunNumber: runID, Event: "pull_request", Status: "completed", Conclusion: "success",
		HeadSHA: sha, HTMLURL: runURL, PullNumbers: []int{prNum},
	})
	ff.statuses[repo+":"+sha] = forge.CombinedStatus{Statuses: []forge.CommitStatus{{
		Context: testVerifiedCheck, Status: "success", TargetURL: fmt.Sprintf("/%s/actions/runs/%d/jobs/%d", repo, runID, jobID),
	}}}
	if ff.runJobs == nil {
		ff.runJobs = make(map[int64][]forge.ActionJob)
	}
	ff.runJobs[runID] = []forge.ActionJob{{ID: jobID, Name: "Verify tree", Status: "completed", Conclusion: "success"}}
}

func setVerifiedRunState(ff *fakeForge, repo string, runID int64, jobID int64, prNum int, sha, status, conclusion string) {
	ff.mu.Lock()
	defer ff.mu.Unlock()
	runURL := fmt.Sprintf("https://gitea.example/%s/actions/runs/%d", repo, runID)
	ff.runs[repo] = append(ff.runs[repo], forge.ActionRun{
		ID: runID, RunNumber: runID, Event: "pull_request", Status: status, Conclusion: conclusion,
		HeadSHA: sha, HTMLURL: runURL, PullNumbers: []int{prNum},
	})
	stVal := "pending"
	switch conclusion {
	case "failure":
		stVal = "failure"
	case "success":
		stVal = "success"
	}
	ff.statuses[repo+":"+sha] = forge.CombinedStatus{Statuses: []forge.CommitStatus{{
		Context: testVerifiedCheck, Status: stVal, TargetURL: fmt.Sprintf("/%s/actions/runs/%d/jobs/%d", repo, runID, jobID),
	}}}
	if ff.runJobs == nil {
		ff.runJobs = make(map[int64][]forge.ActionJob)
	}
	ff.runJobs[runID] = []forge.ActionJob{{ID: jobID, Name: "Verify tree", Status: status, Conclusion: conclusion}}
}

func trainTestPolicy(depth int) domain.GlobalPolicy {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.MergeMethod = verifiedMergeMethod
	gp.BatchEnabled = true
	gp.BatchMaxSize = 3
	gp.BatchMinWaitSec = 0
	gp.SpeculativeDepth = depth
	gp.CancelSupersededMainCI = false
	return gp
}

func newTrainTestBuilder(ff *fakeForge) *fakeGitBuilder {
	return &fakeGitBuilder{
		firstParent: true,
		fn: func(_ context.Context, req gitops.BuildBatchRequest) (gitops.BuildBatchResult, error) {
			sha := "cand-" + req.BatchBranch
			ff.mu.Lock()
			ff.branches[req.Owner+"/"+req.Repo+":"+req.BatchBranch] = sha
			ff.mu.Unlock()
			var inc []gitops.BuiltMember
			for _, it := range req.Items {
				inc = append(inc, gitops.BuiltMember{PRNumber: it.PRNumber, HeadSHA: it.HeadSHA, CommitSHA: sha})
			}
			return gitops.BuildBatchResult{BatchHeadSHA: sha, Included: inc}, nil
		},
	}
}

func assertMergedHistoryBatchID(ctx context.Context, t *testing.T, st store.Store, prNumber int, wantBatchID string) {
	t.Helper()
	hist, _, err := st.ListTerminalQueueItems(ctx, store.HistoryFilter{RepoFullName: testVerifiedRepo, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hist {
		if h.PRNumber == prNumber && h.State == domain.StateMerged {
			if h.BatchID != wantBatchID {
				t.Fatalf("expected merged PR #%d to preserve BatchID=%s, got %s", prNumber, wantBatchID, h.BatchID)
			}
			return
		}
	}
	t.Fatalf("expected merged PR #%d in history, got %+v", prNumber, hist)
}

func TestSpeculativeTrain_Depth2OutOfOrderGreenAndZeroReCI(t *testing.T) {
	ctx := context.Background()
	eng, ff, _, st := newTestHarness(t, trainTestPolicy(2), []domain.RunnerPool{
		{Name: "ci", Enabled: true, MaxActive: 2, RepoPatterns: []string{"lab/*"}},
	})
	protectVerifiedTestRepo(ff)
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR(testVerifiedRepo, forge.PullRequest{
		Number: 1, Title: "PR 1", HeadBranch: "f1", HeadSHA: "s0-head", MergeBase: "base", Mergeable: true, Labels: q,
	})
	gb := newTrainTestBuilder(ff)
	eng.WithGitBuilder(gb)

	setVerifiedRunState(ff, testVerifiedRepo, 10, 100, 1, "s0-head", "in_progress", "")
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	if it1, _ := st.GetOpenQueueItem(ctx, testVerifiedRepo, 1); it1 == nil || it1.State != domain.StateWaitingCI || it1.BatchID != "" {
		t.Fatalf("expected PR #1 direct-FF waiting CI at slot 0, got %+v", it1)
	}

	// PR #2 arrives while PR #1 is running CI -> must immediately spawn trailing Train slot 1!
	ff.addPR(testVerifiedRepo, forge.PullRequest{
		Number: 2, Title: "PR 2", HeadBranch: "f2", HeadSHA: "h2", MergeBase: "base", Mergeable: true, Labels: q,
	})
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("reconcile 2: %v", err)
	}
	slot1 := mustSingleTrailingSlot(ctx, t, st, gb)

	// Out-of-order green: Slot 1 finishes CI BEFORE PR #1 -> Slot 1 MUST NOT merge early!
	setVerifiedRunSuccess(ff, testVerifiedRepo, 11, 101, slot1.BatchPRNumber, slot1.BatchHeadSHA)
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("reconcile 3: %v", err)
	}
	if len(ff.mergeCalls) != 0 {
		t.Fatalf("slot 1 merged before predecessor slot 0! mergeCalls=%v", ff.mergeCalls)
	}
	if batches, _ := st.ListActiveBatchesByRepo(ctx, testVerifiedRepo); len(batches) != 1 || batches[0].State != domain.BatchWaitingCI || !strings.Contains(batches[0].LastCISummary, "waiting for predecessor") {
		t.Fatalf("expected slot 1 waiting for predecessor, got %+v", batches)
	}

	// Now PR #1 finishes CI -> merges main to s0-head -> Slot 1 promotes to pos=0 -> Reconcile merges Slot 1 with ZERO rebuild!
	setVerifiedRunSuccess(ff, testVerifiedRepo, 12, 102, 1, "s0-head")
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("reconcile 4: %v", err)
	}
	if gotMain := ff.branches[testVerifiedRepo+":main"]; gotMain != "s0-head" {
		t.Fatalf("expected main fast-forwarded to s0-head, got %s", gotMain)
	}
	if batches, _ := st.ListActiveBatchesByRepo(ctx, testVerifiedRepo); len(batches) != 1 || batches[0].TrainPosition != 0 {
		t.Fatalf("expected slot 1 promoted to pos=0, got %+v", batches)
	}

	ff.mu.Lock()
	ff.pulls[testVerifiedRepo+"#2"].Merged = true
	ff.mu.Unlock()
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("reconcile 5: %v", err)
	}
	if gotMain := ff.branches[testVerifiedRepo+":main"]; gotMain != slot1.BatchHeadSHA {
		t.Fatalf("expected main fast-forwarded to slot 1 SHA %s, got %s", slot1.BatchHeadSHA, gotMain)
	}
	if len(gb.calls) != 1 {
		t.Fatalf("expected ZERO git rebuilds after promotion, got %d build calls", len(gb.calls))
	}
	assertMergedHistoryBatchID(ctx, t, st, 2, slot1.ID)
}

func mustSingleTrailingSlot(ctx context.Context, t *testing.T, st store.Store, gb *fakeGitBuilder) domain.QueueBatch {
	t.Helper()
	batches, err := st.ListActiveBatchesByRepo(ctx, testVerifiedRepo)
	if err != nil || len(batches) != 1 || batches[0].TrainPosition != 1 || batches[0].BaseSHA != "s0-head" {
		t.Fatalf("expected trailing batch at pos=1 on s0-head, got %+v err=%v", batches, err)
	}
	if len(gb.calls) != 1 || gb.calls[0].BaseRef != "refs/pull/1/head" || !gb.calls[0].SingleCandidate {
		t.Fatalf("expected speculative build from refs/pull/1/head, got %+v", gb.calls)
	}
	return batches[0]
}

func TestSpeculativeTrain_CascadeAbortOnHeadFailureAndNoFalseBlame(t *testing.T) {
	ctx := context.Background()
	eng, ff, _, st := newTestHarness(t, trainTestPolicy(2), []domain.RunnerPool{
		{Name: "ci", Enabled: true, MaxActive: 2, RepoPatterns: []string{"lab/*"}},
	})
	protectVerifiedTestRepo(ff)
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR(testVerifiedRepo, forge.PullRequest{
		Number: 1, Title: "PR 1", HeadBranch: "f1", HeadSHA: "s0-head", MergeBase: "base", Mergeable: true, Labels: q,
	})
	gb := &fakeGitBuilder{
		firstParent: true,
		fn: func(_ context.Context, req gitops.BuildBatchRequest) (gitops.BuildBatchResult, error) {
			sha := "cand-" + req.BatchBranch
			ff.mu.Lock()
			ff.branches[req.Owner+"/"+req.Repo+":"+req.BatchBranch] = sha
			ff.mu.Unlock()
			var inc []gitops.BuiltMember
			for _, it := range req.Items {
				inc = append(inc, gitops.BuiltMember{PRNumber: it.PRNumber, HeadSHA: it.HeadSHA, CommitSHA: sha})
			}
			return gitops.BuildBatchResult{BatchHeadSHA: sha, Included: inc}, nil
		},
	}
	eng.WithGitBuilder(gb)

	setVerifiedRunState(ff, testVerifiedRepo, 20, 200, 1, "s0-head", "in_progress", "")
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatal(err)
	}
	ff.addPR(testVerifiedRepo, forge.PullRequest{
		Number: 2, Title: "PR 2", HeadBranch: "f2", HeadSHA: "h2", MergeBase: "base", Mergeable: true, Labels: q,
	})
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatal(err)
	}
	batches, _ := st.ListActiveBatchesByRepo(ctx, testVerifiedRepo)
	if len(batches) != 1 {
		t.Fatalf("expected 1 trailing batch, got %+v", batches)
	}
	slot1 := batches[0]

	// PR #1 fails CI -> Slot 1 must be cascade-aborted, PR #2 returned to QUEUED (ForceSerial=false),
	// and promoted cleanly on main!
	setVerifiedRunState(ff, testVerifiedRepo, 21, 201, 1, "s0-head", "completed", "failure")
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatal(err)
	}
	if len(ff.closedPulls) == 0 || ff.closedPulls[0] != slot1.BatchPRNumber {
		t.Fatalf("expected trailing batch PR #%d closed on cascade abort, got %v", slot1.BatchPRNumber, ff.closedPulls)
	}
	it2, _ := st.GetOpenQueueItem(ctx, testVerifiedRepo, 2)
	if it2 == nil || it2.State == domain.StateEjected || it2.ForceSerial {
		t.Fatalf("PR #2 must NOT be ejected or forced serial after predecessor failure, got %+v", it2)
	}
}

func TestSpeculativeTrain_DeferredConflictCachesAndAvoidsHotLoop(t *testing.T) {
	ctx := context.Background()
	eng, ff, _, st := newTestHarness(t, trainTestPolicy(2), []domain.RunnerPool{
		{Name: "ci", Enabled: true, MaxActive: 2, RepoPatterns: []string{"lab/*"}},
	})
	protectVerifiedTestRepo(ff)
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR(testVerifiedRepo, forge.PullRequest{
		Number: 1, Title: "PR 1", HeadBranch: "f1", HeadSHA: "s0-head", MergeBase: "base", Mergeable: true, Labels: q,
	})
	gb := &fakeGitBuilder{
		firstParent: true,
		fn: func(_ context.Context, _ gitops.BuildBatchRequest) (gitops.BuildBatchResult, error) {
			return gitops.BuildBatchResult{
				Deferred: []gitops.DeferredMember{{PRNumber: 2, HeadSHA: "h2", Reason: "CONFLICT in shared.txt"}},
			}, nil
		},
	}
	eng.WithGitBuilder(gb)

	setVerifiedRunState(ff, testVerifiedRepo, 30, 300, 1, "s0-head", "in_progress", "")
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatal(err)
	}
	ff.addPR(testVerifiedRepo, forge.PullRequest{
		Number: 2, Title: "PR 2", HeadBranch: "f2", HeadSHA: "h2", MergeBase: "base", Mergeable: true, Labels: q,
	})
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatal(err)
	}
	// PR #2 must stay QUEUED (NOT ejected!) and build must NOT repeat on subsequent reconcile ticks!
	it2, _ := st.GetOpenQueueItem(ctx, testVerifiedRepo, 2)
	if it2 == nil || it2.State != domain.StateQueued {
		t.Fatalf("expected conflicting trailing PR #2 deferred in QUEUED, got %+v", it2)
	}
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatal(err)
	}
	if len(gb.calls) != 1 {
		t.Fatalf("expected deferred conflict cache to prevent retry hot-loop, got %d git build calls", len(gb.calls))
	}
}

func TestSmartSoloBatchWait_UpToDateVsBehind(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMinWaitSec = 45
	eff := domain.EffectivePolicy{GlobalPolicy: gp}
	eng := &Engine{train: newTrainState()}
	t0 := time.Date(2026, 12, 20, 6, 0, 0, 0, time.UTC)

	upToDateItem := domain.QueueItem{PRNumber: 1, EnqueuedAt: t0}
	behindItem := domain.QueueItem{PRNumber: 2, EnqueuedAt: t0}
	prs := map[int]forge.PullRequest{
		1: {Number: 1, BaseSHA: "main-1", MergeBase: "main-1"},
		2: {Number: 2, BaseSHA: "main-1", MergeBase: "main-0"},
	}

	// At t0 + 15s: up-to-date PR still waits (30s left); behind PR has exceeded 10s cap -> promotes immediately!
	rem1, wait1 := eng.shouldWaitForBatchMembers(eff, upToDateItem, prs, t0.Add(15*time.Second))
	if !wait1 || rem1 != 30*time.Second {
		t.Fatalf("expected up-to-date PR to wait 30s, got wait=%v rem=%v", wait1, rem1)
	}
	rem2, wait2 := eng.shouldWaitForBatchMembers(eff, behindItem, prs, t0.Add(15*time.Second))
	if wait2 || rem2 != 0 {
		t.Fatalf("expected behind PR to cap wait at 10s and promote at 15s, got wait=%v rem=%v", wait2, rem2)
	}
}

func TestCountPoolActive_MultiSlotTrainAndNoBuildingDoubleCount(t *testing.T) {
	pool := &domain.RunnerPool{Name: "ci", Enabled: true, MaxActive: 3, RepoPatterns: []string{"lab/*"}}

	// Case A: Single-PR candidate BUILDING while item is still CHECKING_HEAD (BatchID="") -> must count as 1 slot!
	openA := []domain.QueueItem{{RepoFullName: "lab/game", BaseBranch: "main", PRNumber: 1, State: domain.StateCheckingHead, BatchID: ""}}
	batchesA := []domain.QueueBatch{{ID: "0195b4e2-3d9a-7000-8000-000000000001", RepoFullName: "lab/game", BaseBranch: "main", State: domain.BatchBuilding, MemberPRs: []int{1}}}
	if got := CountPoolActive(openA, batchesA, pool, nil); got != 1 {
		t.Fatalf("expected 1 slot during single-PR candidate build, got %d", got)
	}

	// Case B: Direct-FF head (slot 0) + speculative trailing batch (slot 1) -> must count as 2 slots!
	openB := []domain.QueueItem{
		{RepoFullName: "lab/game", BaseBranch: "main", PRNumber: 1, State: domain.StateWaitingCI, BatchID: ""},
		{RepoFullName: "lab/game", BaseBranch: "main", PRNumber: 2, State: domain.StateWaitingCI, BatchID: "0195b4e2-3d9a-7000-8000-000000000002"},
	}
	batchesB := []domain.QueueBatch{
		{ID: "0195b4e2-3d9a-7000-8000-000000000002", RepoFullName: "lab/game", BaseBranch: "main", TrainPosition: 1, State: domain.BatchWaitingCI, MemberPRs: []int{2}},
	}
	if got := CountPoolActive(openB, batchesB, pool, nil); got != 2 {
		t.Fatalf("expected 2 slots for 2-slot train, got %d", got)
	}
}

func TestSpeculativeTrain_BatchHeadPromotesTrailingBatchWithZeroReCI(t *testing.T) {
	ctx := context.Background()
	eng, ff, _, st := newTestHarness(t, trainTestPolicy(2), []domain.RunnerPool{
		{Name: "ci", Enabled: true, MaxActive: 2, RepoPatterns: []string{"lab/*"}},
	})
	protectVerifiedTestRepo(ff)
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR(testVerifiedRepo, forge.PullRequest{
		Number: 1, Title: "PR 1", HeadBranch: "f1", HeadSHA: "h1", MergeBase: "base", Mergeable: true, Labels: q,
	})
	ff.addPR(testVerifiedRepo, forge.PullRequest{
		Number: 2, Title: "PR 2", HeadBranch: "f2", HeadSHA: "h2", MergeBase: "base", Mergeable: true, Labels: q,
	})

	gb := &fakeGitBuilder{
		firstParent: true,
		fn: func(_ context.Context, req gitops.BuildBatchRequest) (gitops.BuildBatchResult, error) {
			sha := "cand-" + req.BatchBranch
			ff.mu.Lock()
			ff.branches[req.Owner+"/"+req.Repo+":"+req.BatchBranch] = sha
			ff.mu.Unlock()
			var inc []gitops.BuiltMember
			for _, it := range req.Items {
				inc = append(inc, gitops.BuiltMember{PRNumber: it.PRNumber, HeadSHA: it.HeadSHA, CommitSHA: sha})
			}
			return gitops.BuildBatchResult{BatchHeadSHA: sha, Included: inc}, nil
		},
	}
	eng.WithGitBuilder(gb)

	// Reconcile 1: PR #1 + PR #2 form Batch #1 at TrainPosition=0.
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	batches, err := st.ListActiveBatchesByRepo(ctx, testVerifiedRepo)
	if err != nil || len(batches) != 1 || batches[0].TrainPosition != 0 || len(batches[0].MemberPRs) != 2 {
		t.Fatalf("expected 2-PR slot-0 batch, got %+v err=%v", batches, err)
	}
	slot0 := batches[0]
	setVerifiedRunState(ff, testVerifiedRepo, 20, 200, slot0.BatchPRNumber, slot0.BatchHeadSHA, "in_progress", "")

	// Reconcile 2: PR #3 arrives while Slot 0 Batch #1 is waiting CI -> spawns Slot 1 Batch #2 on refs/heads/mq-batch-1!
	ff.addPR(testVerifiedRepo, forge.PullRequest{
		Number: 3, Title: "PR 3", HeadBranch: "f3", HeadSHA: "h3", MergeBase: "base", Mergeable: true, Labels: q,
	})
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("reconcile 2: %v", err)
	}
	batches, err = st.ListActiveBatchesByRepo(ctx, testVerifiedRepo)
	if err != nil || len(batches) != 2 || batches[1].TrainPosition != 1 || batches[1].ParentBatchID != slot0.ID {
		t.Fatalf("expected 2 active train batches [pos=0, pos=1], got %+v err=%v", batches, err)
	}
	slot1 := batches[1]

	// Out-of-order green: Slot 1 finishes CI before Slot 0 -> stays WAITING_CI without merging.
	setVerifiedRunSuccess(ff, testVerifiedRepo, 21, 201, slot1.BatchPRNumber, slot1.BatchHeadSHA)
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("reconcile 3: %v", err)
	}
	if len(ff.mergeCalls) != 0 {
		t.Fatalf("slot 1 merged early: %v", ff.mergeCalls)
	}

	// Slot 0 finishes CI -> merges main to slot0.BatchHeadSHA -> MUST promote slot 1 to pos=0 WITHOUT cascade-aborting it in the same reconcile!
	setVerifiedRunSuccess(ff, testVerifiedRepo, 22, 202, slot0.BatchPRNumber, slot0.BatchHeadSHA)
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("reconcile 4: %v", err)
	}
	if gotMain := ff.branches[testVerifiedRepo+":main"]; gotMain != slot0.BatchHeadSHA {
		t.Fatalf("expected main at slot 0 SHA %s, got %s", slot0.BatchHeadSHA, gotMain)
	}
	batches, err = st.ListActiveBatchesByRepo(ctx, testVerifiedRepo)
	if err != nil || len(batches) != 1 || batches[0].ID != slot1.ID || batches[0].TrainPosition != 0 || batches[0].ParentBatchID != "" {
		t.Fatalf("expected slot 1 promoted to pos=0 (not cascade-aborted!), got %+v err=%v", batches, err)
	}

	// Next reconcile merges promoted Slot 1 with ZERO rebuilds!
	ff.mu.Lock()
	ff.pulls[testVerifiedRepo+"#3"].Merged = true
	ff.mu.Unlock()
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("reconcile 5: %v", err)
	}
	if gotMain := ff.branches[testVerifiedRepo+":main"]; gotMain != slot1.BatchHeadSHA {
		t.Fatalf("expected main at slot 1 SHA %s, got %s", slot1.BatchHeadSHA, gotMain)
	}
	if len(gb.calls) != 2 {
		t.Fatalf("expected exactly 2 git builds total (zero rebuild after promotion), got %d", len(gb.calls))
	}
}

func TestTrainSlot1SurvivesSlot0FastForwardPendingAutodetect(t *testing.T) {
	ctx := context.Background()
	eng, ff, _, st := newTestHarness(t, trainTestPolicy(2), []domain.RunnerPool{
		{Name: "ci", Enabled: true, MaxActive: 2, RepoPatterns: []string{"lab/*"}},
	})
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	eng.now = func() time.Time { return now }

	gb, slot0, slot1 := setupSinglePRSlot0WithTrailingSlot1(ctx, t, eng, ff, st)
	setVerifiedRunSuccess(ff, testVerifiedRepo, 31, 301, slot1.BatchPRNumber, slot1.BatchHeadSHA)
	setVerifiedRunSuccess(ff, testVerifiedRepo, 32, 302, slot0.BatchPRNumber, slot0.BatchHeadSHA)

	// Pass 1: slot 0 fast-forwards main while Gitea autodetect lags (PR #1 still Merged=false).
	mustReconcileLabGame(ctx, t, eng, "reconcile 3 (slot0 FF lands, autodetect pending)")
	if gotMain := ff.branches[testVerifiedRepo+":main"]; gotMain != slot0.BatchHeadSHA {
		t.Fatalf("expected main fast-forwarded to slot0 SHA %s, got %s", slot0.BatchHeadSHA, gotMain)
	}
	assertSlot0PendingAndSlot1Intact(ctx, t, st, ff, slot1.ID, "first pass")

	// Pass 2 (5s later, < 15s grace): still waiting on autodetect, still no manual fallback, slot 1 intact.
	now = now.Add(5 * time.Second)
	mustReconcileLabGame(ctx, t, eng, "reconcile 4 (5s grace)")
	assertSlot0PendingAndSlot1Intact(ctx, t, st, ff, slot1.ID, "5s grace")

	// Pass 3 (16s after pending record, >= 15s grace, AllowManualMerge=true):
	// falls back to MarkPullManuallyMerged, finalizes slot 0, and promotes slot 1 with zero rebuilds.
	now = now.Add(11 * time.Second)
	mustReconcileLabGame(ctx, t, eng, "reconcile 5 (grace expired -> manual fallback)")
	if len(ff.manuallyMerged) != 1 || ff.manuallyMerged[0] != testVerifiedRepo+"#1" {
		t.Fatalf("expected manual merge fallback for PR #1 after 15s grace, got %v", ff.manuallyMerged)
	}
	batches, err := st.ListActiveBatchesByRepo(ctx, testVerifiedRepo)
	if err != nil || len(batches) != 1 || batches[0].ID != slot1.ID || batches[0].TrainPosition != 0 || batches[0].ParentBatchID != "" {
		t.Fatalf("expected slot 1 promoted to pos=0 after slot 0 manual fallback, got %+v err=%v", batches, err)
	}
	if len(gb.calls) != 2 {
		t.Fatalf("expected zero rebuilds for slot 1 (total 2 builds), got %d", len(gb.calls))
	}
}

func setupSinglePRSlot0WithTrailingSlot1(
	ctx context.Context, t *testing.T, eng *Engine, ff *fakeForge, st store.Store,
) (*fakeGitBuilder, domain.QueueBatch, domain.QueueBatch) {
	t.Helper()
	protectVerifiedTestRepo(ff)
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR(testVerifiedRepo, forge.PullRequest{
		Number: 1, Title: "PR 1", HeadBranch: "f1", HeadSHA: "h1", MergeBase: "old-base", Mergeable: true, Labels: q,
	})
	gb := newTrainTestBuilder(ff)
	gb.firstParent = false
	eng.WithGitBuilder(gb)

	mustReconcileLabGame(ctx, t, eng, "reconcile 1")
	batches, err := st.ListActiveBatchesByRepo(ctx, testVerifiedRepo)
	if err != nil || len(batches) != 1 || batches[0].TrainPosition != 0 || len(batches[0].MemberPRs) != 1 {
		t.Fatalf("expected single-PR slot-0 batch, got %+v err=%v", batches, err)
	}
	slot0 := batches[0]
	setVerifiedRunState(ff, testVerifiedRepo, 30, 300, slot0.BatchPRNumber, slot0.BatchHeadSHA, "in_progress", "")

	ff.addPR(testVerifiedRepo, forge.PullRequest{
		Number: 2, Title: "PR 2", HeadBranch: "f2", HeadSHA: "h2", MergeBase: "old-base", Mergeable: true, Labels: q,
	})
	mustReconcileLabGame(ctx, t, eng, "reconcile 2")
	batches, err = st.ListActiveBatchesByRepo(ctx, testVerifiedRepo)
	if err != nil || len(batches) != 2 || batches[1].TrainPosition != 1 || batches[1].ParentBatchID != slot0.ID {
		t.Fatalf("expected 2 active train batches [pos=0, pos=1], got %+v err=%v", batches, err)
	}
	return gb, slot0, batches[1]
}

func mustReconcileLabGame(ctx context.Context, t *testing.T, eng *Engine, label string) {
	t.Helper()
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("%s: %v", label, err)
	}
}

func assertSlot0PendingAndSlot1Intact(
	ctx context.Context, t *testing.T, st store.Store, ff *fakeForge, slot1ID, stage string,
) {
	t.Helper()
	if len(ff.manuallyMerged) != 0 {
		t.Fatalf("%s: single-PR autodetect fallback must not fire yet, got manuallyMerged=%v", stage, ff.manuallyMerged)
	}
	batches, err := st.ListActiveBatchesByRepo(ctx, testVerifiedRepo)
	if err != nil || len(batches) != 2 || batches[0].State != domain.BatchMerging || batches[1].ID != slot1ID || batches[1].TrainPosition != 1 {
		t.Fatalf("%s: slot 1 must survive slot 0 BatchMerging autodetect lag without abort, got %+v err=%v", stage, batches, err)
	}
}
