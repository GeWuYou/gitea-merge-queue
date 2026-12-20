package sqlite

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/store"
)

func TestSystemSettingsCASAndPruneAuditEvents(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "settings.db")
	st, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	// Initially unseeded.
	got, err := st.GetSystemSettings(ctx)
	if err != nil {
		t.Fatalf("get unseeded settings: %v", err)
	}
	if got != nil {
		t.Fatalf("expected nil unseeded settings, got %+v", got)
	}

	// Seed version 1.
	def := domain.DefaultSystemSettings()
	seeded, err := st.UpsertSystemSettings(ctx, def, 0)
	if err != nil {
		t.Fatalf("seed settings: %v", err)
	}
	if seeded.Version != 1 {
		t.Fatalf("expected version 1, got %d", seeded.Version)
	}

	// CAS update v1 -> v2.
	next := seeded.Settings
	next.LogLevel = "debug"
	next.AuditRetentionDays = 180
	next.NotifyWebhookURL = "https://hooks.example.invalid/events"
	next.NotifyWebhookSecret = "test-hmac-key"
	updated, err := st.UpsertSystemSettings(ctx, next, 1)
	if err != nil {
		t.Fatalf("update settings: %v", err)
	}
	if updated.Version != 2 || updated.Settings.LogLevel != "debug" || updated.Settings.AuditRetentionDays != 180 {
		t.Fatalf("unexpected updated record: %+v", updated)
	}

	// Stale version fails with ErrVersionConflict.
	if _, err := st.UpsertSystemSettings(ctx, next, 1); !errors.Is(err, domain.ErrVersionConflict) {
		t.Fatalf("expected ErrVersionConflict, got %v", err)
	}

	// Rejects userinfo URL constructed programmatically (no credential literals).
	badURL := (&url.URL{
		Scheme: "https",
		User:   url.UserPassword("alice", "pw"),
		Host:   "hooks.example.invalid",
		Path:   "/notify",
	}).String()
	invalid := next
	invalid.NotifyWebhookURL = badURL
	if _, err := st.UpsertSystemSettings(ctx, invalid, 2); !errors.Is(err, domain.ErrInvalidPolicy) {
		t.Fatalf("expected ErrInvalidPolicy for userinfo url, got %v", err)
	}

	assertAuditEventPruning(ctx, t, st)
	assertSQLiteBackupRestore(ctx, t, st, dbPath)
}

func assertAuditEventPruning(ctx context.Context, t *testing.T, st *Store) {
	t.Helper()
	// Verify PruneAuditEvents removes only events older than cutoff.
	now := time.Now().UTC()
	if err := st.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName: "_system",
		Kind:         "old_event",
		Message:      "old",
		CreatedAt:    now.Add(-100 * 24 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName: "_system",
		Kind:         "recent_event",
		Message:      "recent",
		CreatedAt:    now.Add(-2 * 24 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.PruneAuditEvents(ctx, now.Add(-30*24*time.Hour)); err != nil {
		t.Fatalf("prune audit events: %v", err)
	}
	events, total, err := st.ListEvents(ctx, store.EventFilter{Limit: 10})
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	if total != 1 || len(events) != 1 || events[0].Kind != "recent_event" {
		t.Fatalf("expected only recent_event remaining, got total=%d events=%+v", total, events)
	}
}

func assertSQLiteBackupRestore(ctx context.Context, t *testing.T, st *Store, dbPath string) {
	t.Helper()
	// Backup creates a valid non-empty snapshot containing system_settings.
	backupPath := filepath.Join(filepath.Dir(dbPath), "backups", "manual.db")
	if err := st.Backup(ctx, backupPath); err != nil {
		t.Fatalf("backup failed: %v", err)
	}
	fi, err := os.Stat(backupPath)
	if err != nil || fi.Size() == 0 {
		t.Fatalf("expected non-empty backup file, err=%v size=%d", err, fi.Size())
	}
	backupStore, err := Open(ctx, backupPath)
	if err != nil {
		t.Fatalf("open backup db: %v", err)
	}
	defer func() { _ = backupStore.Close() }()
	restored, err := backupStore.GetSystemSettings(ctx)
	if err != nil || restored == nil || restored.Version != 2 {
		t.Fatalf("expected restored version 2, got %+v err=%v", restored, err)
	}
}
