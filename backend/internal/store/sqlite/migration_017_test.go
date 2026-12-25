package sqlite

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/store"
)

func TestMigration017IndexesAndQueryPlans(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "mig017.db")
	st, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	wantIndexes := []string{
		"idx_webhook_deliveries_repo_outcome_id",
		"idx_auth_sessions_active_family",
		"idx_auth_sessions_expires_at",
		"idx_auth_sessions_consumed_at",
		"idx_auth_sessions_rotated_from",
		"idx_queue_batches_parent",
		"idx_audit_events_kind_repo",
		"idx_queue_items_repo_nocase_state",
		"idx_queue_batches_repo_nocase_state",
		"idx_queue_items_terminal_completed",
	}
	for _, idx := range wantIndexes {
		var name string
		err := st.db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'index' AND name = ?`, idx).Scan(&name)
		if err != nil || name != idx {
			t.Fatalf("expected index %s to exist, got name=%q err=%v", idx, name, err)
		}
	}

	planQueries := []struct {
		name      string
		query     string
		args      []any
		wantIndex string
	}{
		{
			name:      "latest_accepted_webhook",
			query:     `EXPLAIN QUERY PLAN SELECT id FROM webhook_deliveries WHERE repo_full_name = ? COLLATE NOCASE AND outcome = 'accepted' ORDER BY id DESC LIMIT 1`,
			args:      []any{"Acme/App"},
			wantIndex: "idx_webhook_deliveries_repo_outcome_id",
		},
		{
			name:      "active_auth_session_family",
			query:     `EXPLAIN QUERY PLAN SELECT family_id FROM auth_sessions WHERE family_id = ? AND consumed_at = '' AND revoked_at = '' AND expires_at > ? ORDER BY id DESC LIMIT 1`,
			args:      []any{"fam-1", "2026-01-01T00:00:00Z"},
			wantIndex: "idx_auth_sessions_active_family",
		},
		{
			name:      "open_queue_items_by_repo_nocase",
			query:     `EXPLAIN QUERY PLAN SELECT id FROM queue_items WHERE repo_full_name = ? COLLATE NOCASE AND state IN ('QUEUED', 'WAITING_CI')`,
			args:      []any{"Acme/App"},
			wantIndex: "idx_queue_items_repo_nocase_state",
		},
		{
			name:      "active_batches_by_repo_nocase",
			query:     `EXPLAIN QUERY PLAN SELECT id FROM queue_batches WHERE repo_full_name = ? COLLATE NOCASE AND state IN ('BUILDING', 'WAITING_CI', 'MERGING')`,
			args:      []any{"Acme/App"},
			wantIndex: "idx_queue_batches_repo_nocase_state",
		},
		{
			name:      "completed_durations_partial_index",
			query:     `EXPLAIN QUERY PLAN SELECT state FROM queue_items WHERE state IN ('MERGED', 'EJECTED', 'REMOVED') AND completed_at != '' AND completed_at >= ?`,
			args:      []any{"2026-01-01T00:00:00Z"},
			wantIndex: "idx_queue_items_terminal_completed",
		},
	}

	for _, tc := range planQueries {
		t.Run(tc.name, func(t *testing.T) {
			rows, err := st.db.QueryContext(ctx, tc.query, tc.args...)
			if err != nil {
				t.Fatalf("explain %s: %v", tc.name, err)
			}
			defer func() { _ = rows.Close() }()
			var details []string
			for rows.Next() {
				var id, parent, notused int
				var detail string
				if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
					t.Fatalf("scan plan: %v", err)
				}
				details = append(details, detail)
			}
			joined := strings.Join(details, " | ")
			if !strings.Contains(joined, tc.wantIndex) {
				t.Fatalf("expected query plan for %s to use %s, got: %s", tc.name, tc.wantIndex, joined)
			}
		})
	}
}

func TestDeleteExpiredAuthSessionsPrunesConsumedWithFKIntact(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	user, err := st.UpsertUserByExternal(ctx, domain.User{
		Username:   "Alice",
		Source:     "gitea_oauth",
		ExternalID: "ext-alice",
		Role:       "admin",
	}, "viewer")
	if err != nil {
		t.Fatalf("UpsertUserByExternal: %v", err)
	}

	now := time.Now().UTC()
	longExpiry := now.Add(365 * 24 * time.Hour)

	// Create initial session and rotate it twice so s1 -> s2 -> s3.
	s1, err := st.CreateAuthSession(ctx, domain.AuthSession{
		FamilyID:    "fam-cli-1",
		UserID:      user.ID,
		TokenHash:   "hash-1",
		ExpiresAt:   longExpiry,
		SessionKind: "cli",
		CreatedAt:   now.Add(-60 * 24 * time.Hour),
	})
	if err != nil {
		t.Fatalf("CreateAuthSession: %v", err)
	}
	s2, _, err := st.RotateAuthSession(ctx, "hash-1", "hash-2", longExpiry, "cli", "127.0.0.1")
	if err != nil {
		t.Fatalf("RotateAuthSession 1->2: %v", err)
	}
	s3, _, err := st.RotateAuthSession(ctx, "hash-2", "hash-3", longExpiry, "cli", "127.0.0.1")
	if err != nil {
		t.Fatalf("RotateAuthSession 2->3: %v", err)
	}

	// Backdate s1's consumed_at beyond 14d cutoff, keep s2 recently consumed (2d ago), s3 still active.
	if _, err := st.db.ExecContext(ctx, `UPDATE auth_sessions SET consumed_at = ? WHERE id = ?`,
		formatTime(now.Add(-30*24*time.Hour)), s1.ID); err != nil {
		t.Fatalf("backdate s1: %v", err)
	}
	if _, err := st.db.ExecContext(ctx, `UPDATE auth_sessions SET consumed_at = ? WHERE id = ?`,
		formatTime(now.Add(-2*24*time.Hour)), s2.ID); err != nil {
		t.Fatalf("backdate s2: %v", err)
	}

	if err := st.DeleteExpiredAuthSessions(ctx, now.Add(-14*24*time.Hour)); err != nil {
		t.Fatalf("DeleteExpiredAuthSessions: %v", err)
	}

	// s1 must be pruned, s2 (recently consumed) and s3 (active) must remain.
	got1, err := st.FindAuthSessionByTokenHash(ctx, "hash-1")
	if err != nil || got1 != nil {
		t.Fatalf("expected old consumed s1 pruned, got=%+v err=%v", got1, err)
	}
	got2, err := st.FindAuthSessionByTokenHash(ctx, "hash-2")
	if err != nil || got2 == nil {
		t.Fatalf("expected recent consumed s2 retained, got=%+v err=%v", got2, err)
	}
	if got2.RotatedFromID != "" {
		t.Fatalf("expected s2.RotatedFromID cleared when s1 pruned, got %q", got2.RotatedFromID)
	}
	got3, err := st.FindAuthSessionByTokenHash(ctx, "hash-3")
	if err != nil || got3 == nil || got3.ID != s3.ID {
		t.Fatalf("expected active s3 retained, got=%+v err=%v", got3, err)
	}
}

func TestEnforceDBSizeCapPrunesSecurityAuditsAndStaleSessions(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "sizecap-sec.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	user, err := st.UpsertUserByExternal(ctx, domain.User{
		Username: "bob", Source: "manual", Role: "admin",
	}, "viewer")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	now := time.Now().UTC()
	oldTime := now.Add(-30 * 24 * time.Hour)
	recentTime := now.Add(-2 * 24 * time.Hour)
	payload := strings.Repeat("s", 1400)

	for i := 0; i < 160; i++ {
		if err := st.AppendSecurityAudit(ctx, domain.SecurityAuditLog{
			Category:  domain.AuditCategoryAuth,
			Action:    domain.AuditActionAdminTokenLogin,
			Result:    domain.AuditResultSuccess,
			ActorType: domain.AuditActorUser,
			ActorID:   user.ID,
			ActorName: user.Username,
			Summary:   payload,
			CreatedAt: oldTime.Add(time.Duration(i) * time.Second),
		}); err != nil {
			t.Fatalf("append old security audit: %v", err)
		}
	}
	if err := st.AppendSecurityAudit(ctx, domain.SecurityAuditLog{
		Category:  domain.AuditCategoryAuth,
		Action:    domain.AuditActionAdminTokenLogin,
		Result:    domain.AuditResultSuccess,
		ActorType: domain.AuditActorUser,
		ActorID:   user.ID,
		ActorName: user.Username,
		Summary:   "recent-sec-keep",
		CreatedAt: recentTime,
	}); err != nil {
		t.Fatalf("append recent security audit: %v", err)
	}

	// Add stale consumed session and active session.
	staleSess, err := st.CreateAuthSession(ctx, domain.AuthSession{
		FamilyID: "fam-cap", UserID: user.ID, TokenHash: "cap-old",
		ExpiresAt: now.Add(365 * 24 * time.Hour), CreatedAt: oldTime,
	})
	if err != nil {
		t.Fatalf("create stale session: %v", err)
	}
	activeSess, _, err := st.RotateAuthSession(ctx, "cap-old", "cap-active", now.Add(365*24*time.Hour), "ua", "127.0.0.1")
	if err != nil {
		t.Fatalf("rotate cap session: %v", err)
	}
	if _, err := st.db.ExecContext(ctx, `UPDATE auth_sessions SET consumed_at = ? WHERE id = ?`,
		formatTime(oldTime), staleSess.ID); err != nil {
		t.Fatalf("backdate stale session: %v", err)
	}

	res, err := st.EnforceDBSizeCap(ctx, 128*1024, now.Add(-7*24*time.Hour))
	if err != nil {
		t.Fatalf("EnforceDBSizeCap: %v", err)
	}
	if res.PrunedSecurityAudits != 160 {
		t.Fatalf("expected 160 security audits pruned, got %+v", res)
	}
	if res.PrunedAuthSessions != 1 {
		t.Fatalf("expected 1 stale auth session pruned, got %+v", res)
	}

	remainingAudits, total, err := st.ListSecurityAudits(ctx, domain.SecurityAuditFilter{Limit: 10})
	if err != nil || total != 1 || len(remainingAudits) != 1 || remainingAudits[0].Summary != "recent-sec-keep" {
		t.Fatalf("expected only recent security audit preserved, total=%d items=%+v err=%v", total, remainingAudits, err)
	}
	stillActive, err := st.FindAuthSessionByTokenHash(ctx, "cap-active")
	if err != nil || stillActive == nil || stillActive.ID != activeSess.ID {
		t.Fatalf("expected active session preserved, got=%+v err=%v", stillActive, err)
	}
}

func TestBackupQuickCheckAndSlimDurationsAndStorageStats(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "ops.db")
	st, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	now := time.Now().UTC()
	if _, err := st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName:   "Acme/App",
		PRNumber:       10,
		BaseBranch:     "main",
		HeadBranch:     "feat/10",
		HeadSHA:        "sha10",
		Title:          "Slim duration test",
		State:          domain.StateMerged,
		MergedByQueue:  true,
		EnqueuedAt:     now.Add(-120 * time.Second),
		PromotedAt:     now.Add(-90 * time.Second),
		CIStartedAt:    now.Add(-60 * time.Second),
		CompletedAt:    now,
		StateEnteredAt: now,
		UpdatedAt:      now,
	}); err != nil {
		t.Fatalf("UpsertQueueItem: %v", err)
	}

	// Verify case-insensitive NOCASE query finds Acme/App when queried as acme/app.
	since := now.Add(-24 * time.Hour)
	samples, err := st.ListCompletedDurationsSince(ctx, &since, "acme/app")
	if err != nil {
		t.Fatalf("ListCompletedDurationsSince: %v", err)
	}
	if len(samples) != 1 {
		t.Fatalf("expected 1 duration sample, got %d", len(samples))
	}
	if lead := samples[0].LeadTimeSec(); lead == nil || *lead != 120 {
		t.Fatalf("unexpected LeadTimeSec: %v", lead)
	}
	if wait := samples[0].WaitTimeSec(); wait == nil || *wait != 30 {
		t.Fatalf("unexpected WaitTimeSec: %v", wait)
	}
	if ci := samples[0].CITimeSec(); ci == nil || *ci != 60 {
		t.Fatalf("unexpected CITimeSec: %v", ci)
	}

	// StorageStats reports main DB bytes > 0.
	stats, err := st.StorageStats(ctx)
	if err != nil {
		t.Fatalf("StorageStats: %v", err)
	}
	if stats.DBBytes <= 0 || stats.WALBytes < 0 {
		t.Fatalf("unexpected StorageStats: %+v", stats)
	}

	// Valid backup passes PRAGMA quick_check.
	backupPath := filepath.Join(t.TempDir(), "verified-backup.db")
	if err := st.Backup(ctx, backupPath); err != nil {
		t.Fatalf("Backup: %v", err)
	}

	// Corrupt file fails verifyBackupIntegrity.
	corruptPath := filepath.Join(t.TempDir(), "corrupt.db")
	if err := os.WriteFile(corruptPath, []byte("not a valid sqlite database file"), 0o600); err != nil {
		t.Fatalf("write corrupt file: %v", err)
	}
	if err := verifyBackupIntegrity(ctx, corruptPath); err == nil {
		t.Fatal("expected verifyBackupIntegrity to fail on corrupt file")
	}

	// Verify case-insensitive NOCASE lookup on terminal history too.
	items, total, err := st.ListTerminalQueueItems(ctx, store.HistoryFilter{RepoFullName: "acme/app", Limit: 10})
	if err != nil || total != 1 || len(items) != 1 {
		t.Fatalf("expected case-insensitive terminal history match, total=%d len=%d err=%v", total, len(items), err)
	}
}
