package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/GeWuYou/mergerail/internal/store/sqlite"
)

func TestRunRestoreBackup(t *testing.T) {
	dir := t.TempDir()
	seedDB := filepath.Join(dir, "seed.db")
	targetDB := filepath.Join(dir, "live.db")
	backupDB := filepath.Join(dir, "mergerail-backup-test.db")

	ctx := context.Background()
	st, err := sqlite.Open(ctx, seedDB)
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	if err := st.Backup(ctx, backupDB); err != nil {
		_ = st.Close()
		t.Fatalf("Backup: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	t.Setenv("MERGERAIL_SQLITE_PATH", targetDB)

	if code := runRestoreBackup(filepath.Join(dir, "missing.db")); code == 0 {
		t.Fatal("expected non-zero exit code for missing backup")
	}
	if code := runRestoreBackup(backupDB); code != 0 {
		t.Fatalf("expected exit code 0 for valid backup restore, got %d", code)
	}
	if _, err := os.Stat(targetDB); err != nil {
		t.Fatalf("expected restored target DB to exist, err=%v", err)
	}
}
