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
)

type reviewTestForge struct {
	*fakeForge
	reviews   map[string][]forge.PullReview
	reviewErr error
	listCalls int
	bpCalls   int
}

func (f *reviewTestForge) ListBranchProtections(ctx context.Context, owner, repo string) ([]forge.BranchProtection, error) {
	f.bpCalls++
	return f.fakeForge.ListBranchProtections(ctx, owner, repo)
}

func (f *reviewTestForge) ListPullReviews(_ context.Context, owner, repo string, number int) ([]forge.PullReview, error) {
	f.listCalls++
	if f.reviewErr != nil {
		return nil, f.reviewErr
	}
	return f.reviews[fmt.Sprintf("%s/%s#%d", owner, repo, number)], nil
}

func TestEvaluatePullReviewsSemantics(t *testing.T) {
	t0 := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	t.Run("requires at least max(bp, 1) approvals", func(t *testing.T) {
		ok, reason := evaluatePullReviews(nil, 1)
		if ok || !strings.Contains(reason, "requires 1 approval") {
			t.Fatalf("expected missing approval block, got ok=%v reason=%q", ok, reason)
		}
		ok, reason = evaluatePullReviews([]forge.PullReview{
			{ID: 1, User: "alice", State: "APPROVED", SubmittedAt: t0},
		}, 2)
		if ok || !strings.Contains(reason, "requires 2 approval") {
			t.Fatalf("expected 2-approval block, got ok=%v reason=%q", ok, reason)
		}
	})

	t.Run("comment after approval does not rescind approval", func(t *testing.T) {
		ok, reason := evaluatePullReviews([]forge.PullReview{
			{ID: 1, User: "alice", State: "APPROVED", SubmittedAt: t0},
			{ID: 2, User: "alice", State: "COMMENT", SubmittedAt: t0.Add(time.Minute)},
		}, 1)
		if !ok || reason != "" {
			t.Fatalf("expected approval preserved after comment, got ok=%v reason=%q", ok, reason)
		}
	})

	t.Run("dismissed approval does not count and dismissed request changes does not block", func(t *testing.T) {
		ok, reason := evaluatePullReviews([]forge.PullReview{
			{ID: 1, User: "alice", State: "APPROVED", Dismissed: true, SubmittedAt: t0},
		}, 1)
		if ok || !strings.Contains(reason, "0 received") {
			t.Fatalf("expected dismissed approval ignored, got ok=%v reason=%q", ok, reason)
		}

		ok, reason = evaluatePullReviews([]forge.PullReview{
			{ID: 1, User: "bob", State: "REQUEST_CHANGES", Dismissed: true, SubmittedAt: t0},
			{ID: 2, User: "alice", State: "APPROVED", SubmittedAt: t0.Add(time.Minute)},
		}, 1)
		if !ok || reason != "" {
			t.Fatalf("expected dismissed REQUEST_CHANGES ignored, got ok=%v reason=%q", ok, reason)
		}
	})
}

func TestEvaluatePullReviewsChangeRequests(t *testing.T) {
	t0 := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	t.Run("active REQUEST_CHANGES blocks even when required approvals met", func(t *testing.T) {
		ok, reason := evaluatePullReviews([]forge.PullReview{
			{ID: 1, User: "alice", State: "APPROVED", SubmittedAt: t0},
			{ID: 2, User: "carol", State: "APPROVED", SubmittedAt: t0.Add(time.Minute)},
			{ID: 3, User: "bob", State: "REQUEST_CHANGES", SubmittedAt: t0.Add(2 * time.Minute)},
		}, 2)
		if ok || !strings.Contains(reason, "changes requested by bob") {
			t.Fatalf("expected REQUEST_CHANGES block, got ok=%v reason=%q", ok, reason)
		}
	})

	t.Run("later APPROVED from same reviewer clears earlier REQUEST_CHANGES", func(t *testing.T) {
		ok, reason := evaluatePullReviews([]forge.PullReview{
			{ID: 1, User: "bob", State: "REQUEST_CHANGES", SubmittedAt: t0},
			{ID: 2, User: "Bob", State: "APPROVED", SubmittedAt: t0.Add(5 * time.Minute)},
		}, 1)
		if !ok || reason != "" {
			t.Fatalf("expected re-approval to clear request changes, got ok=%v reason=%q", ok, reason)
		}
	})
}

func TestApprovalGatingAdmissionWithoutEjectionOrCI(t *testing.T) {
	ctx := context.Background()
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.RequireApprovalsBeforeEnqueue = true

	eng, ff, _, st := newTestHarness(t, gp, nil)
	rf := &reviewTestForge{
		fakeForge: ff,
		reviews:   make(map[string][]forge.PullReview),
	}
	eng.forge = rf

	rf.addRepo("acme/app", "base-sha")
	rf.protections["acme/app"] = []forge.BranchProtection{
		{RuleName: "main", RequiredApprovals: 2},
	}
	sha1 := strings.Repeat("1", 40)
	sha2 := strings.Repeat("2", 40)
	rf.addPR("acme/app", forge.PullRequest{
		Number:    1,
		HeadSHA:   sha1,
		MergeBase: "base-sha",
		Mergeable: true,
		Labels:    []forge.Label{{ID: 1, Name: "merge-queue"}},
	})
	rf.addPR("acme/app", forge.PullRequest{
		Number:    2,
		HeadSHA:   sha2,
		MergeBase: "base-sha",
		Mergeable: true,
		Labels:    []forge.Label{{ID: 1, Name: "merge-queue"}},
	})
	rf.setStatus("acme/app", sha1, "CI", "success")
	rf.setStatus("acme/app", sha2, "CI", "success")

	// PR #1 has only 1 approval (needs 2); PR #2 has 2 approvals + 1 REQUEST_CHANGES.
	t0 := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	rf.reviews["acme/app#1"] = []forge.PullReview{
		{ID: 1, User: "alice", State: "APPROVED", SubmittedAt: t0},
	}
	rf.reviews["acme/app#2"] = []forge.PullReview{
		{ID: 2, User: "alice", State: "APPROVED", SubmittedAt: t0},
		{ID: 3, User: "bob", State: "APPROVED", SubmittedAt: t0.Add(time.Minute)},
		{ID: 4, User: "carol", State: "REQUEST_CHANGES", SubmittedAt: t0.Add(2 * time.Minute)},
	}

	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatal(err)
	}
	openItems, err := st.ListOpenQueueItemsByRepo(ctx, "acme/app")
	if err != nil {
		t.Fatal(err)
	}
	if len(openItems) != 0 {
		t.Fatalf("expected unapproved/changes-requested PRs blocked from enqueue, got %+v", openItems)
	}
	// Neither PR should be ejected, merged, updated, or have failed label added.
	if len(rf.mergeCalls) != 0 || len(rf.updateCalls) != 0 {
		t.Fatalf("expected zero merges/updates while blocked on approvals: merges=%v updates=%v", rf.mergeCalls, rf.updateCalls)
	}
	if rf.pulls["acme/app#1"].HasLabel("merge-queue:failed") || rf.pulls["acme/app#2"].HasLabel("merge-queue:failed") {
		t.Fatal("approval block must not eject or attach failed label")
	}
	// Branch protections should be fetched once per reconcile pass (cached across both PRs).
	if rf.bpCalls != 1 {
		t.Fatalf("expected 1 cached ListBranchProtections call across 2 PRs, got %d", rf.bpCalls)
	}

	// Second approval on PR #1 allows admission and merge!
	rf.reviews["acme/app#1"] = append(rf.reviews["acme/app#1"], forge.PullReview{
		ID: 5, User: "bob", State: "APPROVED", SubmittedAt: t0.Add(3 * time.Minute),
	})
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatal(err)
	}
	if !rf.pulls["acme/app#1"].Merged {
		t.Fatal("expected PR #1 to be admitted and merged once 2 approvals are present")
	}
	if rf.pulls["acme/app#2"].Merged {
		t.Fatal("expected PR #2 to remain blocked while REQUEST_CHANGES is active")
	}
}

func TestApprovalGatingDisabledByDefaultAndErrorFailsClosed(t *testing.T) {
	ctx := context.Background()
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false

	eng, ff, _, _ := newTestHarness(t, gp, nil)
	rf := &reviewTestForge{fakeForge: ff, reviews: make(map[string][]forge.PullReview)}
	eng.forge = rf

	rf.addRepo("acme/app", "base-sha")
	sha := strings.Repeat("a", 40)
	rf.addPR("acme/app", forge.PullRequest{
		Number: 1, HeadSHA: sha, MergeBase: "base-sha", Mergeable: true,
		Labels: []forge.Label{{ID: 1, Name: "merge-queue"}},
	})
	rf.setStatus("acme/app", sha, "CI", "success")

	// Default RequireApprovalsBeforeEnqueue=false must not call ListPullReviews and must merge normally.
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatal(err)
	}
	if !rf.pulls["acme/app#1"].Merged || rf.listCalls != 0 {
		t.Fatalf("expected merge without review calls when disabled: merged=%v listCalls=%d", rf.pulls["acme/app#1"].Merged, rf.listCalls)
	}

	// Enable via per-repo override and inject transient error -> fails closed without ejecting.
	req := true
	if _, err := eng.policy.UpsertRepoOverride(ctx, domain.RepoOverride{
		RepoFullName:                  "acme/app",
		RequireApprovalsBeforeEnqueue: &req,
	}); err != nil {
		t.Fatal(err)
	}
	rf.reviewErr = errors.New("gitea 503")
	sha2 := strings.Repeat("b", 40)
	rf.addPR("acme/app", forge.PullRequest{
		Number: 2, HeadSHA: sha2, MergeBase: "base-sha", Mergeable: true,
		Labels: []forge.Label{{ID: 1, Name: "merge-queue"}},
	})
	rf.setStatus("acme/app", sha2, "CI", "success")
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatal(err)
	}
	if rf.pulls["acme/app#2"].Merged || rf.pulls["acme/app#2"].HasLabel("merge-queue:failed") {
		t.Fatal("expected fail-closed review API error without merge or ejection")
	}
}
