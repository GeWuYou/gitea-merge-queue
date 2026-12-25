package backupfile

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPruneByPrefixIsolatesCategories(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	create := func(name string, offset time.Duration) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("db"), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		mt := base.Add(offset)
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatalf("chtimes %s: %v", name, err)
		}
	}

	create("mergerail-pre-v0.1.db", 1*time.Hour)
	create("mergerail-pre-v0.2.db", 2*time.Hour)
	create("mergerail-pre-v0.3.db", 3*time.Hour)
	create("mergerail-backup-1.db", 4*time.Hour)
	create("mergerail-backup-2.db", 5*time.Hour)
	create("mergerail-backup-3.db", 6*time.Hour)
	create("notes.txt", 0)

	PruneByPrefix(dir, "mergerail-pre-", 2)
	PruneByPrefix(dir, "mergerail-backup-", 1)

	mustExist := []string{
		"mergerail-pre-v0.2.db",
		"mergerail-pre-v0.3.db",
		"mergerail-backup-3.db",
		"notes.txt",
	}
	for _, name := range mustExist {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("expected %s to remain, stat err=%v", name, err)
		}
	}
	mustGone := []string{
		"mergerail-pre-v0.1.db",
		"mergerail-backup-1.db",
		"mergerail-backup-2.db",
	}
	for _, name := range mustGone {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be pruned, stat err=%v", name, err)
		}
	}
}
