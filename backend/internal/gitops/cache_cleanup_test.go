package gitops

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRemoveRepoCache(t *testing.T) {
	baseDir := t.TempDir()
	b := NewLocalExecBuilder(baseDir, func(_, _ string) string { return "" })

	target := filepath.Join(baseDir, sanitizeRepoDir("acme", "app"))
	sibling := filepath.Join(baseDir, sanitizeRepoDir("acme", "other"))
	if err := os.MkdirAll(filepath.Join(target, ".git"), 0o750); err != nil {
		t.Fatalf("mkdir target: %v", err)
	}
	if err := os.MkdirAll(sibling, 0o750); err != nil {
		t.Fatalf("mkdir sibling: %v", err)
	}

	if err := b.RemoveRepoCache("acme", "app"); err != nil {
		t.Fatalf("RemoveRepoCache: %v", err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("expected target cache dir removed, stat err=%v", err)
	}
	if _, err := os.Stat(sibling); err != nil {
		t.Fatalf("expected sibling cache dir intact, stat err=%v", err)
	}

	// Idempotent when already removed and safe on empty inputs.
	if err := b.RemoveRepoCache("acme", "app"); err != nil {
		t.Fatalf("second RemoveRepoCache: %v", err)
	}
	if err := b.RemoveRepoCache("", "app"); err != nil {
		t.Fatalf("empty owner RemoveRepoCache: %v", err)
	}
}
