package scheduler

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/gitops"
)

const testVerifiedRepo = "lab/game"
const testVerifiedCheck = "CI / Verify tree (pull_request)"

func setRequiredPullJob(f *fakeForge, pull int, sha string) {
	runURL := "https://gitea.example/lab/game/actions/runs/6"
	f.runs[testVerifiedRepo] = []forge.ActionRun{{
		ID: 6, RunNumber: 6, Event: "pull_request", Status: "completed", Conclusion: "success",
		HeadSHA: sha, HTMLURL: runURL, PullNumbers: []int{pull},
	}}
	f.statuses[testVerifiedRepo+":"+sha] = forge.CombinedStatus{Statuses: []forge.CommitStatus{{
		Context: testVerifiedCheck, Status: "success", TargetURL: "/lab/game/actions/runs/6/jobs/42",
	}}}
	f.runJobs = map[int64][]forge.ActionJob{6: {{ID: 42, Name: "Verify tree", Status: "completed", Conclusion: "success"}}}
}

func verifiedTestPolicy() domain.GlobalPolicy {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.MergeMethod = verifiedMergeMethod
	gp.BatchEnabled = false
	return gp
}

func protectVerifiedTestRepo(f *fakeForge) {
	f.addRepo(testVerifiedRepo, "base")
	f.protections[testVerifiedRepo] = []forge.BranchProtection{{
		RuleName: "main", EnableStatusCheck: true, BlockAdminMergeOverride: true,
		StatusCheckContexts: []string{testVerifiedCheck},
	}}
}

func TestVerifiedHeadReusesExactActionsJobAndRecoversAcceptedWrite(t *testing.T) {
	ctx := context.Background()
	eng, ff, pm, st := newTestHarness(t, verifiedTestPolicy(), nil)
	builder := &fakeGitBuilder{firstParent: true}
	eng.WithGitBuilder(builder)
	protectVerifiedTestRepo(ff)
	ff.addPR(testVerifiedRepo, forge.PullRequest{
		Number: 1, HeadBranch: "ready", HeadSHA: "ready-sha", MergeBase: "base", Mergeable: true,
		Labels: []forge.Label{{ID: 1, Name: "merge-queue"}},
	})
	setRequiredPullJob(ff, 1, "ready-sha")
	ff.runs[testVerifiedRepo][0].PullNumbers = []int{20}
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatal(err)
	}
	if len(ff.mergeCalls) != 0 {
		t.Fatal("a run of another PR with the same SHA must not authorize a merge")
	}
	ff.runs[testVerifiedRepo][0].PullNumbers = []int{1}
	ff.mergeReplyError = domain.ErrMergeOutcomeUnknown
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatal(err)
	}
	it, err := st.GetOpenQueueItem(ctx, testVerifiedRepo, 1)
	if err != nil || it == nil || it.State != domain.StateMerging || it.MergeAttemptMethod != verifiedMergeMethod {
		t.Fatalf("uncertain response should retain a merging item, got %+v (%v)", it, err)
	}
	eng = NewEngine(st, ff, pm, nil, eng.logger).WithGitBuilder(builder)
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatal(err)
	}
	it, err = st.GetOpenQueueItem(ctx, testVerifiedRepo, 1)
	if err != nil || it != nil || len(ff.mergeCalls) != 1 || len(ff.updateCalls) != 0 || len(builder.calls) != 0 {
		t.Fatalf("expected readback-only recovery without update or candidate: item=%+v err=%v merges=%v updates=%v builds=%v",
			it, err, ff.mergeCalls, ff.updateCalls, builder.calls)
	}
	if got := ff.branches[testVerifiedRepo+":main"]; got != "ready-sha" {
		t.Fatalf("main should contain the exact verified SHA, got %s", got)
	}
}

func TestVerifiedSingleCandidateCancelsOnlyObsoleteRuns(t *testing.T) {
	ctx := context.Background()
	eng, ff, _, st := newTestHarness(t, verifiedTestPolicy(), nil)
	protectVerifiedTestRepo(ff)
	ff.addPR(testVerifiedRepo, forge.PullRequest{
		Number: 1, HeadBranch: "behind", HeadSHA: "behind-sha", MergeBase: "old-base",
		Labels: []forge.Label{{ID: 1, Name: "merge-queue"}},
	})
	builder := &fakeGitBuilder{fn: func(_ context.Context, req gitops.BuildBatchRequest) (gitops.BuildBatchResult, error) {
		sha := req.BatchBranch + "-sha"
		ff.branches[testVerifiedRepo+":"+req.BatchBranch] = sha
		return gitops.BuildBatchResult{BatchHeadSHA: sha, Included: []gitops.BuiltMember{{PRNumber: 1, HeadSHA: req.Items[0].HeadSHA, CommitSHA: sha}}}, nil
	}}
	eng.WithGitBuilder(builder)
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatal(err)
	}
	batches, err := st.ListActiveBatchesByRepo(ctx, testVerifiedRepo)
	if err != nil || len(batches) != 1 || len(builder.calls) != 1 || !builder.calls[0].SingleCandidate ||
		builder.calls[0].CommitStyle != "merge" || len(ff.updateCalls) != 0 {
		t.Fatalf("expected immediate single candidate on unmodified source branch; batches=%+v builds=%+v updates=%+v err=%v",
			batches, builder.calls, ff.updateCalls, err)
	}
	batch := batches[0]
	ff.runs[testVerifiedRepo] = []forge.ActionRun{
		{ID: 8, Path: "ci.yml@refs/pull/901/head", Event: "pull_request", Status: "in_progress", HeadSHA: batch.BatchHeadSHA},
		{ID: 9, PullNumbers: []int{1}, Event: "pull_request", Status: "queued", HeadSHA: batch.BatchHeadSHA},
		{ID: 10, PullNumbers: []int{batch.BatchPRNumber}, Event: "push", Status: "queued", HeadSHA: batch.BatchHeadSHA},
		{ID: 11, PullNumbers: []int{batch.BatchPRNumber}, Event: "pull_request", Status: "queued", HeadSHA: "different-sha"},
		{ID: 12, Path: "ci.yml@refs/pull/1/head", PullNumbers: []int{1, batch.BatchPRNumber}, Event: "pull_request", Status: "queued", HeadSHA: batch.BatchHeadSHA},
	}
	ff.pulls[testVerifiedRepo+"#1"].HeadSHA = "new-sha"
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ff.cancelledIDs, []int64{8}) {
		t.Fatalf("cancelled %v; only old candidate's own run should be cancelled", ff.cancelledIDs)
	}
	batches, err = st.ListActiveBatchesByRepo(ctx, testVerifiedRepo)
	if err != nil || len(batches) != 1 || batches[0].BatchPRNumber == batch.BatchPRNumber || len(ff.mergeCalls) != 0 {
		t.Fatalf("expected a rebuilt candidate without a merge, got %+v (%v)", batches, err)
	}
}

func TestPendingVerifiedAttemptSurvivesMethodAndHeadChange(t *testing.T) {
	ctx := context.Background()
	eng, ff, pm, st := newTestHarness(t, verifiedTestPolicy(), nil)
	protectVerifiedTestRepo(ff)
	ff.addPR(testVerifiedRepo, forge.PullRequest{
		Number: 1, HeadBranch: "ready", HeadSHA: "revised", MergeBase: "base",
		Labels: []forge.Label{{ID: 1, Name: "merge-queue"}},
	})
	_, err := st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName: testVerifiedRepo, PRNumber: 1, BaseBranch: "main", BaseSHA: "base",
		State: domain.StateMerging, HeadSHA: "older", MergeAttemptMethod: verifiedMergeMethod,
		LastError: "transport failure",
	})
	if err != nil {
		t.Fatal(err)
	}
	eng = NewEngine(st, ff, pm, nil, eng.logger)
	eng.stepMerging(ctx, "lab", "game", ff.repos[testVerifiedRepo],
		domain.EffectivePolicy{GlobalPolicy: domain.GlobalPolicy{MergeMethod: "squash"}},
		mustOpenVerifiedItem(ctx, t, eng), *ff.pulls[testVerifiedRepo+"#1"], forge.Branch{Name: "main", CommitID: "base"})
	it := mustOpenVerifiedItem(ctx, t, eng)
	if it.State != domain.StateMerging || it.MergeAttemptMethod != verifiedMergeMethod || it.HeadSHA != "older" || len(ff.mergeCalls) != 0 {
		t.Fatalf("policy/head change must not consume previous intent, got %+v, calls=%v", it, ff.mergeCalls)
	}
}

func mustOpenVerifiedItem(ctx context.Context, t *testing.T, eng *Engine) domain.QueueItem {
	t.Helper()
	item, err := eng.store.GetOpenQueueItem(ctx, testVerifiedRepo, 1)
	if err != nil || item == nil {
		t.Fatalf("missing queue item: %+v (%v)", item, err)
	}
	return *item
}

func TestVerifiedCandidateRechecksMemberAfterActions(t *testing.T) {
	ctx := context.Background()
	eng, ff, _, st := newTestHarness(t, verifiedTestPolicy(), nil)
	protectVerifiedTestRepo(ff)
	ff.addPR(testVerifiedRepo, forge.PullRequest{
		Number: 1, HeadBranch: "behind", HeadSHA: "behind-sha", MergeBase: "old-base",
		Labels: []forge.Label{{ID: 1, Name: "merge-queue"}},
	})
	eng.WithGitBuilder(&fakeGitBuilder{fn: func(_ context.Context, req gitops.BuildBatchRequest) (gitops.BuildBatchResult, error) {
		sha := req.BatchBranch + "-sha"
		ff.branches[testVerifiedRepo+":"+req.BatchBranch] = sha
		return gitops.BuildBatchResult{BatchHeadSHA: sha, Included: []gitops.BuiltMember{{PRNumber: 1, HeadSHA: req.Items[0].HeadSHA, CommitSHA: sha}}}, nil
	}})
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatal(err)
	}
	batches, err := st.ListActiveBatchesByRepo(ctx, testVerifiedRepo)
	if err != nil || len(batches) != 1 {
		t.Fatalf("expected candidate, got %+v (%v)", batches, err)
	}
	batch := batches[0]
	setRequiredPullJob(ff, batch.BatchPRNumber, batch.BatchHeadSHA)
	ff.onReadRunJobs = func() {
		ff.pulls[testVerifiedRepo+"#1"].HeadSHA = "revised-during-ci-read"
	}
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatal(err)
	}
	if len(ff.mergeCalls) != 0 || !slices.Contains(ff.closedPulls, batch.BatchPRNumber) {
		t.Fatalf("obsolete candidate should close without merging, closes=%v merges=%v", ff.closedPulls, ff.mergeCalls)
	}
}

func TestPendingBatchSurvivesMemberDriftAndRejectsManualEject(t *testing.T) {
	ctx := context.Background()
	eng, ff, _, st := newTestHarness(t, verifiedTestPolicy(), nil)
	protectVerifiedTestRepo(ff)
	ff.addPR(testVerifiedRepo, forge.PullRequest{
		Number: 1, HeadBranch: "behind", HeadSHA: "new-head",
		Labels: []forge.Label{{ID: 1, Name: "merge-queue"}},
	})
	ff.addPR(testVerifiedRepo, forge.PullRequest{
		Number: 901, HeadBranch: "mq-batch-1", HeadSHA: "candidate-sha",
	})
	batch, err := st.CreateBatch(ctx, domain.QueueBatch{
		RepoFullName: testVerifiedRepo, BaseBranch: "main", BaseSHA: "base",
		State: domain.BatchMerging, BatchBranch: "mq-batch-1", BatchPRNumber: 901,
		BatchHeadSHA: "candidate-sha", MemberPRs: []int{1}, LastError: "transport failure",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName: testVerifiedRepo, PRNumber: 1, BaseBranch: "main", BaseSHA: "base",
		State: domain.StateMerging, HeadSHA: "old-head", BatchID: batch.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatal(err)
	}
	if err := eng.ManualEject(ctx, "lab", "game", 1, "operator request"); !errors.Is(err, domain.ErrVersionConflict) {
		t.Fatalf("manual eject must preserve an unresolved candidate, got %v", err)
	}
	active, err := st.ListActiveBatchesByRepo(ctx, testVerifiedRepo)
	item := mustOpenVerifiedItem(ctx, t, eng)
	if err != nil || len(active) != 1 || active[0].State != domain.BatchMerging ||
		item.HeadSHA != "old-head" || item.BatchID != batch.ID ||
		len(ff.closedPulls) != 0 || len(ff.mergeCalls) != 0 {
		t.Fatalf("pending submitted candidate must remain intact: active=%+v member=%+v", active, item)
	}
}

func TestDryRunDoesNotDismissPendingSerialMerge(t *testing.T) {
	ctx := context.Background()
	gp := verifiedTestPolicy()
	gp.DryRun = true
	eng, ff, _, st := newTestHarness(t, gp, nil)
	protectVerifiedTestRepo(ff)
	ff.addPR(testVerifiedRepo, forge.PullRequest{
		Number: 1, HeadBranch: "ready", HeadSHA: "same-head",
		Labels: []forge.Label{{ID: 1, Name: "merge-queue"}},
	})
	_, err := st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName: testVerifiedRepo, PRNumber: 1, BaseBranch: "main", BaseSHA: "base",
		State: domain.StateMerging, HeadSHA: "same-head", MergeAttemptMethod: verifiedMergeMethod,
		LastError: "transport failure",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatal(err)
	}
	item := mustOpenVerifiedItem(ctx, t, eng)
	if item.State != domain.StateMerging || item.MergeAttemptMethod != verifiedMergeMethod || len(ff.mergeCalls) != 0 {
		t.Fatalf("enabling dry run must keep the previous merge intent, got %+v", item)
	}
}

func TestForgejoSupportsVerifiedFastForwardAndUnknownFallsBack(t *testing.T) {
	ctx := context.Background()

	t.Run("forgejo uses verified fast-forward", func(t *testing.T) {
		eng, ff, _, st := newTestHarness(t, verifiedTestPolicy(), nil)
		eng.WithForgeType(forge.TypeForgejo)
		eng.WithGitBuilder(&fakeGitBuilder{firstParent: true})
		protectVerifiedTestRepo(ff)
		ff.addPR(testVerifiedRepo, forge.PullRequest{
			Number: 1, HeadBranch: "ready", HeadSHA: "ready-sha", MergeBase: "base", Mergeable: true,
			Labels: []forge.Label{{ID: 1, Name: "merge-queue"}},
		})
		// A bare commit status without a verified Actions job must NOT merge under Forgejo verified FF.
		ff.setStatus(testVerifiedRepo, "ready-sha", testVerifiedCheck, "success")
		if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
			t.Fatal(err)
		}
		if len(ff.mergeCalls) != 0 {
			t.Fatalf("expected Forgejo verified fast-forward to require matching Actions job, got merges=%v", ff.mergeCalls)
		}
		// With a verified Actions job, Forgejo merges cleanly.
		setRequiredPullJob(ff, 1, "ready-sha")
		if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
			t.Fatal(err)
		}
		if len(ff.mergeCalls) != 1 || ff.branches[testVerifiedRepo+":main"] != "ready-sha" {
			t.Fatalf("expected Forgejo verified fast-forward merge, got merges=%v main=%s", ff.mergeCalls, ff.branches[testVerifiedRepo+":main"])
		}
		if open, _ := st.GetOpenQueueItem(ctx, testVerifiedRepo, 1); open != nil {
			t.Fatalf("expected merged PR #1 closed in queue, got %+v", open)
		}
	})

	t.Run("unsupported forge type falls back to legacy fast-forward", func(t *testing.T) {
		eng, ff, _, _ := newTestHarness(t, verifiedTestPolicy(), nil)
		eng.WithForgeType("custom-forge")
		protectVerifiedTestRepo(ff)
		ff.addPR(testVerifiedRepo, forge.PullRequest{
			Number: 1, HeadBranch: "ready", HeadSHA: "ready-sha", MergeBase: "base", Mergeable: true,
			Labels: []forge.Label{{ID: 1, Name: "merge-queue"}},
		})
		ff.setStatus(testVerifiedRepo, "ready-sha", testVerifiedCheck, "success")
		if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
			t.Fatal(err)
		}
		if len(ff.mergeCalls) != 1 || ff.branches[testVerifiedRepo+":main"] != "ready-sha" {
			t.Fatalf("unsupported forge type should retain legacy fast-forward path")
		}
	})
}

func TestVerifiedHeadMisconfigurationEjectsAndReleasesPoolSlot(t *testing.T) {
	cases := []struct {
		name      string
		setupRepo func(ff *fakeForge)
		behind    bool
		wantErr   string
	}{
		{
			name: "missing block_admin_merge_override ejects and releases slot",
			setupRepo: func(ff *fakeForge) {
				ff.addRepo(testVerifiedRepo, "base")
				ff.protections[testVerifiedRepo] = []forge.BranchProtection{{
					RuleName: "main", EnableStatusCheck: true, BlockAdminMergeOverride: false,
					StatusCheckContexts: []string{testVerifiedCheck},
				}}
			},
			wantErr: "administrator override blocked",
		},
		{
			name: "behind-base PR without autodetect_manual_merge ejects and releases slot",
			setupRepo: func(ff *fakeForge) {
				protectVerifiedTestRepo(ff)
				r := ff.repos[testVerifiedRepo]
				r.AutodetectManualMerge = false
				ff.repos[testVerifiedRepo] = r
			},
			behind:  true,
			wantErr: "autodetect_manual_merge",
		},
		{
			name: "behind-base PR with required approvals ejects and releases slot",
			setupRepo: func(ff *fakeForge) {
				protectVerifiedTestRepo(ff)
				ff.protections[testVerifiedRepo][0].RequiredApprovals = 1
			},
			behind:  true,
			wantErr: "approval",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			eng, ff, _, st := newTestHarness(t, verifiedTestPolicy(), []domain.RunnerPool{
				{Name: "shared", Enabled: true, MaxActive: 1, RepoPatterns: []string{"lab/*"}},
			})
			eng.WithGitBuilder(&fakeGitBuilder{firstParent: !tc.behind})
			tc.setupRepo(ff)
			mergeBase := "base"
			if tc.behind {
				mergeBase = "old-base"
			}
			ff.addPR(testVerifiedRepo, forge.PullRequest{
				Number: 1, HeadBranch: "feat-1", HeadSHA: "h1", MergeBase: mergeBase, Mergeable: true,
				Labels: []forge.Label{{ID: 1, Name: "merge-queue"}},
			})

			if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
				t.Fatalf("reconcile: %v", err)
			}
			if open, _ := st.GetOpenQueueItem(ctx, testVerifiedRepo, 1); open != nil {
				t.Fatalf("expected misconfigured PR #1 ejected out of StateCheckingHead, got %+v", open)
			}
			// Sibling repo in the same MaxActive=1 pool must NOT be starved!
			ff.addRepo("lab/sibling", "base")
			ff.protections["lab/sibling"] = []forge.BranchProtection{{
				RuleName: "main", EnableStatusCheck: true, BlockAdminMergeOverride: true,
				StatusCheckContexts: []string{testVerifiedCheck},
			}}
			ff.addPR("lab/sibling", forge.PullRequest{
				Number: 2, HeadBranch: "feat-2", HeadSHA: "h2", MergeBase: "base", Mergeable: true,
				Labels: []forge.Label{{ID: 1, Name: "merge-queue"}},
			})
			if err := eng.ReconcileRepo(ctx, "lab", "sibling"); err != nil {
				t.Fatalf("reconcile sibling: %v", err)
			}
			sibItem, _ := st.GetOpenQueueItem(ctx, "lab/sibling", 2)
			if sibItem == nil || !sibItem.State.IsActive() {
				t.Fatalf("expected sibling repo to acquire released runner pool slot, got %+v", sibItem)
			}
		})
	}
}

func TestVerifiedSingleCandidateHonorsDeleteBranchAfterMerge(t *testing.T) {
	tests := []struct {
		name        string
		policyValue string
		wantDeleted bool
	}{
		{
			name:        "delete_branch_after_merge true deletes same-repo member branch after autodetect",
			policyValue: "true",
			wantDeleted: true,
		},
		{
			name:        "delete_branch_after_merge false preserves member branch",
			policyValue: "false",
			wantDeleted: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runVerifiedSingleCandidateDeleteBranchCase(t, tc.policyValue, tc.wantDeleted)
		})
	}
}

func runVerifiedSingleCandidateDeleteBranchCase(t *testing.T, policyValue string, wantDeleted bool) {
	t.Helper()
	ctx := context.Background()
	gp := verifiedTestPolicy()
	gp.DeleteBranchAfterMerge = policyValue
	eng, ff, _, st := newTestHarness(t, gp, nil)
	protectVerifiedTestRepo(ff)
	ff.addPR(testVerifiedRepo, forge.PullRequest{
		Number:           1,
		HeadBranch:       "behind",
		HeadRepoFullName: testVerifiedRepo,
		BaseRepoFullName: testVerifiedRepo,
		HeadSHA:          "behind-sha",
		MergeBase:        "old-base",
		Labels:           []forge.Label{{ID: 1, Name: "merge-queue"}},
	})
	ff.branches[testVerifiedRepo+":behind"] = "behind-sha"
	eng.WithGitBuilder(&fakeGitBuilder{fn: func(_ context.Context, req gitops.BuildBatchRequest) (gitops.BuildBatchResult, error) {
		sha := req.BatchBranch + "-sha"
		ff.branches[testVerifiedRepo+":"+req.BatchBranch] = sha
		return gitops.BuildBatchResult{
			BatchHeadSHA: sha,
			Included:     []gitops.BuiltMember{{PRNumber: 1, HeadSHA: req.Items[0].HeadSHA, CommitSHA: sha}},
		}, nil
	}})

	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("reconcile 1 (build candidate): %v", err)
	}
	batches, err := st.ListActiveBatchesByRepo(ctx, testVerifiedRepo)
	if err != nil || len(batches) != 1 {
		t.Fatalf("expected 1 active single-PR candidate, got %+v (%v)", batches, err)
	}
	batch := batches[0]
	setRequiredPullJob(ff, batch.BatchPRNumber, batch.BatchHeadSHA)

	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("reconcile 2 (merge candidate, pending autodetect): %v", err)
	}
	if slices.Contains(ff.deletedBranches, "behind") {
		t.Fatalf("must not delete member branch before forge confirms merge; deleted=%v", ff.deletedBranches)
	}
	active, err := st.ListActiveBatchesByRepo(ctx, testVerifiedRepo)
	if err != nil || len(active) != 1 || active[0].State != domain.BatchMerging {
		t.Fatalf("expected candidate awaiting member autodetect in MERGING state, got %+v (%v)", active, err)
	}

	ff.pulls[testVerifiedRepo+"#1"].Merged = true
	ff.pulls[testVerifiedRepo+"#1"].State = "closed"

	if err := eng.ReconcileRepo(ctx, "lab", "game"); err != nil {
		t.Fatalf("reconcile 3 (finalize after autodetect): %v", err)
	}
	if active, err = st.ListActiveBatchesByRepo(ctx, testVerifiedRepo); err != nil || len(active) != 0 {
		t.Fatalf("expected candidate finalized with no active batches, got %+v (%v)", active, err)
	}
	if !slices.Contains(ff.deletedBranches, batch.BatchBranch) {
		t.Fatalf("expected ephemeral candidate branch %q deleted, got %v", batch.BatchBranch, ff.deletedBranches)
	}
	if gotDeleted := slices.Contains(ff.deletedBranches, "behind"); gotDeleted != wantDeleted {
		t.Fatalf("member branch deleted=%v, want %v (deletedBranches=%v)", gotDeleted, wantDeleted, ff.deletedBranches)
	}
}
