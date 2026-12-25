package backupfile

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func createValidSQLiteFile(t *testing.T, path, marker string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open sqlite %s: %v", path, err)
	}
	if _, err := db.Exec(`CREATE TABLE kv (k TEXT PRIMARY KEY, v TEXT NOT NULL); INSERT INTO kv (k, v) VALUES ('marker', ?)`, marker); err != nil {
		_ = db.Close()
		t.Fatalf("seed sqlite %s: %v", path, err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close sqlite %s: %v", path, err)
	}
}

func readSQLiteMarker(t *testing.T, path string) string {
	t.Helper()
	db, err := sql.Open("sqlite", path+"?mode=ro&_pragma=query_only(ON)")
	if err != nil {
		t.Fatalf("open sqlite %s: %v", path, err)
	}
	defer func() { _ = db.Close() }()
	var v string
	if err := db.QueryRow(`SELECT v FROM kv WHERE k = 'marker'`).Scan(&v); err != nil {
		t.Fatalf("query marker in %s: %v", path, err)
	}
	return v
}

func TestListBackupsClassificationSortingAndQuickCheck(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	setTime := func(name string, offset time.Duration) {
		t.Helper()
		mt := base.Add(offset)
		if err := os.Chtimes(filepath.Join(dir, name), mt, mt); err != nil {
			t.Fatalf("chtimes %s: %v", name, err)
		}
	}

	createValidSQLiteFile(t, filepath.Join(dir, "mergerail-backup-20261225.db"), "manual")
	setTime("mergerail-backup-20261225.db", 4*time.Hour)

	createValidSQLiteFile(t, filepath.Join(dir, "pre-update-v1.sqlite"), "pre_update")
	setTime("pre-update-v1.sqlite", 3*time.Hour)

	createValidSQLiteFile(t, filepath.Join(dir, "pre-restore-1.sqlite3"), "pre_restore")
	setTime("pre-restore-1.sqlite3", 2*time.Hour)

	corruptPath := filepath.Join(dir, "custom-corrupt.db")
	if err := os.WriteFile(corruptPath, []byte("definitely not sqlite"), 0o600); err != nil {
		t.Fatal(err)
	}
	setTime("custom-corrupt.db", 1*time.Hour)

	// Non-backup file must be ignored.
	if err := os.WriteFile(filepath.Join(dir, "readme.txt"), []byte("ignore"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Without quick_check.
	skipped, err := ListBackups(dir, false)
	if err != nil {
		t.Fatalf("ListBackups(verify=false): %v", err)
	}
	if len(skipped) != 4 {
		t.Fatalf("expected 4 backups, got %d: %+v", len(skipped), skipped)
	}
	wantOrder := []struct {
		name string
		kind string
	}{
		{"mergerail-backup-20261225.db", "manual"},
		{"pre-update-v1.sqlite", "pre_update"},
		{"pre-restore-1.sqlite3", "pre_restore"},
		{"custom-corrupt.db", "other"},
	}
	for i, w := range wantOrder {
		if skipped[i].Name != w.name || skipped[i].Kind != w.kind || skipped[i].QuickCheck != "skipped" {
			t.Fatalf("item %d mismatch: got=%+v want=%+v", i, skipped[i], w)
		}
	}

	// With quick_check enabled.
	verified, err := ListBackups(dir, true)
	if err != nil {
		t.Fatalf("ListBackups(verify=true): %v", err)
	}
	for i := 0; i < 3; i++ {
		if verified[i].QuickCheck != "ok" {
			t.Fatalf("expected valid sqlite %s to pass quick_check, got %+v", verified[i].Name, verified[i])
		}
	}
	if verified[3].QuickCheck != "failed" || verified[3].CheckDetail == "" {
		t.Fatalf("expected corrupt file quick_check=failed with detail, got %+v", verified[3])
	}
}

func TestRestoreBackupCreatesSafetyBackupClearsSidecarsAndValidates(t *testing.T) {
	dir := t.TempDir()
	targetDB := filepath.Join(dir, "mergerail.db")
	backupDB := filepath.Join(dir, "mergerail-backup-good.db")
	corruptDB := filepath.Join(dir, "mergerail-backup-corrupt.db")

	createValidSQLiteFile(t, targetDB, "live-before")
	createValidSQLiteFile(t, backupDB, "backup-v1")
	if err := os.WriteFile(corruptDB, []byte("corrupt-data"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Create stale WAL/SHM sidecars.
	if err := os.WriteFile(targetDB+"-wal", []byte("stale-wal"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(targetDB+"-shm", []byte("stale-shm"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Corrupt backup must fail without touching targetDB or sidecars.
	if _, err := RestoreBackup(corruptDB, targetDB); err == nil {
		t.Fatal("expected RestoreBackup to reject corrupt backup")
	}
	if got := readSQLiteMarker(t, targetDB); got != "live-before" {
		t.Fatalf("target DB modified on failed restore: got %q", got)
	}

	// Valid backup succeeds, saves pre-restore safety copy, removes sidecars, sets 0600 perms.
	safetyPath, err := RestoreBackup(backupDB, targetDB)
	if err != nil {
		t.Fatalf("RestoreBackup: %v", err)
	}
	if safetyPath == "" || !filepath.IsAbs(safetyPath) {
		t.Fatalf("expected pre-restore safety backup path, got %q", safetyPath)
	}
	if got := readSQLiteMarker(t, safetyPath); got != "live-before" {
		t.Fatalf("safety backup content mismatch: got %q want live-before", got)
	}
	if got := readSQLiteMarker(t, targetDB); got != "backup-v1" {
		t.Fatalf("restored target DB content mismatch: got %q want backup-v1", got)
	}
	for _, sidecar := range []string{targetDB + "-wal", targetDB + "-shm"} {
		if _, err := os.Stat(sidecar); !os.IsNotExist(err) {
			t.Fatalf("expected stale sidecar %s removed, stat err=%v", sidecar, err)
		}
	}
	info, err := os.Stat(targetDB)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected restored DB permissions 0600, got %#o", perm)
	}
}
