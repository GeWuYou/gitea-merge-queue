package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/store"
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

func TestMigration002LegacyBackfillAndWebhookTelemetry(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "legacy.db")

	// Simulate an existing pre-002 database by applying only 001_init.sql and inserting legacy rows.
	raw001, err := migrationsFS.ReadFile("migrations/001_init.sql")
	if err != nil {
		t.Fatalf("read 001_init.sql: %v", err)
	}
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, string(raw001)); err != nil {
		t.Fatalf("exec 001: %v", err)
	}
	now := time.Now().UTC()
	ts := formatTime(now.Add(-2 * time.Hour))
	if _, err := rawDB.ExecContext(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES ('001_init.sql', ?)`, ts); err != nil {
		t.Fatalf("record 001: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO queue_items (
			repo_full_name, pr_number, base_branch, head_branch, head_sha, title, state,
			enqueued_at, state_entered_at, updated_at
		) VALUES ('gewuyou/CoreGrid', 374, 'main', 'feat/old', 'sha374', 'Legacy merged PR', 'MERGED', ?, ?, ?)`,
		formatTime(now.Add(-3*time.Hour)), ts, ts); err != nil {
		t.Fatalf("insert legacy queue_item: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO audit_events (repo_full_name, pr_number, kind, message, created_at)
		VALUES ('gewuyou/CoreGrid', 374, 'merged', 'Merged PR #374', ?)`, ts); err != nil {
		t.Fatalf("insert legacy merged event: %v", err)
	}
	_ = rawDB.Close()

	// Reopen via Store.Open() which must run 002_metrics_and_telemetry.sql and backfill legacy rows.
	st, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open migrated store: %v", err)
	}
	defer func() { _ = st.Close() }()

	hist, total, err := st.ListTerminalQueueItems(ctx, store.HistoryFilter{Limit: 10})
	if err != nil || total != 1 || len(hist) != 1 {
		t.Fatalf("expected 1 backfilled history item, got total=%d len=%d err=%v", total, len(hist), err)
	}
	if !hist[0].MergedByQueue || hist[0].CompletedAt.IsZero() {
		t.Fatalf("expected legacy PR #374 backfilled with MergedByQueue=true and CompletedAt set, got %+v", hist[0])
	}

	// Verify webhook telemetry append, stats windowing, and pruning.
	oldTime := now.Add(-40 * 24 * time.Hour)
	recentTime := now.Add(-10 * time.Minute)
	if err := st.AppendWebhookDelivery(ctx, domain.WebhookDelivery{
		Event: "push", RepoFullName: "gewuyou/CoreGrid", Outcome: "accepted", Message: "old", CreatedAt: oldTime,
	}); err != nil {
		t.Fatalf("append old webhook: %v", err)
	}
	if err := st.AppendWebhookDelivery(ctx, domain.WebhookDelivery{
		Event: "pull_request", Action: "opened", RepoFullName: "gewuyou/CoreGrid", Outcome: "accepted", Message: "ok", CreatedAt: recentTime,
	}); err != nil {
		t.Fatalf("append recent webhook: %v", err)
	}
	if err := st.AppendWebhookDelivery(ctx, domain.WebhookDelivery{
		Event: "pull_request", Outcome: "invalid_signature", Message: "bad sig", CreatedAt: recentTime.Add(time.Minute),
	}); err != nil {
		t.Fatalf("append invalid_sig webhook: %v", err)
	}

	ws, err := st.GetWebhookStats(ctx, now.Add(-24*time.Hour))
	if err != nil {
		t.Fatalf("get webhook stats: %v", err)
	}
	if ws.Received != 2 || ws.Accepted != 1 || ws.InvalidSig != 1 || ws.LastOutcome != "invalid_signature" {
		t.Fatalf("unexpected webhook stats: %+v", ws)
	}

	if err := st.PruneWebhookDeliveries(ctx, now.Add(-30*24*time.Hour)); err != nil {
		t.Fatalf("prune webhook deliveries: %v", err)
	}
	counts, err := st.CountWebhookDeliveriesByOutcome(ctx)
	if err != nil || counts["accepted"] != 1 || counts["invalid_signature"] != 1 {
		t.Fatalf("expected pruned counts accepted=1 invalid_signature=1, got %+v err=%v", counts, err)
	}
}

func mustCreatePasskeyTestUser(ctx context.Context, t *testing.T, st *Store, username, displayName, extID, role string) domain.User {
	t.Helper()
	u, err := st.UpsertUserByExternal(ctx, domain.User{
		Username:    username,
		DisplayName: displayName,
		Source:      "gitea_oauth",
		ExternalID:  extID,
	}, role)
	if err != nil {
		t.Fatalf("create %s: %v", username, err)
	}
	return u
}

func assertPasskeyCount(ctx context.Context, t *testing.T, st *Store, want int) {
	t.Helper()
	if cnt, err := st.CountPasskeys(ctx); err != nil || cnt != want {
		t.Fatalf("expected %d passkeys, got cnt=%d err=%v", want, cnt, err)
	}
}

func TestPasskeyCRUDAndOwnershipIsolation(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "passkeys.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = st.Close() }()

	alice := mustCreatePasskeyTestUser(ctx, t, st, "alice", "Alice", "101", "admin")
	bob := mustCreatePasskeyTestUser(ctx, t, st, "bob", "Bob", "102", "viewer")

	assertPasskeyCount(ctx, t, st, 0)

	pk, err := st.CreatePasskey(ctx, domain.PasskeyCredential{
		UserID:          alice.ID,
		Username:        alice.Username,
		Name:            "Workstation Key",
		CredentialID:    "cred-abc-123",
		PublicKey:       []byte{1, 2, 3, 4},
		AttestationType: "none",
		Transports:      []string{"internal", "hybrid"},
		BackupEligible:  true,
		BackupState:     true,
		CredentialJSON:  `{"ID":"Y3JlZC1hYmMtMTIz"}`,
	})
	if err != nil || pk.ID == "" {
		t.Fatalf("CreatePasskey: %+v err=%v", pk, err)
	}

	assertPasskeyCount(ctx, t, st, 1)
	fetched, err := st.GetPasskeyByCredentialID(ctx, "cred-abc-123")
	if err != nil || fetched == nil || fetched.Username != "alice" || !fetched.BackupState {
		t.Fatalf("GetPasskeyByCredentialID: %+v err=%v", fetched, err)
	}

	// Bob (non-admin) cannot rename or delete Alice's passkey.
	if _, err := st.RenamePasskey(ctx, pk.ID, bob.ID, false, "Hijacked"); err == nil {
		t.Fatal("expected non-owner rename to fail")
	}
	if err := st.DeletePasskey(ctx, pk.ID, bob.ID, false); err == nil {
		t.Fatal("expected non-owner delete to fail")
	}

	// Alice can rename her own passkey.
	renamed, err := st.RenamePasskey(ctx, pk.ID, alice.ID, false, "Laptop Touch ID")
	if err != nil || renamed.Name != "Laptop Touch ID" {
		t.Fatalf("RenamePasskey: %+v err=%v", renamed, err)
	}

	// Usage update records sign_count and last_used_at.
	usedAt := time.Now().UTC().Truncate(time.Second)
	if err := st.UpdatePasskeyUsage(ctx, pk.ID, 7, true, true, false, `{"updated":true}`, usedAt); err != nil {
		t.Fatalf("UpdatePasskeyUsage: %v", err)
	}
	all, err := st.ListPasskeys(ctx, "")
	if err != nil || len(all) != 1 || all[0].SignCount != 7 || all[0].LastUsedAt == nil {
		t.Fatalf("ListPasskeys after usage update: %+v err=%v", all, err)
	}

	// Admin (allowAny=true) can delete.
	if err := st.DeletePasskey(ctx, pk.ID, bob.ID, true); err != nil {
		t.Fatalf("admin DeletePasskey: %v", err)
	}
	assertPasskeyCount(ctx, t, st, 0)
}

func TestUpsertKnownRepoTrackingChangeIgnoresLastSeenOnlyUpdates(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "known-repos.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = st.Close() }()

	t0 := time.Date(2026, 12, 20, 1, 0, 0, 0, time.UTC)
	repo := domain.KnownRepo{
		FullName:          "acme/app",
		DefaultBranch:     "main",
		DefaultMergeStyle: "merge",
		HTMLURL:           "https://forge.example/acme/app",
		LastSeenAt:        t0,
	}

	changed, err := st.UpsertKnownRepoTrackingChange(ctx, repo)
	if err != nil || !changed {
		t.Fatalf("first insert: changed=%v err=%v, want true, nil", changed, err)
	}

	// Updating only LastSeenAt must not report metadata change.
	repo.LastSeenAt = t0.Add(5 * time.Minute)
	changed, err = st.UpsertKnownRepoTrackingChange(ctx, repo)
	if err != nil || changed {
		t.Fatalf("last_seen_at-only update: changed=%v err=%v, want false, nil", changed, err)
	}

	// Changing default_branch must report metadata change.
	repo.DefaultBranch = "trunk"
	repo.LastSeenAt = t0.Add(10 * time.Minute)
	changed, err = st.UpsertKnownRepoTrackingChange(ctx, repo)
	if err != nil || !changed {
		t.Fatalf("default_branch change: changed=%v err=%v, want true, nil", changed, err)
	}

	// Repeating unchanged trunk metadata must report false.
	repo.LastSeenAt = t0.Add(15 * time.Minute)
	changed, err = st.UpsertKnownRepoTrackingChange(ctx, repo)
	if err != nil || changed {
		t.Fatalf("unchanged repeat: changed=%v err=%v, want false, nil", changed, err)
	}

	// Changing default_merge_style or html_url must report true.
	repo.DefaultMergeStyle = "squash"
	changed, err = st.UpsertKnownRepoTrackingChange(ctx, repo)
	if err != nil || !changed {
		t.Fatalf("default_merge_style change: changed=%v err=%v, want true, nil", changed, err)
	}
	repo.HTMLURL = "https://forge.example/acme/app-renamed"
	changed, err = st.UpsertKnownRepoTrackingChange(ctx, repo)
	if err != nil || !changed {
		t.Fatalf("html_url change: changed=%v err=%v, want true, nil", changed, err)
	}
}

func TestSpeculativeTrainBatchPositionsAndListBatchesSince(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "train.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = st.Close() }()

	t0 := time.Now().UTC().Add(-2 * time.Hour)
	b0, err := st.CreateBatch(ctx, domain.QueueBatch{
		RepoFullName:  "acme/app",
		BaseBranch:    "main",
		BaseSHA:       "main-0",
		TrainPosition: 0,
		BatchBranch:   "mq-batch-1",
		BatchHeadSHA:  "s0",
		State:         domain.BatchWaitingCI,
		MemberPRs:     []int{1, 2},
		CreatedAt:     t0,
	})
	if err != nil {
		t.Fatalf("create train pos 0: %v", err)
	}

	// Duplicate train_position=0 on same branch must be rejected.
	if _, err := st.CreateBatch(ctx, domain.QueueBatch{
		RepoFullName:  "acme/app",
		BaseBranch:    "main",
		BaseSHA:       "main-0",
		TrainPosition: 0,
		State:         domain.BatchBuilding,
		MemberPRs:     []int{3},
	}); !errors.Is(err, domain.ErrActiveHeadExists) {
		t.Fatalf("expected ErrActiveHeadExists for duplicate train_position=0, got %v", err)
	}

	// Trailing slot at train_position=1 referencing b0 is allowed simultaneously.
	b1, err := st.CreateBatch(ctx, domain.QueueBatch{
		RepoFullName:  "acme/app",
		BaseBranch:    "main",
		BaseSHA:       "s0",
		ParentBatchID: b0.ID,
		TrainPosition: 1,
		BatchBranch:   "mq-batch-2",
		BatchHeadSHA:  "s1",
		State:         domain.BatchWaitingCI,
		MemberPRs:     []int{3},
		CreatedAt:     t0.Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("create train pos 1: %v", err)
	}

	active, err := st.ListActiveBatchesByRepo(ctx, "acme/app")
	if err != nil || len(active) != 2 || active[0].ID != b0.ID || active[1].ID != b1.ID || active[1].ParentBatchID != b0.ID || active[1].TrainPosition != 1 {
		t.Fatalf("unexpected active train order/fields: %+v err=%v", active, err)
	}

	// ListBatchesSince filters by created_at and repo.
	since := t0.Add(30 * time.Minute)
	recent, err := st.ListBatchesSince(ctx, &since, "acme/app")
	if err != nil || len(recent) != 1 || recent[0].ID != b1.ID {
		t.Fatalf("expected only b1 since cutoff, got %+v err=%v", recent, err)
	}
	other, err := st.ListBatchesSince(ctx, nil, "other/repo")
	if err != nil || len(other) != 0 {
		t.Fatalf("expected 0 batches for other/repo, got %+v err=%v", other, err)
	}
}
