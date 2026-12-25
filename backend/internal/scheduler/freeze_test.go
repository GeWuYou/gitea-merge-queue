package scheduler

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

func TestSelectNextAtFreezeWindowsAndUrgentBypass(t *testing.T) {
	strategy := SerialPoolStrategy{}
	baseTime := time.Date(2026, 12, 25, 23, 0, 0, 0, time.UTC) // Friday 23:00 UTC

	items := []domain.QueueItem{
		{PRNumber: 1, BaseBranch: "main", State: domain.StateQueued, PriorityWeight: domain.DefaultPriorityWeight, EnqueuedAt: baseTime},
		{PRNumber: 2, BaseBranch: "main", State: domain.StateQueued, PriorityWeight: domain.PriorityUrgent, EnqueuedAt: baseTime.Add(time.Second)},
	}

	t.Run("recurring freeze without urgent bypass blocks all PRs", func(t *testing.T) {
		eff := domain.EffectivePolicy{GlobalPolicy: domain.DefaultGlobalPolicy()}
		eff.FreezeWindows = []domain.FreezeWindow{{
			Name:       "Friday Night",
			DaysOfWeek: []int{int(time.Friday)},
			StartUTC:   "22:00",
			EndUTC:     "06:00",
			Reason:     "Weekend release hold",
		}}
		dec := strategy.SelectNextAt(eff, items, baseTime)
		if dec.Promote != nil || !strings.Contains(dec.Reason, "Friday Night") {
			t.Fatalf("expected freeze block, got %+v", dec)
		}
		// Midnight wrap-around: Saturday 03:00 UTC is still frozen.
		satEarly := time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC)
		dec = strategy.SelectNextAt(eff, items, satEarly)
		if dec.Promote != nil {
			t.Fatalf("expected midnight wrap freeze active at %v, got promote #%d", satEarly, dec.Promote.PRNumber)
		}
		// Saturday 06:00 UTC: freeze ended -> promotes urgent PR #2 first.
		satEnd := time.Date(2026, 12, 26, 6, 0, 0, 0, time.UTC)
		dec = strategy.SelectNextAt(eff, items, satEnd)
		if dec.Promote == nil || dec.Promote.PRNumber != 2 {
			t.Fatalf("expected promotion after freeze end, got %+v", dec)
		}
	})

	t.Run("ad-hoc Until freeze with AllowUrgentBypass permits urgent PRs only", func(t *testing.T) {
		until := baseTime.Add(2 * time.Hour)
		eff := domain.EffectivePolicy{GlobalPolicy: domain.DefaultGlobalPolicy()}
		eff.FreezeWindows = []domain.FreezeWindow{{
			Name:              "Incident Freeze",
			Until:             &until,
			Reason:            "Investigating prod latency",
			AllowUrgentBypass: true,
		}}

		// Normal-only queue is blocked.
		dec := strategy.SelectNextAt(eff, items[:1], baseTime)
		if dec.Promote != nil || !strings.Contains(dec.Reason, "Incident Freeze") {
			t.Fatalf("expected normal PR blocked during urgent-bypass freeze, got %+v", dec)
		}
		// Urgent PR bypasses the freeze.
		dec = strategy.SelectNextAt(eff, items, baseTime)
		if dec.Promote == nil || dec.Promote.PRNumber != 2 {
			t.Fatalf("expected urgent PR #2 to bypass freeze, got %+v", dec)
		}
		// After Until expires, normal PR promotes.
		dec = strategy.SelectNextAt(eff, items[:1], until)
		if dec.Promote == nil || dec.Promote.PRNumber != 1 {
			t.Fatalf("expected normal PR #1 to promote after Until expired, got %+v", dec)
		}
	})
}

func TestFreezeWindowReconcilePreservesQueueAndAllowsUrgentBypass(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 25, 23, 0, 0, 0, time.UTC) // Friday 23:00 UTC
	until := now.Add(45 * time.Minute)

	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.FreezeWindows = []domain.FreezeWindow{{
		Name:              "Release Hold",
		Until:             &until,
		Reason:            "Canary bake",
		AllowUrgentBypass: true,
	}}

	eng, ff, _, st := newTestHarness(t, gp, nil)
	eng.now = func() time.Time { return now }

	ff.addRepo("acme/app", "base")
	sha1 := strings.Repeat("1", 40)
	sha2 := strings.Repeat("2", 40)
	ff.addPR("acme/app", forge.PullRequest{
		Number: 1, HeadSHA: sha1, MergeBase: "base", Mergeable: true,
		Labels: []forge.Label{{ID: 1, Name: "merge-queue"}},
	})
	ff.addPR("acme/app", forge.PullRequest{
		Number: 2, HeadSHA: sha2, MergeBase: "base", Mergeable: true,
		Labels: []forge.Label{{ID: 1, Name: "merge-queue"}, {ID: 4, Name: "priority/urgent"}},
	})
	ff.setStatus("acme/app", sha1, "CI", "success")
	ff.setStatus("acme/app", sha2, "CI", "success")

	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatal(err)
	}
	// Urgent PR #2 should bypass freeze and merge; normal PR #1 must stay QUEUED (not merged, not ejected).
	if !ff.pulls["acme/app#2"].Merged {
		t.Fatal("expected urgent PR #2 to bypass freeze and merge")
	}
	if ff.pulls["acme/app#1"].Merged {
		t.Fatal("expected normal PR #1 to remain blocked during merge freeze")
	}
	item1, err := st.GetOpenQueueItem(ctx, "acme/app", 1)
	if err != nil || item1 == nil || item1.State != domain.StateQueued {
		t.Fatalf("expected normal PR #1 to stay QUEUED intact, got %+v (err=%v)", item1, err)
	}

	// Verify freeze wake delay is capped at 15m (45m remaining -> 15m cap).
	eff := eng.policy.EffectiveLocal("acme", "app", "main")
	delay, ok := computeFreezeWakeDelay(eff, now)
	if !ok || delay != maxFreezeWakeDelay {
		t.Fatalf("expected freeze wake delay capped at %v, got %v (%v)", maxFreezeWakeDelay, delay, ok)
	}

	// Advance clock past Until -> normal PR #1 merges cleanly without re-enqueue.
	now = until.Add(time.Second)
	ff.pulls["acme/app#1"].MergeBase = ff.branches["acme/app:main"]
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatal(err)
	}
	if !ff.pulls["acme/app#1"].Merged {
		t.Fatal("expected normal PR #1 to merge once freeze window ended")
	}
}

func TestFreezeWindowBlocksBatchAndSpeculativeTrain(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 25, 23, 0, 0, 0, time.UTC)

	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = true
	gp.BatchMaxSize = 3
	gp.BatchMinWaitSec = 0
	gp.SpeculativeDepth = 3
	gp.MergeMethod = "fast-forward-only"
	gp.FreezeWindows = []domain.FreezeWindow{{
		Name:       "Overnight Freeze",
		StartUTC:   "22:00",
		EndUTC:     "06:00",
		DaysOfWeek: []int{int(time.Friday)},
	}}

	eng, ff, _, _ := newTestHarness(t, gp, nil)
	eng.now = func() time.Time { return now }
	eng.WithGitBuilder(&fakeGitBuilder{})

	ff.addRepo("acme/app", "base")
	repoInfo, _ := ff.GetRepo(ctx, "acme", "app")
	eff := eng.policy.EffectiveLocal("acme", "app", "main")

	queued := []domain.QueueItem{
		{PRNumber: 1, BaseBranch: "main", HeadSHA: "aaa", State: domain.StateQueued, PriorityWeight: 50, EnqueuedAt: now},
		{PRNumber: 2, BaseBranch: "main", HeadSHA: "bbb", State: domain.StateQueued, PriorityWeight: 50, EnqueuedAt: now.Add(time.Second)},
	}
	res, _ := eng.tryStartBatch(ctx, "acme", "app", repoInfo, eff, queued, nil, nil)
	if res != batchAttemptNone {
		t.Fatalf("expected tryStartBatch blocked during freeze, got %v", res)
	}

	activeBatch := []domain.QueueBatch{{
		ID:            "1",
		RepoFullName:  "acme/app",
		BaseBranch:    "main",
		BatchBranch:   "mq-batch-1",
		BatchHeadSHA:  strings.Repeat("e", 40),
		State:         domain.BatchWaitingCI,
		TrainPosition: 0,
	}}
	if started := eng.tryStartSpeculativeTrainSlot(ctx, "acme", "app", repoInfo, eff, queued, activeBatch); started {
		t.Fatal("expected tryStartSpeculativeTrainSlot blocked during freeze")
	}

	// Short remaining freeze window (3m) schedules wake at ~3m + buffer (< 15m cap).
	almostEnd := time.Date(2026, 12, 26, 5, 57, 0, 0, time.UTC)
	delay, ok := computeFreezeWakeDelay(eff, almostEnd)
	if !ok || delay != 3*time.Minute+freezeWakeBuffer {
		t.Fatalf("expected exact remaining wake delay 3m500ms, got %v (%v)", delay, ok)
	}
}
