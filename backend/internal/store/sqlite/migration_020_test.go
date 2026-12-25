package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/store"
)

func TestMigration020SchemaAndIndexes(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "mig020.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var count int
	if err := st.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM schema_migrations WHERE version = '020_lanes_and_autoresolve.sql'`,
	).Scan(&count); err != nil || count != 1 {
		t.Fatalf("expected migration 020 applied, count=%d err=%v", count, err)
	}

	for _, idx := range []string{
		"idx_queue_batches_active_pos_lane",
		"idx_queue_items_single_active_serial_head_lane",
	} {
		var name string
		if err := st.db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'index' AND name = ?`, idx).Scan(&name); err != nil || name != idx {
			t.Fatalf("expected index %s to exist, got name=%q err=%v", idx, name, err)
		}
	}

	for _, dropped := range []string{
		"idx_queue_batches_active_pos",
		"idx_queue_items_single_active_serial_head",
	} {
		var cnt int
		if err := st.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM sqlite_master WHERE type = 'index' AND name = ?`, dropped).Scan(&cnt); err != nil || cnt != 0 {
			t.Fatalf("expected legacy index %s dropped, got cnt=%d err=%v", dropped, cnt, err)
		}
	}
}

func TestMigration020QueueItemLaneAndAutoResolveRoundTrip(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "items_020.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	item, err := st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName:     "acme/mono",
		PRNumber:         10,
		BaseBranch:       "main",
		Lane:             "backend",
		HeadBranch:       "feat/api",
		HeadSHA:          "sha-10",
		Title:            "API change",
		State:            domain.StateCheckingHead,
		AutoResolveCount: 1,
	})
	if err != nil {
		t.Fatalf("UpsertQueueItem backend: %v", err)
	}

	got, err := st.GetOpenQueueItem(ctx, "acme/mono", 10)
	if err != nil || got == nil {
		t.Fatalf("GetOpenQueueItem: got=%+v err=%v", got, err)
	}
	if got.Lane != "backend" || got.AutoResolveCount != 1 {
		t.Fatalf("unexpected persisted lane/auto_resolve_count: %+v", got)
	}

	// Disjoint active serial head on same (repo, main) in "frontend" lane MUST succeed.
	if _, err := st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName: "acme/mono",
		PRNumber:     11,
		BaseBranch:   "main",
		Lane:         "frontend",
		HeadBranch:   "feat/ui",
		HeadSHA:      "sha-11",
		Title:        "UI change",
		State:        domain.StateWaitingCI,
	}); err != nil {
		t.Fatalf("expected concurrent active serial head in distinct lane to succeed, got %v", err)
	}

	// Duplicate active serial head in the SAME lane ("backend") MUST be rejected.
	if _, err := st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName: "acme/mono",
		PRNumber:     12,
		BaseBranch:   "main",
		Lane:         "backend",
		HeadBranch:   "feat/api-2",
		HeadSHA:      "sha-12",
		Title:        "Second API change",
		State:        domain.StateCheckingHead,
	}); !errors.Is(err, domain.ErrActiveHeadExists) {
		t.Fatalf("expected ErrActiveHeadExists for duplicate active serial head in same lane, got %v", err)
	}

	// Update lane and auto_resolve_count and verify terminal readback.
	item.Lane = domain.LaneShared
	item.AutoResolveCount = 2
	item.State = domain.StateEjected
	if err := st.UpdateQueueItem(ctx, item); err != nil {
		t.Fatalf("UpdateQueueItem: %v", err)
	}

	hist, total, err := st.ListTerminalQueueItems(ctx, store.HistoryFilter{RepoFullName: "acme/mono", Limit: 10})
	if err != nil || total != 1 || len(hist) != 1 {
		t.Fatalf("ListTerminalQueueItems: total=%d len=%d err=%v", total, len(hist), err)
	}
	if hist[0].Lane != domain.LaneShared || hist[0].AutoResolveCount != 2 {
		t.Fatalf("expected updated lane/auto_resolve_count in history, got %+v", hist[0])
	}
}

func TestMigration020BatchLaneIndexAllowsDisjointLanesAndRejectsDuplicate(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "batches_020.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	backendBatch, err := st.CreateBatch(ctx, domain.QueueBatch{
		RepoFullName:  "acme/mono",
		BaseBranch:    "main",
		Lane:          "backend",
		BaseSHA:       "base-1",
		TrainPosition: 0,
		BatchBranch:   "mq-batch-be",
		BatchPRNumber: 901,
		BatchHeadSHA:  "head-be",
		State:         domain.BatchWaitingCI,
		MemberPRs:     []int{1, 2},
	})
	if err != nil {
		t.Fatalf("CreateBatch backend: %v", err)
	}

	frontendBatch, err := st.CreateBatch(ctx, domain.QueueBatch{
		RepoFullName:  "acme/mono",
		BaseBranch:    "main",
		Lane:          "frontend",
		BaseSHA:       "base-1",
		TrainPosition: 0,
		BatchBranch:   "mq-batch-fe",
		BatchPRNumber: 902,
		BatchHeadSHA:  "head-fe",
		State:         domain.BatchWaitingCI,
		MemberPRs:     []int{3, 4},
	})
	if err != nil {
		t.Fatalf("expected concurrent active batch on same (repo, main, pos=0) in different lane to succeed, got %v", err)
	}

	// Duplicate active batch on the same (repo, main, lane="backend", train_position=0) MUST fail.
	if _, err := st.CreateBatch(ctx, domain.QueueBatch{
		RepoFullName:  "acme/mono",
		BaseBranch:    "main",
		Lane:          "backend",
		BaseSHA:       "base-1",
		TrainPosition: 0,
		BatchBranch:   "mq-batch-be-dup",
		BatchPRNumber: 903,
		BatchHeadSHA:  "head-be-dup",
		State:         domain.BatchBuilding,
		MemberPRs:     []int{5, 6},
	}); !errors.Is(err, domain.ErrActiveHeadExists) {
		t.Fatalf("expected ErrActiveHeadExists for duplicate active (repo, base, lane, pos=0), got %v", err)
	}

	active, err := st.ListActiveBatchesByRepo(ctx, "acme/mono")
	if err != nil || len(active) != 2 {
		t.Fatalf("ListActiveBatchesByRepo: len=%d err=%v", len(active), err)
	}
	lanes := map[string]string{active[0].ID: active[0].Lane, active[1].ID: active[1].Lane}
	if lanes[backendBatch.ID] != "backend" || lanes[frontendBatch.ID] != "frontend" {
		t.Fatalf("unexpected persisted batch lanes: %+v", lanes)
	}

	backendBatch.Lane = domain.LaneShared
	backendBatch.State = domain.BatchMerged
	if err := st.UpdateBatch(ctx, backendBatch); err != nil {
		t.Fatalf("UpdateBatch: %v", err)
	}
	all, err := st.ListBatchesSince(ctx, nil, "acme/mono")
	if err != nil || len(all) != 2 {
		t.Fatalf("ListBatchesSince: len=%d err=%v", len(all), err)
	}
	foundUpdated := false
	for _, b := range all {
		if b.ID == backendBatch.ID && b.Lane == domain.LaneShared {
			foundUpdated = true
		}
	}
	if !foundUpdated {
		t.Fatalf("expected updated batch lane persisted, got %+v", all)
	}
}
