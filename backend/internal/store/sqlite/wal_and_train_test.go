package sqlite

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/GeWuYou/mergerail/internal/domain"
)

func TestBatchInitialTrainPositionImmutableAndCheckpointWAL(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "mergerail.db")
	st, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	parent, err := st.CreateBatch(ctx, domain.QueueBatch{
		RepoFullName:         "acme/app",
		BaseBranch:           "main",
		BaseSHA:              "sha-base",
		TrainPosition:        0,
		InitialTrainPosition: 0,
		BatchBranch:          "mq-batch/parent",
		State:                domain.BatchWaitingCI,
		MemberPRs:            []int{41},
	})
	if err != nil {
		t.Fatalf("CreateBatch parent: %v", err)
	}

	created, err := st.CreateBatch(ctx, domain.QueueBatch{
		RepoFullName:         "acme/app",
		BaseBranch:           "main",
		BaseSHA:              "sha-parent-head",
		ParentBatchID:        parent.ID,
		TrainPosition:        1,
		InitialTrainPosition: 1,
		BatchBranch:          "mq-batch/child",
		State:                domain.BatchWaitingCI,
		MemberPRs:            []int{42},
	})
	if err != nil {
		t.Fatalf("CreateBatch child: %v", err)
	}

	// Mark parent terminal and simulate train promotion resetting child position and clearing parent link.
	parent.State = domain.BatchMerged
	if err := st.UpdateBatch(ctx, parent); err != nil {
		t.Fatalf("UpdateBatch parent: %v", err)
	}
	created.TrainPosition = 0
	created.ParentBatchID = ""
	created.InitialTrainPosition = 99 // Must NOT overwrite immutable DB column.
	if err := st.UpdateBatch(ctx, created); err != nil {
		t.Fatalf("UpdateBatch child: %v", err)
	}

	got, err := st.GetActiveBatch(ctx, "acme/app", "main")
	if err != nil || got == nil {
		t.Fatalf("GetActiveBatch: got=%v err=%v", got, err)
	}
	if got.TrainPosition != 0 {
		t.Fatalf("expected updated TrainPosition=0, got %d", got.TrainPosition)
	}
	if got.InitialTrainPosition != 1 {
		t.Fatalf("expected immutable InitialTrainPosition=1, got %d", got.InitialTrainPosition)
	}

	if err := st.CheckpointWAL(ctx); err != nil {
		t.Fatalf("CheckpointWAL: %v", err)
	}
}
