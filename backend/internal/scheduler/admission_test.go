package scheduler

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/gitops"
	"github.com/GeWuYou/mergerail/internal/store"
)

type pausedBatchBuilder struct {
	gitops.Builder
	started chan struct{}
	resume  chan struct{}
}

func (b pausedBatchBuilder) BuildBatchBranch(ctx context.Context, req gitops.BuildBatchRequest) (gitops.BuildBatchResult, error) {
	if req.Repo == "first" {
		close(b.started)
		select {
		case <-b.resume:
		case <-ctx.Done():
			return gitops.BuildBatchResult{}, ctx.Err()
		}
	}
	return b.Builder.BuildBatchBranch(ctx, req)
}

type pausedSerialForge struct {
	forge.Client
	started chan struct{}
	resume  chan struct{}
}

func (f pausedSerialForge) GetPull(ctx context.Context, owner, repo string, pr int) (forge.PullRequest, error) {
	if repo == "first" {
		close(f.started)
		select {
		case <-f.resume:
		case <-ctx.Done():
			return forge.PullRequest{}, ctx.Err()
		}
	}
	return f.Client.GetPull(ctx, owner, repo, pr)
}

func TestSharedRunnerSlotIsReservedBeforeRemoteWork(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		firstSize, secondSize int
	}{
		{"serial against serial", 1, 1},
		{"serial against batch", 1, 2},
		{"building batch against serial", 2, 1},
		{"building batch against batch", 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runSharedRunnerSlotCase(t, tc.firstSize, tc.secondSize)
		})
	}
}

func runSharedRunnerSlotCase(t *testing.T, firstSize, secondSize int) {
	t.Helper()
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMinWaitSec = 0
	eng, ff, _, st := newTestHarness(t, gp, []domain.RunnerPool{
		{Name: "shared", Enabled: true, MaxActive: 1, RepoPatterns: []string{"acme/*"}},
		{Name: "independent", Enabled: true, MaxActive: 1, RepoPatterns: []string{"other/*"}},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	started, resume := make(chan struct{}), make(chan struct{})
	if firstSize == 1 {
		eng.forge = pausedSerialForge{Client: ff, started: started, resume: resume}
		eng.WithGitBuilder(&fakeGitBuilder{})
	} else {
		eng.WithGitBuilder(pausedBatchBuilder{Builder: &fakeGitBuilder{}, started: started, resume: resume})
	}
	seedPendingAdmissionRepo(ff, "acme/first", firstSize)
	seedPendingAdmissionRepo(ff, "acme/second", secondSize)
	seedPendingAdmissionRepo(ff, "other/independent", 1)

	finished := make(chan error, 1)
	go func() { finished <- eng.ReconcileRepo(ctx, "acme", "first") }()
	defer func() {
		close(resume)
		if err := <-finished; err != nil {
			t.Error(err)
		}
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("first repository never began remote work")
	}
	assertBlockedSecondAndOpenIndependent(ctx, t, eng, st, secondSize)
}

func seedPendingAdmissionRepo(ff *fakeForge, repo string, size int) {
	ff.addRepo(repo, "base")
	for n := 1; n <= size; n++ {
		sha := fmt.Sprintf("head-%d", n)
		ff.addPR(repo, forge.PullRequest{Number: n, HeadSHA: sha, MergeBase: "base", Mergeable: true, Labels: []forge.Label{{ID: 1, Name: "merge-queue"}}})
		ff.setStatus(repo, sha, "CI", "pending")
	}
}

func assertBlockedSecondAndOpenIndependent(ctx context.Context, t *testing.T, eng *Engine, st store.Store, secondSize int) {
	t.Helper()
	if err := eng.ReconcileRepo(ctx, "acme", "second"); err != nil {
		t.Fatal(err)
	}
	items, err := st.ListOpenQueueItemsByRepo(ctx, "acme/second")
	if err != nil || len(items) != secondSize {
		t.Fatalf("read second repository queue: %v, %v", items, err)
	}
	open, err := st.ListOpenQueueItems(ctx)
	if err != nil {
		t.Fatal(err)
	}
	batches, err := st.ListActiveBatches(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if slots := CountPoolActive(open, batches, &domain.RunnerPool{RepoPatterns: []string{"acme/*"}}, nil); slots != 1 {
		t.Fatalf("shared pool reports %d slots before CI starts, want 1", slots)
	}
	for _, item := range items {
		if item.State != domain.StateQueued {
			t.Errorf("second PR #%d entered %s while the first repository held the slot", item.PRNumber, item.State)
		}
	}
	if err := eng.ReconcileRepo(ctx, "other", "independent"); err != nil {
		t.Fatal(err)
	}
	item, err := st.GetOpenQueueItem(ctx, "other/independent", 1)
	if err != nil || item == nil || item.State != domain.StateWaitingCI {
		t.Fatalf("independent pool did not advance: %+v, %v", item, err)
	}
}

type failingPromotionStore struct{ store.Store }

func (s failingPromotionStore) UpdateQueueItem(ctx context.Context, item domain.QueueItem) error {
	if item.State == domain.StateCheckingHead {
		return errors.New("promotion write failed")
	}
	return s.Store.UpdateQueueItem(ctx, item)
}

func TestPromotionFailureDoesNotStartRemoteWork(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	eng, ff, _, st := newTestHarness(t, gp, nil)
	eng.store = failingPromotionStore{Store: st}
	ff.addRepo("acme/live", "new-base")
	ff.addPR("acme/live", forge.PullRequest{Number: 1, HeadSHA: "head", MergeBase: "old-base", Mergeable: true, Labels: []forge.Label{{ID: 1, Name: "merge-queue"}}})
	ctx := context.Background()
	if err := eng.ReconcileRepo(ctx, "acme", "live"); err != nil {
		t.Fatal(err)
	}
	item, err := st.GetOpenQueueItem(ctx, "acme/live", 1)
	if err != nil || item == nil || item.State != domain.StateQueued || len(ff.updateCalls) != 0 || len(ff.mergeCalls) != 0 {
		t.Fatalf("failed promotion started work: item=%+v updates=%v merges=%v err=%v", item, ff.updateCalls, ff.mergeCalls, err)
	}
}

func TestDryRunDoesNotUseSharedRunnerSlot(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	eng, ff, pm, st := newTestHarness(t, gp, nil)
	ctx := context.Background()
	dryRun := true
	if _, err := pm.UpsertRepoOverride(ctx, domain.RepoOverride{RepoFullName: "acme/demo", DryRun: &dryRun}); err != nil {
		t.Fatal(err)
	}
	for _, repo := range []string{"acme/demo", "acme/live"} {
		ff.addRepo(repo, "base")
		ff.addPR(repo, forge.PullRequest{Number: 1, HeadSHA: "head", MergeBase: "base", Mergeable: true, Labels: []forge.Label{{ID: 1, Name: "merge-queue"}}})
	}
	ff.setStatus("acme/demo", "head", "CI", "success")
	ff.setStatus("acme/live", "head", "CI", "pending")
	for _, repo := range []string{"demo", "demo", "live"} {
		if err := eng.ReconcileRepo(ctx, "acme", repo); err != nil {
			t.Fatal(err)
		}
	}
	demo, err := st.GetOpenQueueItem(ctx, "acme/demo", 1)
	if err != nil || demo == nil || demo.State != domain.StateQueued || !strings.HasPrefix(demo.LastCISummary, "[dry-run] Current pull request checks passed") {
		t.Fatalf("dry-run did not leave reusable observation: %+v, %v", demo, err)
	}
	live, err := st.GetOpenQueueItem(ctx, "acme/live", 1)
	if err != nil || live == nil || live.State != domain.StateWaitingCI {
		t.Fatalf("dry-run blocked the live queue: %+v, %v", live, err)
	}
	if n, err := st.CountEventsSince(ctx, "dry_run_merge_ready", time.Time{}); err != nil || n != 1 {
		t.Fatalf("repeated dry-run observation yielded %d events: %v", n, err)
	}
	if _, err := pm.UpsertRepoOverride(ctx, domain.RepoOverride{RepoFullName: "acme/demo"}); err != nil {
		t.Fatal(err)
	}
	if err := eng.ReconcileRepo(ctx, "acme", "demo"); err != nil {
		t.Fatal(err)
	}
	if len(ff.updateCalls) != 0 || len(ff.mergeCalls) != 0 || len(ff.comments) != 0 {
		t.Fatalf("dry-run or a blocked live promotion made remote writes: updates=%v merges=%v comments=%v", ff.updateCalls, ff.mergeCalls, ff.comments)
	}
}

type interruptedCandidateForge struct {
	forge.Client
	loseCreateResponse bool
	blockBranchRead    bool
}

func (f interruptedCandidateForge) CreatePull(ctx context.Context, owner, repo, title, body, head, base string, labels []int64) (forge.PullRequest, error) {
	pr, err := f.Client.CreatePull(ctx, owner, repo, title, body, head, base, labels)
	if err == nil && f.loseCreateResponse {
		return forge.PullRequest{}, context.DeadlineExceeded
	}
	return pr, err
}

func (f interruptedCandidateForge) GetBranch(ctx context.Context, owner, repo, branch string) (forge.Branch, error) {
	if f.blockBranchRead && strings.HasPrefix(branch, batchBranchPrefix) {
		return forge.Branch{}, context.DeadlineExceeded
	}
	return f.Client.GetBranch(ctx, owner, repo, branch)
}

func TestInterruptedCandidateRetainsSlotUntilReadback(t *testing.T) {
	for _, interruption := range []string{"git push", "candidate PR creation"} {
		t.Run(interruption, func(t *testing.T) {
			runInterruptedCandidateCase(t, interruption)
		})
	}
}

func runInterruptedCandidateCase(t *testing.T, interruption string) {
	t.Helper()
	ctx := context.Background()
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMinWaitSec = 0
	eng, ff, pm, st := newTestHarness(t, gp, nil)
	eng.forge = interruptedCandidateForge{Client: ff, loseCreateResponse: interruption == "candidate PR creation"}
	eng.WithGitBuilder(&fakeGitBuilder{fn: func(_ context.Context, req gitops.BuildBatchRequest) (gitops.BuildBatchResult, error) {
		result := gitops.BuildBatchResult{BatchHeadSHA: "candidate"}
		for _, member := range req.Items {
			result.Included = append(result.Included, gitops.BuiltMember{PRNumber: member.PRNumber, HeadSHA: member.HeadSHA, CommitSHA: fmt.Sprintf("member-%d", member.PRNumber)})
		}
		if err := req.BeforePush(result); err != nil {
			return gitops.BuildBatchResult{}, err
		}
		ff.branches["acme/app:"+req.BatchBranch] = result.BatchHeadSHA
		if interruption == "git push" {
			return gitops.BuildBatchResult{}, context.DeadlineExceeded
		}
		return result, nil
	}})
	seedPendingAdmissionRepo(ff, "acme/app", 2)
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatal(err)
	}
	active, err := st.ListActiveBatches(ctx)
	if err != nil || len(active) != 1 || active[0].State != domain.BatchBuilding || active[0].BatchHeadSHA != "candidate" {
		t.Fatalf("candidate identity was lost after %s: %+v, %v", interruption, active, err)
	}
	disabled := false
	if _, err := pm.UpsertRepoOverride(ctx, domain.RepoOverride{RepoFullName: "acme/app", BatchEnabled: &disabled}); err != nil {
		t.Fatal(err)
	}
	restarted := NewEngine(st, interruptedCandidateForge{Client: ff, blockBranchRead: true}, pm, nil, eng.logger)
	restarted.cancelPollDelays = []time.Duration{0}
	assertInterruptedCandidateRecovery(ctx, t, restarted, ff, st, active[0].ID, active[0].BatchBranch, interruption)
}

func assertInterruptedCandidateRecovery(ctx context.Context, t *testing.T, restarted *Engine, ff *fakeForge, st store.Store, batchID, branch, interruption string) {
	t.Helper()
	if err := restarted.ManualAbortBatch(ctx, "acme", "app"); !errors.Is(err, domain.ErrVersionConflict) {
		t.Fatalf("manual abort of an interrupted candidate returned %v, want conflict", err)
	}
	active, err := st.ListActiveBatches(ctx)
	if err != nil || len(active) != 1 || active[0].ID != batchID || active[0].State != domain.BatchBuilding ||
		active[0].BatchHeadSHA != "candidate" || len(ff.closedPulls) != 0 || len(ff.deletedBranches) != 0 {
		t.Fatalf("manual abort did not preserve the pending candidate: active=%+v closed=%v deleted=%v err=%v",
			active, ff.closedPulls, ff.deletedBranches, err)
	}
	if err := restarted.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatal(err)
	}
	active, err = st.ListActiveBatches(ctx)
	if err != nil || len(active) != 1 || len(ff.deletedBranches) != 0 {
		t.Fatalf("unknown readback released the candidate: %+v, deleted=%v, err=%v", active, ff.deletedBranches, err)
	}
	restarted.forge = ff
	if err := restarted.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatal(err)
	}
	active, err = st.ListActiveBatches(ctx)
	if err != nil || len(active) != 0 || len(ff.deletedBranches) != 1 || ff.deletedBranches[0] != branch || len(ff.mergeCalls) != 0 {
		t.Fatalf("readback did not settle the original candidate: %+v, deleted=%v, merges=%v, err=%v", active, ff.deletedBranches, ff.mergeCalls, err)
	}
	if interruption == "candidate PR creation" && (len(ff.closedPulls) != 1 || ff.closedPulls[0] != 901) {
		t.Fatalf("did not close exactly the candidate whose creation response was lost: %v", ff.closedPulls)
	}
}
