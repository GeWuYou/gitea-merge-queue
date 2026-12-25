package scheduler

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/config"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
)

type laneFakeForge struct {
	*fakeForge
	filesMu       sync.Mutex
	prFiles       map[int][]string
	fileListCalls int
	caps          *forge.Capabilities
}

func (f *laneFakeForge) ListPullFiles(_ context.Context, _, _ string, number int) ([]string, error) {
	f.filesMu.Lock()
	defer f.filesMu.Unlock()
	f.fileListCalls++
	return append([]string(nil), f.prFiles[number]...), nil
}

func (f *laneFakeForge) Capabilities() forge.Capabilities {
	if f.caps != nil {
		return *f.caps
	}
	return forge.DefaultCapabilities(forge.TypeGitea)
}

func newLaneTestHarness(
	t *testing.T,
	gp domain.GlobalPolicy,
	pools []domain.RunnerPool,
	lanes []domain.QueueLane,
	withFilesInspector bool,
) (*Engine, *laneFakeForge, *sqlite.Store) {
	t.Helper()
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "lanes.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	base := newFakeForge()
	lff := &laneFakeForge{
		fakeForge: base,
		prFiles:   make(map[int][]string),
	}
	var client forge.Client = base
	if withFilesInspector {
		client = lff
	}

	pm, err := policy.NewManager(ctx, st, client, &config.BootstrapPolicy{Global: gp, Pools: pools})
	if err != nil {
		t.Fatalf("new policy manager: %v", err)
	}
	if len(lanes) > 0 {
		if _, err := pm.UpsertRepoOverride(ctx, domain.RepoOverride{
			RepoFullName: "acme/mono",
			Lanes:        lanes,
		}); err != nil {
			t.Fatalf("UpsertRepoOverride: %v", err)
		}
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := NewEngine(st, client, pm, nil, logger)
	eng.cancelPollDelays = []time.Duration{0}
	return eng, lff, st
}

func testMonorepoLanes() []domain.QueueLane {
	return []domain.QueueLane{
		{Name: "backend", Paths: []string{"backend/**"}},
		{Name: "frontend", Paths: []string{"frontend/**"}},
	}
}

func TestLanes_DisjointBackendAndFrontendRunConcurrentlyWhenMaxActiveAllows(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = false
	gp.CancelSupersededMainCI = false

	pools := []domain.RunnerPool{{
		Name: "mono-pool", Enabled: true, MaxActive: 2, RepoPatterns: []string{"acme/*"},
	}}
	eng, lff, st := newLaneTestHarness(t, gp, pools, testMonorepoLanes(), true)

	lff.addRepo("acme/mono", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	lff.addPR("acme/mono", forge.PullRequest{Number: 1, Title: "BE 1", HeadBranch: "be-1", HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})
	lff.addPR("acme/mono", forge.PullRequest{Number: 2, Title: "FE 1", HeadBranch: "fe-1", HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q})
	lff.addPR("acme/mono", forge.PullRequest{Number: 3, Title: "BE 2", HeadBranch: "be-2", HeadSHA: "h3", MergeBase: "main-0", Mergeable: true, Labels: q})
	lff.prFiles[1] = []string{"backend/internal/api/routes.go"}
	lff.prFiles[2] = []string{"frontend/src/App.tsx"}
	lff.prFiles[3] = []string{"backend/internal/store/db.go"}

	ctx := context.Background()
	if err := eng.ReconcileRepo(ctx, "acme", "mono"); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	it1, _ := st.GetOpenQueueItem(ctx, "acme/mono", 1)
	it2, _ := st.GetOpenQueueItem(ctx, "acme/mono", 2)
	it3, _ := st.GetOpenQueueItem(ctx, "acme/mono", 3)
	if it1 == nil || it1.Lane != "backend" || it1.State != domain.StateWaitingCI {
		t.Fatalf("expected PR #1 active in backend lane, got %+v", it1)
	}
	if it2 == nil || it2.Lane != "frontend" || it2.State != domain.StateWaitingCI {
		t.Fatalf("expected PR #2 active concurrently in frontend lane, got %+v", it2)
	}
	if it3 == nil || it3.Lane != "backend" || it3.State != domain.StateQueued {
		t.Fatalf("expected PR #3 queued behind PR #1 in backend lane, got %+v", it3)
	}
}

func TestLanes_DisjointBatchesRunConcurrentlyAndRespectPoolMaxActive(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMaxSize = 3
	gp.BatchMinWaitSec = 0
	gp.CancelSupersededMainCI = false

	pools := []domain.RunnerPool{{
		Name: "mono-pool", Enabled: true, MaxActive: 2, RepoPatterns: []string{"acme/*"},
	}}
	eng, lff, st := newLaneTestHarness(t, gp, pools, testMonorepoLanes(), true)
	eng.WithGitBuilder(newStaticBatchBuilder(lff.fakeForge, ""))

	lff.addRepo("acme/mono", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	for n := 1; n <= 4; n++ {
		lff.addPR("acme/mono", forge.PullRequest{
			Number: n, HeadBranch: "f", HeadSHA: "h", MergeBase: "main-0", Mergeable: true, Labels: q,
		})
	}
	lff.prFiles[1] = []string{"backend/a.go"}
	lff.prFiles[2] = []string{"backend/b.go"}
	lff.prFiles[3] = []string{"frontend/a.tsx"}
	lff.prFiles[4] = []string{"frontend/b.tsx"}

	ctx := context.Background()
	if err := eng.ReconcileRepo(ctx, "acme", "mono"); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	batches, err := st.ListActiveBatchesByRepo(ctx, "acme/mono")
	if err != nil || len(batches) != 2 {
		t.Fatalf("expected 2 concurrent lane batches on main, got %+v err=%v", batches, err)
	}
	seenLanes := map[string]bool{batches[0].Lane: true, batches[1].Lane: true}
	if !seenLanes["backend"] || !seenLanes["frontend"] {
		t.Fatalf("expected backend and frontend batches, got %+v", seenLanes)
	}
}

func TestLanes_SharedBarrierWaitsUntilActiveLaneHeadsDrain(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = false
	gp.CancelSupersededMainCI = false

	pools := []domain.RunnerPool{{
		Name: "mono-pool", Enabled: true, MaxActive: 3, RepoPatterns: []string{"acme/*"},
	}}
	eng, lff, st := newLaneTestHarness(t, gp, pools, testMonorepoLanes(), true)

	lff.addRepo("acme/mono", "main-0")
	lff.protections["acme/mono"] = []forge.BranchProtection{{
		RuleName: "main", EnableStatusCheck: true, StatusCheckContexts: []string{"CI / test"},
	}}
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	lff.addPR("acme/mono", forge.PullRequest{Number: 1, HeadBranch: "be-1", HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})
	lff.addPR("acme/mono", forge.PullRequest{Number: 2, HeadBranch: "fe-1", HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q})
	lff.prFiles[1] = []string{"backend/a.go"}
	lff.prFiles[2] = []string{"frontend/a.tsx"}

	ctx := context.Background()
	if err := eng.ReconcileRepo(ctx, "acme", "mono"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}

	// Shared PR #3 touches both backend & frontend -> must wait until BOTH #1 and #2 finish.
	lff.addPR("acme/mono", forge.PullRequest{Number: 3, HeadBranch: "shared-3", HeadSHA: "h3", MergeBase: "main-0", Mergeable: true, Labels: q})
	lff.prFiles[3] = []string{"backend/api.go", "frontend/api.ts"}
	if err := eng.ReconcileRepo(ctx, "acme", "mono"); err != nil {
		t.Fatalf("reconcile 2: %v", err)
	}
	it3, _ := st.GetOpenQueueItem(ctx, "acme/mono", 3)
	if it3 == nil || it3.Lane != domain.LaneShared || it3.State != domain.StateQueued {
		t.Fatalf("expected shared PR #3 to wait in QUEUED while backend+frontend active, got %+v", it3)
	}

	// Complete PR #1 only; PR #2 is still active -> PR #3 MUST still wait!
	lff.setStatus("acme/mono", "h1", "CI / test", "success")
	if err := eng.ReconcileRepo(ctx, "acme", "mono"); err != nil {
		t.Fatalf("reconcile 3: %v", err)
	}
	it3, _ = st.GetOpenQueueItem(ctx, "acme/mono", 3)
	if it3 == nil || it3.State != domain.StateQueued {
		t.Fatalf("expected shared PR #3 to keep waiting while frontend PR #2 still active, got %+v", it3)
	}

	// Complete PR #2 (after base advanced, update runs then CI passes) -> PR #3 can now start!
	if err := eng.ReconcileRepo(ctx, "acme", "mono"); err != nil {
		t.Fatalf("reconcile 4: %v", err)
	}
	it2, _ := st.GetOpenQueueItem(ctx, "acme/mono", 2)
	if it2 != nil {
		lff.setStatus("acme/mono", it2.HeadSHA, "CI / test", "success")
	}
	if err := eng.ReconcileRepo(ctx, "acme", "mono"); err != nil {
		t.Fatalf("reconcile 5: %v", err)
	}
	it3, _ = st.GetOpenQueueItem(ctx, "acme/mono", 3)
	if it3 == nil || !it3.State.IsActive() {
		t.Fatalf("expected shared PR #3 to promote once all active lane heads drained, got %+v", it3)
	}
}

func TestLanes_ActiveSharedBarrierBlocksBackendAndFrontendStarts(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = false
	gp.CancelSupersededMainCI = false

	pools := []domain.RunnerPool{{
		Name: "mono-pool", Enabled: true, MaxActive: 3, RepoPatterns: []string{"acme/*"},
	}}
	eng, lff, st := newLaneTestHarness(t, gp, pools, testMonorepoLanes(), true)

	lff.addRepo("acme/mono", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	lff.addPR("acme/mono", forge.PullRequest{Number: 1, HeadBranch: "shared-1", HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})
	lff.prFiles[1] = []string{"Justfile"} // unmapped -> shared

	ctx := context.Background()
	if err := eng.ReconcileRepo(ctx, "acme", "mono"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	it1, _ := st.GetOpenQueueItem(ctx, "acme/mono", 1)
	if it1 == nil || it1.Lane != domain.LaneShared || !it1.State.IsActive() {
		t.Fatalf("expected PR #1 active in shared lane, got %+v", it1)
	}

	// Backend PR #2 and frontend PR #3 arrive while shared PR #1 is active -> BOTH MUST wait!
	lff.addPR("acme/mono", forge.PullRequest{Number: 2, HeadBranch: "be-2", HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q})
	lff.addPR("acme/mono", forge.PullRequest{Number: 3, HeadBranch: "fe-3", HeadSHA: "h3", MergeBase: "main-0", Mergeable: true, Labels: q})
	lff.prFiles[2] = []string{"backend/main.go"}
	lff.prFiles[3] = []string{"frontend/index.ts"}
	if err := eng.ReconcileRepo(ctx, "acme", "mono"); err != nil {
		t.Fatalf("reconcile 2: %v", err)
	}

	for _, n := range []int{2, 3} {
		it, _ := st.GetOpenQueueItem(ctx, "acme/mono", n)
		if it == nil || it.State != domain.StateQueued {
			t.Fatalf("expected PR #%d blocked in QUEUED while shared barrier is active, got %+v", n, it)
		}
	}
}

func TestLanes_EmptyLanesPreservesLegacySingleLaneBehavior(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = false
	gp.CancelSupersededMainCI = false

	pools := []domain.RunnerPool{{
		Name: "mono-pool", Enabled: true, MaxActive: 3, RepoPatterns: []string{"acme/*"},
	}}
	eng, lff, st := newLaneTestHarness(t, gp, pools, nil, true)

	lff.addRepo("acme/mono", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	lff.addPR("acme/mono", forge.PullRequest{Number: 1, HeadBranch: "be-1", HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})
	lff.addPR("acme/mono", forge.PullRequest{Number: 2, HeadBranch: "fe-2", HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q})
	lff.prFiles[1] = []string{"backend/main.go"}
	lff.prFiles[2] = []string{"frontend/app.tsx"}

	ctx := context.Background()
	if err := eng.ReconcileRepo(ctx, "acme", "mono"); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	if lff.fileListCalls != 0 {
		t.Fatalf("expected zero ListPullFiles calls when Lanes is empty, got %d", lff.fileListCalls)
	}
	it1, _ := st.GetOpenQueueItem(ctx, "acme/mono", 1)
	it2, _ := st.GetOpenQueueItem(ctx, "acme/mono", 2)
	if it1 == nil || it1.Lane != "" || !it1.State.IsActive() {
		t.Fatalf("expected PR #1 active with empty lane, got %+v", it1)
	}
	if it2 == nil || it2.Lane != "" || it2.State != domain.StateQueued {
		t.Fatalf("expected PR #2 queued under legacy single-lane mode, got %+v", it2)
	}
}

func TestLanes_FallbackToSharedWhenForgeLacksPullFilesInspector(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = false
	eng, lff, st := newLaneTestHarness(t, gp, nil, testMonorepoLanes(), false)

	lff.addRepo("acme/mono", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	lff.addPR("acme/mono", forge.PullRequest{Number: 1, HeadBranch: "f1", HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})

	if err := eng.ReconcileRepo(context.Background(), "acme", "mono"); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	it1, _ := st.GetOpenQueueItem(context.Background(), "acme/mono", 1)
	if it1 == nil || it1.Lane != domain.LaneShared {
		t.Fatalf("expected LaneShared fallback when forge lacks PullFilesInspector, got %+v", it1)
	}
}

func TestUsesVerifiedFastForward_ConsultsForgeCapabilities(t *testing.T) {
	gp := verifiedTestPolicy()
	eng, lff, _ := newLaneTestHarness(t, gp, nil, nil, true)
	eff := domain.EffectivePolicy{GlobalPolicy: gp}

	// Gitea capability -> verified FF enabled.
	giteaCaps := forge.DefaultCapabilities(forge.TypeGitea)
	lff.caps = &giteaCaps
	if !eng.usesVerifiedFastForward(eff) {
		t.Fatal("expected Gitea capability SupportsVerifiedFF=true")
	}

	// GitHub capability -> verified FF disabled even if forgeType string is gitea.
	ghCaps := forge.DefaultCapabilities(forge.TypeGitHub)
	lff.caps = &ghCaps
	if eng.usesVerifiedFastForward(eff) {
		t.Fatal("expected GitHub capability SupportsVerifiedFF=false")
	}

	// GitLab capability -> verified FF disabled.
	glCaps := forge.DefaultCapabilities(forge.TypeGitLab)
	lff.caps = &glCaps
	if eng.usesVerifiedFastForward(eff) {
		t.Fatal("expected GitLab capability SupportsVerifiedFF=false")
	}
}
