package scheduler

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
)

type hygieneFakeForge struct {
	*fakeForge
	statusErr error
	runsErr   error
}

func (f *hygieneFakeForge) GetCombinedStatus(ctx context.Context, owner, repo, sha string) (forge.CombinedStatus, error) {
	if f.statusErr != nil {
		return forge.CombinedStatus{}, f.statusErr
	}
	return f.fakeForge.GetCombinedStatus(ctx, owner, repo, sha)
}

func (f *hygieneFakeForge) ListActionRuns(ctx context.Context, owner, repo string, limit int) ([]forge.ActionRun, error) {
	if f.runsErr != nil {
		return nil, f.runsErr
	}
	return f.fakeForge.ListActionRuns(ctx, owner, repo, limit)
}

func newHygieneTestEnv(t *testing.T, mutate func(*domain.GlobalPolicy)) (*Engine, *sqlite.Store, *hygieneFakeForge) {
	t.Helper()
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "hygiene.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = true // observe enrollment/priority without auto-merging
	gp.EnrollmentMode = "auto_ready"
	if mutate != nil {
		mutate(&gp)
	}
	if err := st.SeedGlobalPolicy(ctx, gp); err != nil {
		t.Fatalf("seed global policy: %v", err)
	}
	ff := &hygieneFakeForge{fakeForge: newFakeForge()}
	ff.addRepo("acme/app", "base-sha")
	pm, err := policy.NewManager(ctx, st, ff, nil)
	if err != nil {
		t.Fatalf("new policy manager: %v", err)
	}
	eng := NewEngine(st, ff, pm, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	now := time.Date(2026, 12, 22, 18, 0, 0, 0, time.UTC)
	eng.now = func() time.Time { return now }
	return eng, st, ff
}

func TestAutoReadySkipFailedCI_StatesAndRecovery(t *testing.T) {
	ctx := context.Background()
	eng, st, ff := newHygieneTestEnv(t, func(gp *domain.GlobalPolicy) {
		gp.AutoReadySkipFailedCI = true
	})

	// PR 1: failed combined commit status -> skipped.
	ff.addPR("acme/app", forge.PullRequest{Number: 1, State: "open", Title: "Broken status", Author: "alice", BaseBranch: "main", HeadBranch: "pr-1", HeadSHA: "sha-fail-status", Mergeable: true})
	ff.setStatus("acme/app", "sha-fail-status", "ci/test", "failure")

	// PR 2: completed failed Actions run -> skipped.
	ff.addPR("acme/app", forge.PullRequest{Number: 2, State: "open", Title: "Broken actions", Author: "alice", BaseBranch: "main", HeadBranch: "pr-2", HeadSHA: "sha-fail-run", Mergeable: true})
	ff.runs["acme/app"] = append(ff.runs["acme/app"], forge.ActionRun{ID: 10, RunNumber: 1, Path: ".gitea/workflows/ci.yml", Event: "pull_request", Status: "completed", Conclusion: "failure", HeadSHA: "sha-fail-run"})

	// PR 3: failed Actions run superseded by newer in-progress run -> NOT skipped!
	ff.addPR("acme/app", forge.PullRequest{Number: 3, State: "open", Title: "Rerunning", Author: "alice", BaseBranch: "main", HeadBranch: "pr-3", HeadSHA: "sha-rerun", Mergeable: true})
	ff.runs["acme/app"] = append(ff.runs["acme/app"],
		forge.ActionRun{ID: 11, RunNumber: 1, Path: ".gitea/workflows/ci.yml", Event: "pull_request", Status: "completed", Conclusion: "failure", HeadSHA: "sha-rerun"},
		forge.ActionRun{ID: 12, RunNumber: 2, Path: ".gitea/workflows/ci.yml", Event: "pull_request", Status: "in_progress", Conclusion: "", HeadSHA: "sha-rerun"},
	)

	// PR 4: pending commit status -> NOT skipped!
	ff.addPR("acme/app", forge.PullRequest{Number: 4, State: "open", Title: "Pending CI", Author: "alice", BaseBranch: "main", HeadBranch: "pr-4", HeadSHA: "sha-pending", Mergeable: true})
	ff.setStatus("acme/app", "sha-pending", "ci/test", "pending")

	// PR 5: passing commit status -> NOT skipped!
	ff.addPR("acme/app", forge.PullRequest{Number: 5, State: "open", Title: "Green CI", Author: "alice", BaseBranch: "main", HeadBranch: "pr-5", HeadSHA: "sha-green", Mergeable: true})
	ff.setStatus("acme/app", "sha-green", "ci/test", "success")

	// PR 6: absent CI -> NOT skipped!
	ff.addPR("acme/app", forge.PullRequest{Number: 6, State: "open", Title: "No CI yet", Author: "alice", BaseBranch: "main", HeadBranch: "pr-6", HeadSHA: "sha-absent", Mergeable: true})

	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	items, err := st.ListOpenQueueItemsByRepo(ctx, "acme/app")
	if err != nil {
		t.Fatalf("list open items: %v", err)
	}
	got := make(map[int]bool, len(items))
	for _, it := range items {
		got[it.PRNumber] = true
	}
	if got[1] || got[2] {
		t.Fatalf("expected PR #1 and #2 with failed head CI to be skipped, got queued=%v", got)
	}
	for _, wantPR := range []int{3, 4, 5, 6} {
		if !got[wantPR] {
			t.Fatalf("expected PR #%d to be enrolled, got queued=%v", wantPR, got)
		}
	}

	// New commit recovery on PR #1: pushing a fresh SHA with absent/pending CI enrolls it.
	ff.mu.Lock()
	ff.pulls["acme/app#1"].HeadSHA = "sha-fixed-commit"
	ff.mu.Unlock()

	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile after new commit: %v", err)
	}
	if it, _ := st.GetOpenQueueItem(ctx, "acme/app", 1); it == nil {
		t.Fatalf("expected PR #1 to enroll after pushing new commit")
	}

	// ManualRetry bypasses auto_ready_skip_failed_ci on PR #2 even though head CI is still failed.
	if err := eng.ManualRetry(ctx, "acme", "app", 2); err != nil {
		t.Fatalf("ManualRetry: %v", err)
	}
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile after ManualRetry: %v", err)
	}
	if it, _ := st.GetOpenQueueItem(ctx, "acme/app", 2); it == nil {
		t.Fatalf("expected PR #2 to enroll after explicit ManualRetry")
	}
}

func TestAutoReadySkipFailedCI_TransientForgeErrorFailsOpen(t *testing.T) {
	ctx := context.Background()
	eng, st, ff := newHygieneTestEnv(t, func(gp *domain.GlobalPolicy) {
		gp.AutoReadySkipFailedCI = true
	})
	ff.statusErr = errors.New("temporary 503")
	ff.runsErr = errors.New("temporary 503")
	ff.addPR("acme/app", forge.PullRequest{Number: 9, State: "open", Title: "Transient error PR", Author: "alice", BaseBranch: "main", HeadBranch: "pr-9", HeadSHA: "sha-9", Mergeable: true})

	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile should not crash on transient CI lookup error: %v", err)
	}
	if it, _ := st.GetOpenQueueItem(ctx, "acme/app", 9); it == nil {
		t.Fatalf("expected transient CI lookup error to fail open and enroll PR #9")
	}
}

func TestAuthorPriorityWeightsAndBotDefaultDeprioritization(t *testing.T) {
	ctx := context.Background()
	eng, st, ff := newHygieneTestEnv(t, func(gp *domain.GlobalPolicy) {
		gp.BotAuthors = []string{"renovate[bot]", "dependabot[bot]"}
		gp.AuthorPriorityWeights = map[string]int{
			"Release-Bot":   10,
			"renovate[bot]": 95,
		}
	})

	ff.addPR("acme/app", forge.PullRequest{Number: 1, State: "open", Title: "Dependabot bump", Author: "Dependabot[bot]", BaseBranch: "main", HeadBranch: "dep", HeadSHA: "s1", Mergeable: true})
	ff.addPR("acme/app", forge.PullRequest{Number: 2, State: "open", Title: "Renovate bump", Author: "RENOVATE[bot]", BaseBranch: "main", HeadBranch: "ren", HeadSHA: "s2", Mergeable: true})
	ff.addPR("acme/app", forge.PullRequest{Number: 3, State: "open", Title: "Human feature", Author: "alice", BaseBranch: "main", HeadBranch: "feat", HeadSHA: "s3", Mergeable: true})
	ff.addPR("acme/app", forge.PullRequest{Number: 4, State: "open", Title: "Release PR", Author: "release-bot", BaseBranch: "main", HeadBranch: "rel", HeadSHA: "s4", Mergeable: true})

	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	wantWeights := map[int]int{
		1: domain.DefaultBotPriorityWeight, // 90
		2: 95,                              // author_priority_weights overrides bot default
		3: domain.DefaultPriorityWeight,    // 50
		4: 10,                              // author_priority_weights case-insensitive
	}
	for prNum, want := range wantWeights {
		it, err := st.GetOpenQueueItem(ctx, "acme/app", prNum)
		if err != nil || it == nil {
			t.Fatalf("missing queue item for PR #%d: err=%v", prNum, err)
		}
		if it.PriorityWeight != want {
			t.Fatalf("PR #%d priority=%d, want %d (label=%q)", prNum, it.PriorityWeight, want, it.PriorityLabel)
		}
	}
}

func TestBotBatchIsolation(t *testing.T) {
	baseTime := time.Date(2026, 12, 22, 18, 0, 0, 0, time.UTC)
	gp := domain.DefaultGlobalPolicy()
	gp.BotAuthors = []string{"renovate[bot]", "dependabot[bot]"}
	eff := domain.EffectivePolicy{GlobalPolicy: gp}

	makeItem := func(pr int, author string, weight int, offsetSec int) domain.QueueItem {
		return domain.QueueItem{
			RepoFullName:   "acme/app",
			PRNumber:       pr,
			BaseBranch:     "main",
			State:          domain.StateQueued,
			Author:         author,
			PriorityWeight: weight,
			EnqueuedAt:     baseTime.Add(time.Duration(offsetSec) * time.Second),
		}
	}

	t.Run("human lead PR excludes bot PRs from batch", func(t *testing.T) {
		items := []domain.QueueItem{
			makeItem(1, "alice", 50, 0),
			makeItem(2, "renovate[bot]", 90, 1),
			makeItem(3, "bob", 50, 2),
			makeItem(4, "Dependabot[bot]", 90, 3),
		}
		base, cands := selectBatchCandidatesByBase(eff, items, nil)
		if base != "main" || len(cands) != 2 || cands[0].PRNumber != 1 || cands[1].PRNumber != 3 {
			t.Fatalf("expected human-only batch [1, 3], got base=%q cands=%+v", base, cands)
		}
	})

	t.Run("single human PR is not batched with trailing bot PRs", func(t *testing.T) {
		items := []domain.QueueItem{
			makeItem(1, "alice", 50, 0),
			makeItem(2, "renovate[bot]", 90, 1),
			makeItem(3, "dependabot[bot]", 90, 2),
		}
		_, cands := selectBatchCandidatesByBase(eff, items, nil)
		if len(cands) != 1 || cands[0].PRNumber != 1 {
			t.Fatalf("expected isolated single human PR [1], got %+v", cands)
		}
	})

	t.Run("bot lead PR batches with other bots without mixing in human PRs", func(t *testing.T) {
		items := []domain.QueueItem{
			makeItem(10, "renovate[bot]", 10, 0), // high-priority non-urgent bot at head
			makeItem(11, "alice", 50, 1),
			makeItem(12, "dependabot[bot]", 90, 2),
		}
		_, cands := selectBatchCandidatesByBase(eff, items, nil)
		if len(cands) != 2 || cands[0].PRNumber != 10 || cands[1].PRNumber != 12 {
			t.Fatalf("expected bot-only batch [10, 12], got %+v", cands)
		}
	})

	t.Run("speculative train candidate selection also isolates human vs bot", func(t *testing.T) {
		eng := &Engine{train: newTrainState()}
		queued := []domain.QueueItem{
			makeItem(1, "alice", 50, 0),
			makeItem(2, "renovate[bot]", 90, 1),
			makeItem(3, "bob", 50, 2),
		}
		eligible := eng.selectEligibleTrainCandidates(eff, "acme/app", "main", "parent-sha", queued, 3)
		if len(eligible) != 2 || eligible[0].PRNumber != 1 || eligible[1].PRNumber != 3 {
			t.Fatalf("expected train candidates [1, 3], got %+v", eligible)
		}
	})
}
