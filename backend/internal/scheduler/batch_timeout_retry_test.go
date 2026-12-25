package scheduler

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/store"
)

func mustReconcileStep(ctx context.Context, t *testing.T, eng *Engine, label string) {
	t.Helper()
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("%s: %v", label, err)
	}
}

func assertActiveBatchMembers(ctx context.Context, t *testing.T, st store.Store, wantLen int, label string) {
	t.Helper()
	batches, err := st.ListActiveBatchesByRepo(ctx, "acme/app")
	if err != nil || len(batches) != 1 || len(batches[0].MemberPRs) != wantLen {
		t.Fatalf("%s: expected 1 active batch with %d members, got %+v err=%v", label, wantLen, batches, err)
	}
}

func TestBatchTimeout_MultiMemberRetriesOnceThenFallsBackToBisectAndSerial(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMaxSize = 4
	gp.BatchMinWaitSec = 0
	gp.BatchFallbackStrategy = "bisect"
	gp.CITimeoutMin = 15
	gp.CancelSupersededMainCI = false

	eng, ff, _, st := newTestHarness(t, gp, nil)
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	eng.now = func() time.Time { return now }
	eng.WithGitBuilder(newStaticBatchBuilder(ff, ""))

	ff.addRepo("acme/app", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	for _, n := range []int{1, 2, 3, 4} {
		ff.addPR("acme/app", forge.PullRequest{Number: n, HeadSHA: fmt.Sprintf("h%d", n), MergeBase: "main-0", Mergeable: true, Labels: q})
	}

	ctx := context.Background()
	mustReconcileStep(ctx, t, eng, "initial 4-PR batch")
	assertActiveBatchMembers(ctx, t, st, 4, "initial 4-PR batch")

	// Timeout #1 on 4-PR batch -> retries once without bisecting.
	now = now.Add(16 * time.Minute)
	mustReconcileStep(ctx, t, eng, "4-PR timeout #1")
	if capSize := eng.getBisectCap("acme/app", "main"); capSize != 0 {
		t.Fatalf("first timeout must retry without bisectCap, got %d", capSize)
	}

	now = now.Add(31 * time.Second)
	mustReconcileStep(ctx, t, eng, "4-PR retry build")
	assertActiveBatchMembers(ctx, t, st, 4, "retried 4-PR batch")

	// Timeout #2 on exact same 4-PR member set -> falls back to bisect (size=2).
	now = now.Add(16 * time.Minute)
	mustReconcileStep(ctx, t, eng, "4-PR timeout #2 -> bisect")
	if capSize := eng.getBisectCap("acme/app", "main"); capSize != 2 {
		t.Fatalf("second timeout on same 4-PR batch must set bisectCap=2, got %d", capSize)
	}

	mustReconcileStep(ctx, t, eng, "bisected 2-PR build")
	assertActiveBatchMembers(ctx, t, st, 2, "bisected 2-PR batch")

	// Timeout #1 on 2-PR batch -> retries [#1, #2] once while preserving bisectCap=2.
	now = now.Add(16 * time.Minute)
	mustReconcileStep(ctx, t, eng, "2-PR timeout #1")
	now = now.Add(31 * time.Second)
	mustReconcileStep(ctx, t, eng, "2-PR retry build")
	assertActiveBatchMembers(ctx, t, st, 2, "retried 2-PR batch")

	// Timeout #2 on 2-PR batch -> forces serial isolation on members.
	now = now.Add(16 * time.Minute)
	mustReconcileStep(ctx, t, eng, "2-PR timeout #2 -> serial")
	for _, n := range []int{1, 2} {
		it, err := st.GetOpenQueueItem(ctx, "acme/app", n)
		if err != nil || it == nil || !it.ForceSerial {
			t.Fatalf("expected PR #%d ForceSerial=true after 2-PR timeout fallback, got %+v err=%v", n, it, err)
		}
	}
}

func TestBatchTimeout_SerialStrategyRetriesOnceThenForcesSerial(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMaxSize = 3
	gp.BatchMinWaitSec = 0
	gp.BatchFallbackStrategy = "serial"
	gp.CITimeoutMin = 10
	gp.CancelSupersededMainCI = false

	eng, ff, _, st := newTestHarness(t, gp, nil)
	now := time.Date(2026, 12, 22, 13, 0, 0, 0, time.UTC)
	eng.now = func() time.Time { return now }
	eng.WithGitBuilder(newStaticBatchBuilder(ff, ""))

	ff.addRepo("acme/app", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("acme/app", forge.PullRequest{Number: 1, HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("acme/app", forge.PullRequest{Number: 2, HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q})

	ctx := context.Background()
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}

	// Timeout #1 -> retries 2-PR batch once.
	now = now.Add(11 * time.Minute)
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 2: %v", err)
	}
	now = now.Add(31 * time.Second)
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 3: %v", err)
	}
	batches, _ := st.ListActiveBatchesByRepo(ctx, "acme/app")
	if len(batches) != 1 || len(batches[0].MemberPRs) != 2 {
		t.Fatalf("expected retried 2-PR batch, got %+v", batches)
	}

	// Timeout #2 -> falls back to serial isolation immediately (ForceSerial=true).
	now = now.Add(11 * time.Minute)
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 4: %v", err)
	}
	for _, n := range []int{1, 2} {
		it, err := st.GetOpenQueueItem(ctx, "acme/app", n)
		if err != nil || it == nil || !it.ForceSerial {
			t.Fatalf("expected PR #%d ForceSerial=true after second timeout, got %+v err=%v", n, it, err)
		}
	}

	// Next reconcile promotes PR #1 serially (no active batch).
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 5: %v", err)
	}
	batches, _ = st.ListActiveBatchesByRepo(ctx, "acme/app")
	if len(batches) != 0 {
		t.Fatalf("expected 0 active batches after serial fallback, got %+v", batches)
	}
	it1, err := st.GetOpenQueueItem(ctx, "acme/app", 1)
	if err != nil || it1 == nil || it1.State != domain.StateWaitingCI {
		t.Fatalf("expected PR #1 promoted serially to WAITING_CI, got %+v err=%v", it1, err)
	}

	// Serial timeout on PR #1 ejects it cleanly.
	now = now.Add(11 * time.Minute)
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 6: %v", err)
	}
	hist, _, err := st.ListTerminalQueueItems(ctx, store.HistoryFilter{RepoFullName: "acme/app", Limit: 10})
	if err != nil || len(hist) != 1 || hist[0].PRNumber != 1 || hist[0].EjectCategory != domain.EjectCITimeout {
		t.Fatalf("expected PR #1 ejected as ci_timeout, got %+v err=%v", hist, err)
	}
}

func TestEngineWaitDrainsBackgroundGoroutines(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = true
	eng, ff, _, _ := newTestHarness(t, gp, nil)
	ff.addRepo("acme/app", "main-0")

	ctx, cancel := context.WithCancel(context.Background())
	eng.Start(ctx)
	eng.NotifyRepo("acme", "app")
	eng.scheduleDelayedWake("acme", "app", 5*time.Second)

	cancel()
	drainCtx, drainCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer drainCancel()
	if err := eng.Wait(drainCtx); err != nil {
		t.Fatalf("Engine.Wait failed: %v", err)
	}
}
