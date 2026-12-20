package sqlite

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/businessid"
	"github.com/GeWuYou/mergerail/internal/domain"
	_ "modernc.org/sqlite"
)

func TestMigration013_UpgradesLegacy001Through012Database(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "legacy.db")

	seedLegacy012Database(ctx, t, dbPath)

	// Trigger migration 013 via Open().
	st, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open (applying migration 013): %v", err)
	}
	defer func() { _ = st.Close() }()

	assertMigration013BackupAndFKs(ctx, t, dbPath, st)
	assertMigration013TableUUIDs(ctx, t, st)
	alice, bob, sess61ID := assertMigration013ForeignKeyLinks(ctx, t, st)
	assertMigration013SecurityAudits(ctx, t, st, alice, bob, sess61ID)

	// 6. Post-migration store writes and queries work cleanly.
	now := time.Now().UTC()
	newItem, err := st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName: "acme/app", PRNumber: 9, Title: "Post-013 PR",
		BaseBranch: "main", HeadSHA: "h9", BaseSHA: "sha30", State: domain.StateQueued,
		EnqueuedAt: now, StateEnteredAt: now,
	})
	if err != nil || !businessid.Valid(newItem.ID) || newItem.BatchID != "" {
		t.Fatalf("post-migration UpsertQueueItem failed: %+v err=%v", newItem, err)
	}
}

func seedLegacy012Database(ctx context.Context, t *testing.T, dbPath string) {
	t.Helper()
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open legacy sqlite: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `PRAGMA foreign_keys = ON;`); err != nil {
		t.Fatalf("pragma foreign_keys: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}

	entries, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		t.Fatalf("read migrations: %v", err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") || entry.Name() == migration013Version {
			continue
		}
		sqlBytes, rErr := migrationsFS.ReadFile("migrations/" + entry.Name())
		if rErr != nil {
			t.Fatalf("read %s: %v", entry.Name(), rErr)
		}
		if _, err := rawDB.ExecContext(ctx, string(sqlBytes)); err != nil {
			t.Fatalf("apply %s: %v", entry.Name(), err)
		}
		if _, err := rawDB.ExecContext(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`,
			entry.Name(), "2025-12-01T00:00:00Z"); err != nil {
			t.Fatalf("record %s: %v", entry.Name(), err)
		}
	}

	// Seed linked legacy rows across all 9 entity tables, including 0-sentinels in all 4 nullable FKs.
	seedStmts := []string{
		`INSERT INTO users (id, username, display_name, source, external_id, role, disabled, created_at, updated_at) VALUES
			(1, 'alice', 'Alice', 'gitea_oauth', 'ext-1', 'admin', 0, '2025-10-01T10:00:00Z', '2025-10-01T10:00:00Z'),
			(2, 'bob', 'Bob', 'gitea_oauth', 'ext-2', 'operator', 0, '2025-10-02T10:00:00Z', '2025-10-02T10:00:00Z')`,
		`INSERT INTO api_tokens (id, user_id, name, token_hash, token_prefix, role, scopes_json, created_at) VALUES
			(10, 1, 'ci-bot', 'hash-tok-10', 'mrk_01234567', 'operator', '["queues.read"]', '2025-10-03T10:00:00Z')`,
		`INSERT INTO user_passkeys (id, user_id, name, credential_id, public_key, attestation_type, transports_json, backup_eligible, backup_state, sign_count, clone_warning, credential_json, created_at) VALUES
			(20, 1, 'TouchID', 'cred-20', X'010203', 'none', '["internal"]', 1, 1, 3, 0, '{}', '2025-10-04T10:00:00Z')`,
		`INSERT INTO queue_batches (id, repo_full_name, base_branch, batch_branch, batch_pr_number, batch_head_sha, base_sha, train_position, parent_batch_id, state, member_prs_json, member_commits_json, created_at, state_entered_at, updated_at) VALUES
			(30, 'acme/app', 'main', 'mq-batch-30', 100, 'sha30', 'base0', 0, 0, 'MERGED', '[1,2]', '{}', '2025-10-05T10:00:00Z', '2025-10-05T10:00:00Z', '2025-10-05T10:10:00Z'),
			(31, 'acme/app', 'main', 'mq-batch-31', 101, 'sha31', 'sha30', 1, 30, 'WAITING_CI', '[3]', '{}', '2025-10-05T10:15:00Z', '2025-10-05T10:15:00Z', '2025-10-05T10:15:00Z')`,
		`INSERT INTO queue_items (id, repo_full_name, pr_number, title, author, head_branch, base_branch, head_sha, base_sha, state, force_serial, batch_id, enqueued_at, state_entered_at, updated_at) VALUES
			(40, 'acme/app', 1, 'Serial PR', 'alice', 'f1', 'main', 'h1', 'base0', 'QUEUED', 0, 0, '2025-10-06T10:00:00Z', '2025-10-06T10:00:00Z', '2025-10-06T10:00:00Z'),
			(41, 'acme/app', 3, 'Batched PR', 'bob', 'f3', 'main', 'h3', 'sha30', 'WAITING_CI', 0, 31, '2025-10-06T11:00:00Z', '2025-10-06T11:00:00Z', '2025-10-06T11:00:00Z')`,
		`INSERT INTO audit_events (id, repo_full_name, pr_number, kind, message, created_at) VALUES
			(50, 'acme/app', 1, 'enqueued', 'PR #1 enqueued', '2025-10-07T10:00:00Z'),
			(51, 'acme/app', 3, 'enqueued', 'PR #3 enqueued', '2025-10-07T11:00:00Z')`,
		`INSERT INTO auth_sessions (id, family_id, user_id, token_hash, expires_at, rotated_from_id, created_at) VALUES
			(60, '550e8400-e29b-41d4-a716-446655440060', 1, 'sess-hash-60', '2026-10-08T10:00:00Z', 0, '2025-10-08T10:00:00Z'),
			(61, '550e8400-e29b-41d4-a716-446655440060', 1, 'sess-hash-61', '2026-10-09T10:00:00Z', 60, '2025-10-08T11:00:00Z')`,
		`INSERT INTO cli_auth_requests (id, user_code, device_code_hash, code_challenge, loopback_uri, client_name, status, approved_user_id, approved_role, expires_at, created_at) VALUES
			('550e8400-e29b-41d4-a716-446655440070', 'AAAA-1111', 'dev-h-1', 'chal-1', '', 'cli-pending', 'pending', 0, '', '2026-10-10T10:00:00Z', '2025-10-09T10:00:00Z'),
			('550e8400-e29b-41d4-a716-446655440071', 'BBBB-2222', 'dev-h-2', 'chal-2', 'http://127.0.0.1:41234/cb', 'cli-approved', 'approved', 2, 'operator', '2026-10-10T11:00:00Z', '2025-10-09T11:00:00Z')`,
		`INSERT INTO security_audit_logs (id, category, action, result, actor_type, actor_id, actor_name, target_type, target_id, created_at) VALUES
			(80, 'token', 'token.created', 'success', 'user', '1', 'alice', 'api_token', '10', '2025-10-10T10:00:00Z'),
			(81, 'passkey', 'passkey.registered', 'success', 'user', '1', 'alice', 'passkey', '20', '2025-10-10T11:00:00Z'),
			(82, 'user', 'user.updated', 'success', 'user', '1', 'alice', 'user', '2', '2025-10-10T12:00:00Z'),
			(83, 'auth', 'session.revoked', 'success', 'user', '1', 'alice', 'auth_session', '61', '2025-10-10T13:00:00Z')`,
	}
	for _, stmt := range seedStmts {
		if _, err := rawDB.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("seed statement failed: %v\nSQL: %s", err, stmt)
		}
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("close legacy db: %v", err)
	}
}

func assertMigration013BackupAndFKs(ctx context.Context, t *testing.T, dbPath string, st *Store) {
	t.Helper()
	// 1. Pre-013 backup exists and contains legacy integer rows.
	bakPath := dbPath + ".pre-013.bak"
	info, err := os.Stat(bakPath)
	if err != nil || info.Size() == 0 {
		t.Fatalf("expected non-empty pre-013 backup at %s, err=%v", bakPath, err)
	}
	bakDB, err := sql.Open("sqlite", bakPath)
	if err != nil {
		t.Fatalf("open backup db: %v", err)
	}
	var legacyUserID int64
	if err := bakDB.QueryRowContext(ctx, `SELECT id FROM users WHERE username = 'alice'`).Scan(&legacyUserID); err != nil || legacyUserID != 1 {
		t.Fatalf("expected legacy user id=1 in backup, got %d err=%v", legacyUserID, err)
	}
	_ = bakDB.Close()

	// 2. PRAGMA foreign_key_check must return 0 violations.
	fkRows, qErr := st.db.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if qErr != nil {
		t.Fatalf("PRAGMA foreign_key_check: %v", qErr)
	}
	defer func() { _ = fkRows.Close() }()
	if fkRows.Next() {
		t.Fatal("PRAGMA foreign_key_check reported foreign key violations after migration 013")
	}
}

func assertMigration013TableUUIDs(ctx context.Context, t *testing.T, st *Store) {
	t.Helper()
	// 3. Every entity table PK satisfies businessid.Valid.
	idQueries := map[string]string{
		"users":               `SELECT id FROM users ORDER BY created_at ASC`,
		"api_tokens":          `SELECT id FROM api_tokens ORDER BY created_at ASC`,
		"user_passkeys":       `SELECT id FROM user_passkeys ORDER BY created_at ASC`,
		"queue_batches":       `SELECT id FROM queue_batches ORDER BY created_at ASC`,
		"queue_items":         `SELECT id FROM queue_items ORDER BY enqueued_at ASC`,
		"audit_events":        `SELECT id FROM audit_events ORDER BY created_at ASC`,
		"security_audit_logs": `SELECT id FROM security_audit_logs ORDER BY created_at ASC`,
		"auth_sessions":       `SELECT id FROM auth_sessions ORDER BY created_at ASC`,
		"cli_auth_requests":   `SELECT id FROM cli_auth_requests ORDER BY created_at ASC`,
	}
	for tbl, q := range idQueries {
		assertMonotonicTableUUIDs(ctx, t, st, tbl, q)
	}
}

func assertMonotonicTableUUIDs(ctx context.Context, t *testing.T, st *Store, tbl, q string) {
	t.Helper()
	rows, qErr := st.db.QueryContext(ctx, q)
	if qErr != nil {
		t.Fatalf("query %s ids: %v", tbl, qErr)
	}
	defer func() { _ = rows.Close() }()
	var prev string
	var count int
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan %s id: %v", tbl, err)
		}
		if !businessid.Valid(id) {
			t.Fatalf("table %s has non-UUIDv7 id %q", tbl, id)
		}
		if prev != "" && id <= prev {
			t.Fatalf("table %s did not preserve chronological UUIDv7 order: %q <= %q", tbl, id, prev)
		}
		prev = id
		count++
	}
	if count == 0 {
		t.Fatalf("table %s unexpectedly empty after migration", tbl)
	}
}

func assertMigration013ForeignKeyLinks(ctx context.Context, t *testing.T, st *Store) (*domain.User, *domain.User, string) {
	t.Helper()
	// 4. Verify all 4 nullable FKs converted 0 -> NULL and preserved linked UUIDv7 references.
	users, err := st.ListUsers(ctx)
	if err != nil || len(users) != 2 {
		t.Fatalf("ListUsers after migration: %+v err=%v", users, err)
	}
	var alice, bob *domain.User
	for i := range users {
		switch users[i].Username {
		case "alice":
			alice = &users[i]
		case "bob":
			bob = &users[i]
		}
	}
	if alice == nil || !businessid.Valid(alice.ID) || bob == nil || !businessid.Valid(bob.ID) {
		t.Fatalf("expected alice & bob with UUIDv7 IDs, got alice=%+v bob=%+v", alice, bob)
	}

	batch31ID := assertBatchAndItemFKLinks(ctx, t, st)
	_ = batch31ID
	sess61ID := assertSessionAndCLIFKLinks(ctx, t, st, bob.ID)
	return alice, bob, sess61ID
}

func assertBatchAndItemFKLinks(ctx context.Context, t *testing.T, st *Store) string {
	t.Helper()
	var batch30ID, batch31ID string
	var parent30, parent31 sql.NullString
	if err := st.db.QueryRowContext(ctx, `SELECT id, parent_batch_id FROM queue_batches WHERE batch_pr_number = 100`).Scan(&batch30ID, &parent30); err != nil {
		t.Fatalf("query batch 30: %v", err)
	}
	if err := st.db.QueryRowContext(ctx, `SELECT id, parent_batch_id FROM queue_batches WHERE batch_pr_number = 101`).Scan(&batch31ID, &parent31); err != nil {
		t.Fatalf("query batch 31: %v", err)
	}
	if parent30.Valid || !parent31.Valid || parent31.String != batch30ID {
		t.Fatalf("unexpected parent_batch_id links: p30=%+v p31=%+v want=%s", parent30, parent31, batch30ID)
	}

	var item40Batch, item41Batch sql.NullString
	if err := st.db.QueryRowContext(ctx, `SELECT batch_id FROM queue_items WHERE pr_number = 1`).Scan(&item40Batch); err != nil {
		t.Fatalf("query item 1: %v", err)
	}
	if err := st.db.QueryRowContext(ctx, `SELECT batch_id FROM queue_items WHERE pr_number = 3`).Scan(&item41Batch); err != nil {
		t.Fatalf("query item 3: %v", err)
	}
	if item40Batch.Valid || !item41Batch.Valid || item41Batch.String != batch31ID {
		t.Fatalf("unexpected queue_items.batch_id links: pr1=%+v pr3=%+v want=%s", item40Batch, item41Batch, batch31ID)
	}
	return batch31ID
}

func assertSessionAndCLIFKLinks(ctx context.Context, t *testing.T, st *Store, bobID string) string {
	t.Helper()
	var sess60ID, sess61ID string
	var rot60, rot61 sql.NullString
	if err := st.db.QueryRowContext(ctx, `SELECT id, rotated_from_id FROM auth_sessions WHERE token_hash = 'sess-hash-60'`).Scan(&sess60ID, &rot60); err != nil {
		t.Fatalf("query sess 60: %v", err)
	}
	if err := st.db.QueryRowContext(ctx, `SELECT id, rotated_from_id FROM auth_sessions WHERE token_hash = 'sess-hash-61'`).Scan(&sess61ID, &rot61); err != nil {
		t.Fatalf("query sess 61: %v", err)
	}
	if rot60.Valid || !rot61.Valid || rot61.String != sess60ID {
		t.Fatalf("unexpected auth_sessions.rotated_from_id: s60=%+v s61=%+v want=%s", rot60, rot61, sess60ID)
	}

	var cliPendingUser, cliApprovedUser sql.NullString
	if err := st.db.QueryRowContext(ctx, `SELECT approved_user_id FROM cli_auth_requests WHERE user_code = 'AAAA-1111'`).Scan(&cliPendingUser); err != nil {
		t.Fatalf("query cli pending: %v", err)
	}
	if err := st.db.QueryRowContext(ctx, `SELECT approved_user_id FROM cli_auth_requests WHERE user_code = 'BBBB-2222'`).Scan(&cliApprovedUser); err != nil {
		t.Fatalf("query cli approved: %v", err)
	}
	if cliPendingUser.Valid || !cliApprovedUser.Valid || cliApprovedUser.String != bobID {
		t.Fatalf("unexpected cli_auth_requests.approved_user_id: pending=%+v approved=%+v want=%s", cliPendingUser, cliApprovedUser, bobID)
	}
	return sess61ID
}

func assertMigration013SecurityAudits(ctx context.Context, t *testing.T, st *Store, alice, bob *domain.User, sess61ID string) {
	t.Helper()
	// 5. Security audit logs remapped actor_id & target_id and kept append-only UPDATE trigger.
	tokens, err := st.ListAPITokens(ctx, alice.ID)
	if err != nil || len(tokens) != 1 {
		t.Fatalf("ListAPITokens: %+v err=%v", tokens, err)
	}
	passkeys, err := st.ListPasskeys(ctx, alice.ID)
	if err != nil || len(passkeys) != 1 {
		t.Fatalf("ListPasskeys: %+v err=%v", passkeys, err)
	}
	audits, total, err := st.ListSecurityAudits(ctx, domain.SecurityAuditFilter{Limit: 10})
	if err != nil || total != 4 || len(audits) != 4 {
		t.Fatalf("ListSecurityAudits: total=%d len=%d err=%v", total, len(audits), err)
	}
	byAction := map[string]domain.SecurityAuditLog{}
	for _, a := range audits {
		byAction[string(a.Action)] = a
		if a.ActorID != alice.ID {
			t.Fatalf("expected actor_id remapped to alice %s, got %q for %s", alice.ID, a.ActorID, a.Action)
		}
	}
	wantTargets := map[string]string{
		"token.created":      tokens[0].ID,
		"passkey.registered": passkeys[0].ID,
		"user.updated":       bob.ID,
		"session.revoked":    sess61ID,
	}
	for action, want := range wantTargets {
		if got := byAction[action].TargetID; got != want {
			t.Fatalf("expected %s target_id=%s, got %q", action, want, got)
		}
	}

	if _, err := st.db.ExecContext(ctx, `UPDATE security_audit_logs SET result = 'tampered' WHERE id = ?`, audits[0].ID); err == nil {
		t.Fatal("expected trg_sec_audit_no_update trigger to reject UPDATE on security_audit_logs")
	}
}
