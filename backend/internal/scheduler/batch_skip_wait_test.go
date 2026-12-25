package scheduler

import (
	"context"
	"testing"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

func TestBatchMode_LoneUpToDatePRWithGreenCISkipsMinWait(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMinWaitSec = 60
	gp.CancelSupersededMainCI = false

	eng, ff, _, st := newTestHarness(t, gp, nil)
	eng.WithGitBuilder(&fakeGitBuilder{})

	ff.addRepo("acme/app", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("acme/app", forge.PullRequest{
		Number:     1,
		Title:      "PR 1",
		HeadBranch: "f1",
		HeadSHA:    "h1",
		BaseBranch: "main",
		BaseSHA:    "main-0",
		MergeBase:  "main-0",
		Mergeable:  true,
		Labels:     q,
	})
	ff.setStatus("acme/app", "h1", "CI / verify", "success")

	ctx := context.Background()
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	items, err := st.ListOpenQueueItemsByRepo(ctx, "acme/app")
	if err != nil {
		t.Fatalf("list open items: %v", err)
	}
	// Because CI is already green and PR is up to date, it skipped batch_min_wait_sec
	// and promoted immediately (leaving QUEUED or already merged).
	if len(items) == 1 && items[0].State == domain.StateQueued {
		t.Fatalf("expected lone green up-to-date PR to skip batch_min_wait_sec and promote, stayed %s", items[0].State)
	}
}

func TestBatchMode_LoneUpToDatePRWithPendingCIStillWaits(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMinWaitSec = 60
	gp.CancelSupersededMainCI = false

	eng, ff, _, st := newTestHarness(t, gp, nil)
	eng.WithGitBuilder(&fakeGitBuilder{})

	ff.addRepo("acme/app", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("acme/app", forge.PullRequest{
		Number:     1,
		Title:      "PR 1",
		HeadBranch: "f1",
		HeadSHA:    "h1",
		BaseBranch: "main",
		BaseSHA:    "main-0",
		MergeBase:  "main-0",
		Mergeable:  true,
		Labels:     q,
	})
	ff.setStatus("acme/app", "h1", "CI / verify", "pending")

	ctx := context.Background()
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	items, err := st.ListOpenQueueItemsByRepo(ctx, "acme/app")
	if err != nil || len(items) != 1 {
		t.Fatalf("expected 1 queued item, got %d err=%v", len(items), err)
	}
	if items[0].State != domain.StateQueued {
		t.Fatalf("expected lone pending PR to wait in QUEUED for batch_min_wait_sec, got %s", items[0].State)
	}
}

func TestBatchMode_LoneBehindPRRespectsCappedWait(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMinWaitSec = 60
	gp.CancelSupersededMainCI = false

	eng, ff, _, st := newTestHarness(t, gp, nil)
	eng.WithGitBuilder(&fakeGitBuilder{})

	ff.addRepo("acme/app", "main-1")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("acme/app", forge.PullRequest{
		Number:     1,
		Title:      "PR 1",
		HeadBranch: "f1",
		HeadSHA:    "h1",
		BaseBranch: "main",
		BaseSHA:    "main-1",
		MergeBase:  "main-0",
		Mergeable:  true,
		Labels:     q,
	})
	ff.setStatus("acme/app", "h1", "CI / verify", "success")

	ctx := context.Background()
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	items, err := st.ListOpenQueueItemsByRepo(ctx, "acme/app")
	if err != nil || len(items) != 1 {
		t.Fatalf("expected 1 queued item, got %d err=%v", len(items), err)
	}
	if items[0].State != domain.StateQueued {
		t.Fatalf("expected behind PR to respect capped batch wait rather than skipping wait, got %s", items[0].State)
	}
}
