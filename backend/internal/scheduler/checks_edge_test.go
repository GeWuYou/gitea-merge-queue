package scheduler

import (
	"context"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

func TestEvaluateChecksIgnoresOptionalWorkflowsWhenRequiredContextsSet(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

	for _, mode := range []string{"branch_protection", "explicit"} {
		t.Run(mode, func(t *testing.T) {
			ff := newFakeForge()
			ff.addRepo("acme/app", "main-0")
			ff.protections["acme/app"] = []forge.BranchProtection{{
				RuleName:            "main",
				EnableStatusCheck:   true,
				StatusCheckContexts: []string{"CI / test"},
			}}
			ff.statuses["acme/app:sha-1"] = forge.CombinedStatus{
				State: "success",
				Statuses: []forge.CommitStatus{
					{Context: "CI / test", Status: "success", TargetURL: "https://forge.example/acme/app/actions/runs/10/jobs/101"},
					{Context: "Optional Docs / lint", Status: "failure", TargetURL: "https://forge.example/acme/app/actions/runs/20/jobs/201"},
				},
			}
			// Optional workflow docs.yml failed AND optional workflow bench.yml is still in_progress.
			ff.runs["acme/app"] = []forge.ActionRun{
				{ID: 10, RunNumber: 1, Path: ".gitea/workflows/ci.yml@refs/pull/1/merge", Event: "pull_request", HeadSHA: "sha-1", Status: "completed", Conclusion: "success", HTMLURL: "https://forge.example/acme/app/actions/runs/10"},
				{ID: 20, RunNumber: 2, Path: ".gitea/workflows/docs.yml@refs/pull/1/merge", Event: "pull_request", HeadSHA: "sha-1", Status: "completed", Conclusion: "failure", HTMLURL: "https://forge.example/acme/app/actions/runs/20"},
				{ID: 21, RunNumber: 3, Path: ".gitea/workflows/bench.yml@refs/pull/1/merge", Event: "pull_request", HeadSHA: "sha-1", Status: "in_progress", Conclusion: "", HTMLURL: "https://forge.example/acme/app/actions/runs/21"},
			}
			eff := domain.EffectivePolicy{GlobalPolicy: domain.DefaultGlobalPolicy()}
			eff.RequiredChecksMode = mode
			if mode == "explicit" {
				eff.ExplicitRequiredChecks = []string{"CI / test"}
			}

			eval, err := EvaluateChecks(ctx, ff, "acme", "app", "main", "sha-1", now.Add(-time.Minute), eff, now)
			if err != nil {
				t.Fatalf("EvaluateChecks: %v", err)
			}
			if eval.Outcome != ChecksPassed {
				t.Fatalf("optional failing/running workflows must not block required checks, got %s (%s)", eval.Outcome, eval.Summary)
			}
		})
	}
}

func TestEvaluateFallbackChecksReturnsMatchingStatusTargetURL(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	// Context "aaa" failed earlier (older entry), then succeeded (newest entry first).
	// Context "bbb" failed with its own URL.
	statuses := []forge.CommitStatus{
		{Context: "aaa", Status: "success", TargetURL: "https://forge.example/aaa-ok"},
		{Context: "aaa", Status: "failure", TargetURL: "https://forge.example/aaa-stale-fail"},
		{Context: "bbb", Status: "failure", TargetURL: "https://forge.example/bbb-real-fail"},
	}
	statusByCtx, _ := indexLatestCommitStatuses(statuses)
	eval := evaluateFallbackChecks(statusByCtx, nil, "sha-1", now.Add(-time.Minute), nil, domain.EffectivePolicy{GlobalPolicy: domain.DefaultGlobalPolicy()}, now)
	if eval.Outcome != ChecksFailed {
		t.Fatalf("expected ChecksFailed, got %s", eval.Outcome)
	}
	if eval.URL != "https://forge.example/bbb-real-fail" {
		t.Fatalf("expected matching st.TargetURL for failing context bbb, got %q", eval.URL)
	}
}

func TestFilterEarlyFailFastJobsMultiRequiredAndOptionalWorkflow(t *testing.T) {
	t.Run("single required context ignores optional workflow", func(t *testing.T) {
		optionalJobs := []forge.ActionJob{
			{ID: 1, Name: "docs-lint", Status: "completed", Conclusion: "failure"},
			{ID: 2, Name: "docs-build", Status: "in_progress"},
		}
		got := filterEarlyFailFastJobs(optionalJobs[:1], optionalJobs, []string{"CI / CI Result (pull_request)"})
		if len(got) != 0 {
			t.Fatalf("optional workflow must not trigger early fail-fast, got %+v", got)
		}
	})

	t.Run("multiple required contexts ignore optional jobs and trigger on required job", func(t *testing.T) {
		required := []string{"CI / backend-test (pull_request)", "CI / frontend-test (pull_request)"}
		allJobs := []forge.ActionJob{
			{ID: 1, Name: "optional-bench", Status: "completed", Conclusion: "failure"},
			{ID: 2, Name: "backend-test", Status: "in_progress"},
			{ID: 3, Name: "frontend-test", Status: "queued"},
		}
		if got := filterEarlyFailFastJobs(allJobs[:1], allJobs, required); len(got) != 0 {
			t.Fatalf("optional job must not trigger early fail-fast with >1 required contexts, got %+v", got)
		}
		allJobs[1].Status = "completed"
		allJobs[1].Conclusion = "failure"
		got := filterEarlyFailFastJobs(allJobs[:2], allJobs, required)
		if len(got) != 1 || got[0].Name != "backend-test" {
			t.Fatalf("expected only required failed job backend-test, got %+v", got)
		}
	})
}

type truncatedListForge struct {
	*fakeForge
	omitFromList map[int]bool
}

func (f *truncatedListForge) ListOpenPulls(ctx context.Context, owner, repo string) ([]forge.PullRequest, error) {
	all, err := f.fakeForge.ListOpenPulls(ctx, owner, repo)
	if err != nil {
		return nil, err
	}
	out := make([]forge.PullRequest, 0, len(all))
	for _, pr := range all {
		if f.omitFromList[pr.Number] {
			continue
		}
		out = append(out, pr)
	}
	return out, nil
}

func TestCleanupTrackedItemsKeepsOpenPRMissingFromTruncatedList(t *testing.T) {
	ctx := context.Background()
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	eng, ff, pm, st := newTestHarness(t, gp, nil)

	trunc := &truncatedListForge{fakeForge: ff, omitFromList: map[int]bool{7: true}}
	eng = NewEngine(st, trunc, pm, nil, eng.logger)
	ff.addRepo("acme/app", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("acme/app", forge.PullRequest{Number: 7, State: "open", Merged: false, HeadSHA: "h7", MergeBase: "main-0", Mergeable: true, Labels: q})
	now := eng.now()
	_, err := st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName: "acme/app", PRNumber: 7, BaseBranch: "main", HeadBranch: "f7", HeadSHA: "h7",
		State: domain.StateQueued, PriorityWeight: 50, EnqueuedAt: now, StateEnteredAt: now, UpdatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	ff.setStatus("acme/app", "h7", "CI", "pending")

	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	item, err := st.GetOpenQueueItem(ctx, "acme/app", 7)
	if err != nil || item == nil {
		t.Fatalf("open PR missing from truncated ListOpenPulls must NOT be removed as PR closed, got %+v (%v)", item, err)
	}
}
