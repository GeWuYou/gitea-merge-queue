package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/GeWuYou/gitea-merge-queue/internal/domain"
)

func TestStoreSingleActiveHeadConstraintAndPolicyCAS(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	s, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = s.Close() }()

	// Seed and verify CAS version conflict on GlobalPolicy.
	if err := s.SeedGlobalPolicy(ctx, domain.DefaultGlobalPolicy()); err != nil {
		t.Fatalf("seed global policy: %v", err)
	}
	gp, err := s.GetGlobalPolicy(ctx)
	if err != nil || gp.Version != 1 {
		t.Fatalf("expected version 1, got %+v err=%v", gp, err)
	}
	gp.DryRun = false
	updated, err := s.SaveGlobalPolicy(ctx, gp, 1)
	if err != nil || updated.Version != 2 || updated.DryRun {
		t.Fatalf("save global policy failed: %+v err=%v", updated, err)
	}
	if _, err := s.SaveGlobalPolicy(ctx, gp, 1); !errors.Is(err, domain.ErrVersionConflict) {
		t.Fatalf("expected ErrVersionConflict, got %v", err)
	}

	// Verify single active head constraint per (repo, base_branch).
	now := time.Now().UTC()
	item1, err := s.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName:   "gewuyou/CoreGrid",
		PRNumber:       101,
		BaseBranch:     "main",
		HeadBranch:     "feat/a",
		HeadSHA:        "aaa",
		Title:          "PR A",
		State:          domain.StateWaitingCI,
		PriorityWeight: 50,
		EnqueuedAt:     now,
	})
	if err != nil {
		t.Fatalf("insert active item 1: %v", err)
	}
	_, err = s.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName:   "gewuyou/CoreGrid",
		PRNumber:       102,
		BaseBranch:     "main",
		HeadBranch:     "feat/b",
		HeadSHA:        "bbb",
		Title:          "PR B",
		State:          domain.StateUpdating,
		PriorityWeight: 50,
		EnqueuedAt:     now.Add(time.Second),
	})
	if !errors.Is(err, domain.ErrActiveHeadExists) {
		t.Fatalf("expected ErrActiveHeadExists, got %v", err)
	}

	// Queued item is allowed alongside active head.
	item2, err := s.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName:   "gewuyou/CoreGrid",
		PRNumber:       102,
		BaseBranch:     "main",
		HeadBranch:     "feat/b",
		HeadSHA:        "bbb",
		Title:          "PR B",
		State:          domain.StateQueued,
		PriorityWeight: 10,
		EnqueuedAt:     now.Add(time.Second),
	})
	if err != nil {
		t.Fatalf("insert queued item 2: %v", err)
	}

	// Transition item1 to MERGED frees the active slot for item2.
	item1.State = domain.StateMerged
	if err := s.UpdateQueueItem(ctx, item1); err != nil {
		t.Fatalf("merge item 1: %v", err)
	}
	item2.State = domain.StateCheckingHead
	if err := s.UpdateQueueItem(ctx, item2); err != nil {
		t.Fatalf("promote item 2 after merge: %v", err)
	}

	// Verify WAL-safe VACUUM INTO hot backup.
	backupPath := filepath.Join(t.TempDir(), "backups", "snapshot.db")
	if err := s.Backup(ctx, backupPath); err != nil {
		t.Fatalf("backup sqlite: %v", err)
	}
	backedUp, err := Open(ctx, backupPath)
	if err != nil {
		t.Fatalf("open backed up sqlite: %v", err)
	}
	defer func() { _ = backedUp.Close() }()
	restoredPolicy, err := backedUp.GetGlobalPolicy(ctx)
	if err != nil || restoredPolicy.Version != 2 || restoredPolicy.DryRun {
		t.Fatalf("expected restored policy v2 DryRun=false, got %+v err=%v", restoredPolicy, err)
	}
}
