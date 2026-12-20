package sqlite

import (
	"context"
	"database/sql"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/store"
)

func TestMigration011BackfillAndAppendOnlyTrigger(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "migration011.db")

	seedMigration010Database(ctx, t, dbPath)

	// Re-open through Store.Open so migration 011 runs cleanly.
	st, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Store.Open with migration 011: %v", err)
	}
	defer func() { _ = st.Close() }()

	// audit_events must retain ONLY pure queue transitions.
	queueEvents, totalEvents, err := st.ListEvents(ctx, store.EventFilter{Limit: 50})
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	if totalEvents != 1 || len(queueEvents) != 1 || queueEvents[0].Kind != "enqueued" {
		t.Fatalf("expected only 1 enqueued queue event, got total=%d events=%+v", totalEvents, queueEvents)
	}

	assertMigration011SecurityAudits(ctx, t, st)
}

func seedMigration010Database(ctx context.Context, t *testing.T, dbPath string) {
	t.Helper()
	// Seed a database at migration 010 (before 011_split_queue_and_security_audit.sql).
	db, err := sql.Open("sqlite", dbPath+"?_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)")
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	now := time.Now().UTC().Truncate(time.Second)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") || entry.Name() >= "011_" {
			continue
		}
		raw, err := migrationsFS.ReadFile("migrations/" + entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, string(raw)); err != nil {
			t.Fatalf("apply %s: %v", entry.Name(), err)
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`, entry.Name(), formatTime(now)); err != nil {
			t.Fatal(err)
		}
	}

	// Seed mixed rows into audit_events (queue event + legacy security/admin events).
	seed := []struct {
		repo, kind, actor, msg string
	}{
		{"acme/app", "enqueued", "", "Enqueued PR #10"},
		{"_system", "auth_login", "alice", "Signed in via Gitea OAuth2 (admin)"},
		{"_system", "auth_login", "admin", "Signed in via MERGERAIL_ADMIN_TOKEN"},
		{"_system", "cli_auth_denied", "alice", "Denied CLI authorization request"},
		{"acme/app", "repo_paused", "bob", "Paused repository merge queue"},
	}
	for i, row := range seed {
		ts := formatTime(now.Add(time.Duration(i) * time.Second))
		if _, err := db.ExecContext(ctx, `
			INSERT INTO audit_events (repo_full_name, pr_number, kind, from_state, to_state, head_sha, actor, message, details_json, created_at)
			VALUES (?, ?, ?, '', '', '', ?, ?, '{}', ?)`,
			row.repo, i, row.kind, row.actor, row.msg, ts); err != nil {
			t.Fatalf("seed row %d: %v", i, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

func assertMigration011SecurityAudits(ctx context.Context, t *testing.T, st *Store) {
	t.Helper()
	// security_audit_logs must receive all 4 migrated rows with normalized actions & results.
	audits, totalAudits, err := st.ListSecurityAudits(ctx, domain.SecurityAuditFilter{Limit: 50})
	if err != nil {
		t.Fatalf("ListSecurityAudits: %v", err)
	}
	if totalAudits != 4 || len(audits) != 4 {
		t.Fatalf("expected 4 backfilled security audits, got total=%d items=%+v", totalAudits, audits)
	}
	byAction := make(map[domain.SecurityAuditAction]domain.SecurityAuditLog, len(audits))
	for _, rec := range audits {
		byAction[rec.Action] = rec
	}
	if rec, ok := byAction[domain.AuditActionOAuthLogin]; !ok || rec.Category != domain.AuditCategoryAuth || rec.ActorName != "alice" || rec.Result != domain.AuditResultSuccess {
		t.Fatalf("unexpected oauth_login backfill: %+v", rec)
	}
	if rec, ok := byAction[domain.AuditActionAdminTokenLogin]; !ok || rec.ActorName != "admin" {
		t.Fatalf("unexpected admin_token_login backfill: %+v", rec)
	}
	if rec, ok := byAction[domain.AuditActionCLIDenied]; !ok || rec.Result != domain.AuditResultDenied {
		t.Fatalf("expected cli_denied result=denied, got %+v", rec)
	}
	if rec, ok := byAction[domain.AuditActionRepoPaused]; !ok || rec.Category != domain.AuditCategoryRepo || rec.TargetID != "acme/app" {
		t.Fatalf("unexpected repo.paused backfill: %+v", rec)
	}

	// Append-only trigger trg_sec_audit_no_update must abort any UPDATE.
	_, err = st.db.ExecContext(ctx, `UPDATE security_audit_logs SET summary = 'tampered' WHERE id = ?`, audits[0].ID)
	if err == nil || !strings.Contains(err.Error(), "security_audit_logs is append-only") {
		t.Fatalf("expected append-only trigger abort on UPDATE, got err=%v", err)
	}
}

func TestSecurityAuditFiltersAndEventQueriesAndEjectedCounts(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "filters.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	base := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	seedAndAssertSecurityAuditFilters(ctx, t, st, base)
	assertEventQueriesAndEjectedCounts(ctx, t, st, base)
}

func seedAndAssertSecurityAuditFilters(ctx context.Context, t *testing.T, st *Store, base time.Time) {
	t.Helper()
	entries := []domain.SecurityAuditLog{
		{
			Category: domain.AuditCategoryAuth, Action: domain.AuditActionOAuthLogin,
			Result: domain.AuditResultSuccess, ActorType: domain.AuditActorUser, ActorID: "1", ActorName: "Alice",
			TargetType: "session", TargetID: "fam-1", IPAddress: "10.0.0.1", RequestID: "req-1",
			Summary: "Alice signed in via Gitea", MetadataJSON: `{"role":"admin"}`, CreatedAt: base,
		},
		{
			Category: domain.AuditCategoryAuth, Action: domain.AuditActionTokenReplayRevoked,
			Result: domain.AuditResultDenied, ActorType: domain.AuditActorSystem,
			TargetType: "session", TargetID: "fam-2", IPAddress: "10.0.0.2", RequestID: "req-2",
			Summary: "Revoked replayed session", MetadataJSON: `{"session_kind":"web"}`, CreatedAt: base.Add(1 * time.Hour),
		},
		{
			Category: domain.AuditCategoryPolicy, Action: domain.AuditActionPolicyGlobalUpdated,
			Result: domain.AuditResultSuccess, ActorType: domain.AuditActorAPIToken, ActorID: "2", ActorName: "ci-bot",
			TargetType: "policy", TargetID: "global", IPAddress: "10.0.0.3", RequestID: "req-3",
			Summary: "Updated global policy v2", MetadataJSON: `{"version":2}`, CreatedAt: base.Add(2 * time.Hour),
		},
	}
	for _, e := range entries {
		if err := st.AppendSecurityAudit(ctx, e); err != nil {
			t.Fatalf("AppendSecurityAudit: %v", err)
		}
	}

	got, total, err := st.ListSecurityAudits(ctx, domain.SecurityAuditFilter{Category: "auth"})
	if err != nil || total != 2 || len(got) != 2 {
		t.Fatalf("category=auth expected 2, got total=%d len=%d err=%v", total, len(got), err)
	}
	got, total, err = st.ListSecurityAudits(ctx, domain.SecurityAuditFilter{Action: "auth.token_replay_revoked", Result: "denied"})
	if err != nil || total != 1 || got[0].RequestID != "req-2" {
		t.Fatalf("action+result filter failed: total=%d got=%+v err=%v", total, got, err)
	}
	got, total, err = st.ListSecurityAudits(ctx, domain.SecurityAuditFilter{Actor: "alice"})
	if err != nil || total != 1 || got[0].ActorName != "Alice" {
		t.Fatalf("actor filter failed: total=%d got=%+v err=%v", total, got, err)
	}
	since := base.Add(30 * time.Minute)
	until := base.Add(90 * time.Minute)
	got, total, err = st.ListSecurityAudits(ctx, domain.SecurityAuditFilter{Query: "replayed", Since: &since, Until: &until})
	if err != nil || total != 1 || got[0].Action != domain.AuditActionTokenReplayRevoked {
		t.Fatalf("query+window filter failed: total=%d got=%+v err=%v", total, got, err)
	}
	if err := st.PruneSecurityAudits(ctx, base.Add(90*time.Minute)); err != nil {
		t.Fatalf("PruneSecurityAudits: %v", err)
	}
	got, total, err = st.ListSecurityAudits(ctx, domain.SecurityAuditFilter{})
	if err != nil || total != 1 || got[0].Action != domain.AuditActionPolicyGlobalUpdated {
		t.Fatalf("expected 1 record remaining after prune, got total=%d got=%+v err=%v", total, got, err)
	}
}

func assertEventQueriesAndEjectedCounts(ctx context.Context, t *testing.T, st *Store, base time.Time) {
	t.Helper()
	// ListEvents: exact match with "/", substring match without "/", and since/until bounds.
	_ = st.AppendEvent(ctx, domain.AuditEvent{RepoFullName: "GeWuYou/CoreGrid", PRNumber: 1, Kind: "enqueued", Message: "a", CreatedAt: base})
	_ = st.AppendEvent(ctx, domain.AuditEvent{RepoFullName: "GeWuYou/MergeRail", PRNumber: 2, Kind: "merged", Message: "b", CreatedAt: base.Add(2 * time.Hour)})

	evs, evTotal, err := st.ListEvents(ctx, store.EventFilter{RepoFullName: "gewuyou/coregrid"})
	if err != nil || evTotal != 1 || evs[0].PRNumber != 1 {
		t.Fatalf("exact repo match failed: total=%d evs=%+v err=%v", evTotal, evs, err)
	}
	evs, evTotal, err = st.ListEvents(ctx, store.EventFilter{RepoFullName: "rail"})
	if err != nil || evTotal != 1 || evs[0].PRNumber != 2 {
		t.Fatalf("substring repo match failed: total=%d evs=%+v err=%v", evTotal, evs, err)
	}
	evSince := base.Add(time.Hour)
	evs, evTotal, err = st.ListEvents(ctx, store.EventFilter{Since: &evSince})
	if err != nil || evTotal != 1 || evs[0].PRNumber != 2 {
		t.Fatalf("since filter failed: total=%d evs=%+v err=%v", evTotal, evs, err)
	}

	// CountEjectedByCategory aggregates structured and legacy empty-category rows via SQL GROUP BY.
	_, _ = st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName: "acme/app", PRNumber: 10, BaseBranch: "main", HeadBranch: "f1", HeadSHA: "aaa",
		Title: "PR 10", State: domain.StateEjected, EjectCategory: domain.EjectCIFailed,
		EnqueuedAt: base, StateEnteredAt: base, UpdatedAt: base, CompletedAt: base,
	})
	_, _ = st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName: "acme/app", PRNumber: 11, BaseBranch: "main", HeadBranch: "f2", HeadSHA: "bbb",
		Title: "PR 11", State: domain.StateEjected, LastError: "Merge conflict against main",
		EnqueuedAt: base, StateEnteredAt: base, UpdatedAt: base, CompletedAt: base,
	})
	counts, err := st.CountEjectedByCategory(ctx)
	if err != nil {
		t.Fatalf("CountEjectedByCategory: %v", err)
	}
	if counts[domain.EjectCIFailed] != 1 || counts[domain.EjectConflict] != 1 {
		t.Fatalf("unexpected ejected counts: %+v", counts)
	}
}
