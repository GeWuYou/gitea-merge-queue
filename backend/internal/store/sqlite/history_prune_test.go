package sqlite

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
)

func TestPruneTerminalQueueHistoryRespectsForeignKeysAndActiveRows(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	now := time.Now().UTC()
	oldTime := now.Add(-400 * 24 * time.Hour)
	recentTime := now.Add(-10 * 24 * time.Hour)

	// 1. Old terminal parent -> child speculative train chain (must both be pruned cleanly).
	oldParent, err := st.CreateBatch(ctx, domain.QueueBatch{
		RepoFullName: "acme/app", BaseBranch: "main", BaseSHA: "b0",
		BatchBranch: "mq-batch-old-p", State: domain.BatchMerged,
		MemberPRs: []int{1}, CreatedAt: oldTime, StateEnteredAt: oldTime, UpdatedAt: oldTime, CompletedAt: oldTime,
	})
	if err != nil {
		t.Fatalf("create oldParent: %v", err)
	}
	oldChild, err := st.CreateBatch(ctx, domain.QueueBatch{
		RepoFullName: "acme/app", BaseBranch: "main", BaseSHA: "b1",
		ParentBatchID: oldParent.ID, TrainPosition: 1, InitialTrainPosition: 1,
		BatchBranch: "mq-batch-old-c", State: domain.BatchMerged,
		MemberPRs: []int{2}, CreatedAt: oldTime, StateEnteredAt: oldTime, UpdatedAt: oldTime, CompletedAt: oldTime,
	})
	if err != nil {
		t.Fatalf("create oldChild: %v", err)
	}
	if _, err := st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName: "acme/app", PRNumber: 1, BaseBranch: "main", HeadBranch: "f1", HeadSHA: "h1",
		Title: "Old 1", State: domain.StateMerged, BatchID: oldParent.ID,
		EnqueuedAt: oldTime, StateEnteredAt: oldTime, UpdatedAt: oldTime, CompletedAt: oldTime,
	}); err != nil {
		t.Fatalf("create old item 1: %v", err)
	}
	if _, err := st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName: "acme/app", PRNumber: 2, BaseBranch: "main", HeadBranch: "f2", HeadSHA: "h2",
		Title: "Old 2", State: domain.StateEjected, BatchID: oldChild.ID,
		EnqueuedAt: oldTime, StateEnteredAt: oldTime, UpdatedAt: oldTime, CompletedAt: oldTime,
	}); err != nil {
		t.Fatalf("create old item 2: %v", err)
	}

	// 2. Old parent referenced by a RECENT child: parent must stay intact without FK failure.
	guardedParent, err := st.CreateBatch(ctx, domain.QueueBatch{
		RepoFullName: "acme/app", BaseBranch: "main", BaseSHA: "b2",
		BatchBranch: "mq-batch-guard-p", State: domain.BatchMerged,
		MemberPRs: []int{3}, CreatedAt: oldTime, StateEnteredAt: oldTime, UpdatedAt: oldTime, CompletedAt: oldTime,
	})
	if err != nil {
		t.Fatalf("create guardedParent: %v", err)
	}
	if _, err := st.CreateBatch(ctx, domain.QueueBatch{
		RepoFullName: "acme/app", BaseBranch: "main", BaseSHA: "b3",
		ParentBatchID: guardedParent.ID, TrainPosition: 1, InitialTrainPosition: 1,
		BatchBranch: "mq-batch-recent-c", State: domain.BatchMerged,
		MemberPRs: []int{4}, CreatedAt: recentTime, StateEnteredAt: recentTime, UpdatedAt: recentTime, CompletedAt: recentTime,
	}); err != nil {
		t.Fatalf("create recentChild: %v", err)
	}

	// 3. Active item and recent terminal item must be preserved.
	if _, err := st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName: "acme/app", PRNumber: 5, BaseBranch: "main", HeadBranch: "f5", HeadSHA: "h5",
		Title: "Active", State: domain.StateQueued,
		EnqueuedAt: oldTime, StateEnteredAt: oldTime, UpdatedAt: oldTime,
	}); err != nil {
		t.Fatalf("create active item: %v", err)
	}
	if _, err := st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName: "acme/app", PRNumber: 6, BaseBranch: "main", HeadBranch: "f6", HeadSHA: "h6",
		Title: "Recent", State: domain.StateMerged,
		EnqueuedAt: recentTime, StateEnteredAt: recentTime, UpdatedAt: recentTime, CompletedAt: recentTime,
	}); err != nil {
		t.Fatalf("create recent item: %v", err)
	}

	prunedItems, prunedBatches, err := st.PruneTerminalQueueHistory(ctx, now.Add(-365*24*time.Hour))
	if err != nil {
		t.Fatalf("PruneTerminalQueueHistory: %v", err)
	}
	if prunedItems != 2 || prunedBatches != 2 {
		t.Fatalf("expected prunedItems=2 prunedBatches=2, got items=%d batches=%d", prunedItems, prunedBatches)
	}

	openItems, err := st.ListOpenQueueItems(ctx)
	if err != nil || len(openItems) != 1 || openItems[0].PRNumber != 5 {
		t.Fatalf("expected active item #5 preserved, got %+v err=%v", openItems, err)
	}
	remainingBatches, err := st.ListBatchesSince(ctx, nil, "acme/app")
	if err != nil || len(remainingBatches) != 2 {
		t.Fatalf("expected guardedParent + recentChild preserved (2 batches), got %d err=%v", len(remainingBatches), err)
	}
	if err := st.Optimize(ctx); err != nil {
		t.Fatalf("Optimize: %v", err)
	}
}

func TestEnforceDBSizeCapPrunesOldRowsPreservesFloorAndVacuums(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "sizecap.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	now := time.Now().UTC()
	oldTime := now.Add(-30 * 24 * time.Hour)
	recentTime := now.Add(-2 * 24 * time.Hour)
	payload := strings.Repeat("x", 1200)

	for i := 0; i < 200; i++ {
		if err := st.AppendEvent(ctx, domain.AuditEvent{
			RepoFullName: "acme/app", PRNumber: i + 1, Kind: "enqueued",
			Message: payload, CreatedAt: oldTime.Add(time.Duration(i) * time.Second),
		}); err != nil {
			t.Fatalf("append old event: %v", err)
		}
	}
	for i := 0; i < 5; i++ {
		if err := st.AppendEvent(ctx, domain.AuditEvent{
			RepoFullName: "acme/app", PRNumber: 1000 + i, Kind: "enqueued",
			Message: "recent-keep", CreatedAt: recentTime.Add(time.Duration(i) * time.Second),
		}); err != nil {
			t.Fatalf("append recent event: %v", err)
		}
	}

	// Enforce a small cap (128 KiB) with 7-day floor so old events are pruned and DB vacuums smaller.
	res, err := st.EnforceDBSizeCap(ctx, 128*1024, now.Add(-7*24*time.Hour))
	if err != nil {
		t.Fatalf("EnforceDBSizeCap: %v", err)
	}
	if res.PrunedAudits != 200 {
		t.Fatalf("expected 200 old audits pruned, got %+v", res)
	}
	if !res.Vacuumed || res.TotalBytesAfter >= res.TotalBytesBefore {
		t.Fatalf("expected VACUUM to shrink database, got %+v", res)
	}
	remaining, err := st.ListAnalyticsEvents(ctx, nil, "acme/app")
	if err != nil || len(remaining) != 5 {
		t.Fatalf("expected 5 recent events preserved, got %d err=%v", len(remaining), err)
	}
}
