package scheduler

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/store"
)

func TestSimulatePolicy_ReadOnlyEligibilityCyclesFreezeAndBatchPreview(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.EnrollmentMode = "label"
	gp.BatchEnabled = true
	gp.BatchMaxSize = 2

	eng, ff, _, st := newTestHarness(t, gp, nil)
	now := time.Date(2026, 12, 26, 15, 0, 0, 0, time.UTC)
	eng.now = func() time.Time { return now }
	rf := &reviewTestForge{
		fakeForge: ff,
		reviews: map[string][]forge.PullReview{
			"acme/app#1": {{ID: 1, User: "rev", State: "APPROVED"}},
			"acme/app#2": {{ID: 2, User: "rev", State: "APPROVED"}},
			"acme/app#3": {{ID: 3, User: "rev", State: "APPROVED"}},
			"acme/app#7": {{ID: 7, User: "rev", State: "APPROVED"}},
			"acme/app#8": {{ID: 8, User: "rev", State: "APPROVED"}},
		},
	}
	eng.forge = rf

	ff.addRepo("acme/app", "main-0")
	ff.protections["acme/app"] = []forge.BranchProtection{{
		RuleName:          "main",
		RequiredApprovals: 1,
	}}
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	urgent := []forge.Label{{ID: 1, Name: "merge-queue"}, {ID: 2, Name: "priority/urgent"}}

	// PR #1: urgent + approved -> eligible priority lane.
	ff.addPR("acme/app", forge.PullRequest{Number: 1, Title: "Urgent fix", Author: "alice", BaseBranch: "main", HeadSHA: "h1", Labels: urgent})

	// PR #2 & #3: normal + approved -> eligible batch lane.
	ff.addPR("acme/app", forge.PullRequest{Number: 2, Title: "Feat A", Author: "bob", BaseBranch: "main", HeadSHA: "h2", Labels: q})
	ff.addPR("acme/app", forge.PullRequest{Number: 3, Title: "Feat B", Author: "carol", BaseBranch: "main", HeadSHA: "h3", Labels: q})

	// PR #4: draft -> rejected.
	ff.addPR("acme/app", forge.PullRequest{Number: 4, Title: "WIP", Author: "dave", BaseBranch: "main", HeadSHA: "h4", Draft: true, Labels: q})

	// PR #5: hold label -> rejected.
	ff.addPR("acme/app", forge.PullRequest{Number: 5, Title: "Held", Author: "eve", BaseBranch: "main", HeadSHA: "h5", Labels: []forge.Label{{ID: 1, Name: "merge-queue"}, {ID: 3, Name: "do-not-merge"}}})

	// PR #6: unapproved -> rejected when draft enables RequireApprovalsBeforeEnqueue.
	ff.addPR("acme/app", forge.PullRequest{Number: 6, Title: "Needs review", Author: "frank", BaseBranch: "main", HeadSHA: "h6", Labels: q})

	// PR #7 & #8: mutual Depends-On cycle -> rejected with CycleDetected=true!
	ff.addPR("acme/app", forge.PullRequest{Number: 7, Title: "Cycle A", Author: "grace", BaseBranch: "main", HeadSHA: "h7", Body: "Depends-On: #8", Labels: q})
	ff.addPR("acme/app", forge.PullRequest{Number: 8, Title: "Cycle B", Author: "heidi", BaseBranch: "main", HeadSHA: "h8", Body: "Depends-On: #7", Labels: q})

	// Internal mq:batch PR #99 -> must be filtered out completely.
	ff.addPR("acme/app", forge.PullRequest{Number: 99, Title: "Batch", BaseBranch: "main", HeadBranch: "mq-batch-1", HeadSHA: "hb", Labels: []forge.Label{{ID: 99, Name: "mq:batch"}}})

	// PR #10 on another branch -> excluded when filtering by baseBranch="main".
	ff.addPR("acme/app", forge.PullRequest{Number: 10, Title: "Release PR", Author: "ivan", BaseBranch: "release/v1", HeadSHA: "h10", Labels: q})

	reqApprovals := true
	draft := &domain.RepoOverride{
		RequireApprovalsBeforeEnqueue: &reqApprovals,
		EnrollmentMode:                "label",
	}

	ctx := context.Background()
	res, err := eng.SimulatePolicy(ctx, "acme", "app", "main", draft)
	if err != nil {
		t.Fatalf("SimulatePolicy: %v", err)
	}
	assertSimulateBaseResult(t, res)

	// Verify active freeze window with AllowUrgentBypass=true keeps only urgent batch in preview.
	until := now.Add(time.Hour)
	freezeDraft := &domain.RepoOverride{
		RequireApprovalsBeforeEnqueue: &reqApprovals,
		FreezeWindows: []domain.FreezeWindow{{
			Name:              "Deploy Freeze",
			Until:             &until,
			AllowUrgentBypass: true,
		}},
	}
	freezeRes, err := eng.SimulatePolicy(ctx, "acme", "app", "main", freezeDraft)
	if err != nil {
		t.Fatalf("SimulatePolicy freeze: %v", err)
	}
	if !freezeRes.FreezeActive || freezeRes.FreezeWindowName != "Deploy Freeze" {
		t.Fatalf("expected FreezeActive=true with Deploy Freeze, got active=%v name=%q", freezeRes.FreezeActive, freezeRes.FreezeWindowName)
	}
	if len(freezeRes.BatchPreview) != 1 || freezeRes.BatchPreview[0].CandidateKind != domain.CandidateKindPriority || !slices.Equal(freezeRes.BatchPreview[0].MemberPRs, []int{1}) {
		t.Fatalf("expected only urgent PR #1 in freeze preview, got %+v", freezeRes.BatchPreview)
	}

	assertSimulateReadOnly(ctx, t, ff, st)
}

func assertSimulateBaseResult(t *testing.T, res domain.PolicySimulationResult) {
	t.Helper()
	if res.RepoFullName != "acme/app" || res.BaseBranch != "main" {
		t.Fatalf("unexpected repo/branch: %s %s", res.RepoFullName, res.BaseBranch)
	}
	if res.OpenPRsEvaluated != 8 {
		t.Fatalf("expected 8 open main PRs evaluated (excluding mq:batch & release/v1), got %d", res.OpenPRsEvaluated)
	}
	if len(res.EligiblePRs) != 3 || res.EligiblePRs[0].PRNumber != 1 || !res.EligiblePRs[0].Urgent {
		t.Fatalf("expected 3 eligible PRs with urgent #1 first, got %+v", res.EligiblePRs)
	}
	if len(res.RejectedPRs) != 5 {
		t.Fatalf("expected 5 rejected PRs (#4, #5, #6, #7, #8), got %+v", res.RejectedPRs)
	}
	rejByPR := make(map[int]domain.PolicySimulationPR, len(res.RejectedPRs))
	for _, r := range res.RejectedPRs {
		rejByPR[r.PRNumber] = r
	}
	if !rejByPR[7].CycleDetected || !rejByPR[8].CycleDetected || rejByPR[6].Reason == "" {
		t.Fatalf("expected cycle detection on #7/#8 and approval rejection on #6, got #6=%+v #7=%+v #8=%+v", rejByPR[6], rejByPR[7], rejByPR[8])
	}
	if len(res.BatchPreview) != 2 ||
		res.BatchPreview[0].CandidateKind != domain.CandidateKindPriority || !slices.Equal(res.BatchPreview[0].MemberPRs, []int{1}) ||
		res.BatchPreview[1].CandidateKind != domain.CandidateKindBatch || !slices.Equal(res.BatchPreview[1].MemberPRs, []int{2, 3}) {
		t.Fatalf("unexpected batch preview: %+v", res.BatchPreview)
	}
	provByField := make(map[string]domain.PolicyFieldProvenance, len(res.Provenance))
	for _, p := range res.Provenance {
		provByField[p.Field] = p
	}
	if provByField["require_approvals_before_enqueue"].Source != policy.ProvenanceDraft {
		t.Fatalf("expected draft provenance for require_approvals_before_enqueue, got %+v", provByField["require_approvals_before_enqueue"])
	}
}

func assertSimulateReadOnly(ctx context.Context, t *testing.T, ff *fakeForge, st store.Store) {
	t.Helper()
	if len(ff.comments) != 0 || len(ff.closedPulls) != 0 || len(ff.deletedBranches) != 0 || len(ff.mergeCalls) != 0 || len(ff.manuallyMerged) != 0 {
		t.Fatalf("SimulatePolicy performed Forge mutations: comments=%d closed=%v deleted=%v merged=%v manual=%v",
			len(ff.comments), ff.closedPulls, ff.deletedBranches, ff.mergeCalls, ff.manuallyMerged)
	}
	openItems, _ := st.ListOpenQueueItems(ctx)
	events, _, _ := st.ListEvents(ctx, store.EventFilter{RepoFullName: "acme/app", Limit: 50})
	if len(openItems) != 0 || len(events) != 0 {
		t.Fatalf("SimulatePolicy mutated SQLite: openItems=%d events=%d", len(openItems), len(events))
	}
}
