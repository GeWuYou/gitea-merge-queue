package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/GeWuYou/mergerail/internal/config"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/resolver"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
)

func TestBuildConflictResolver(t *testing.T) {
	caps := forge.DefaultCapabilities(forge.TypeGitLab)

	defaultRes := buildConflictResolver(config.Config{
		ForgeURL:    "https://gitlab.example.com/api/v4",
		ForgeToken:  "tok",
		GitCacheDir: t.TempDir(),
	}, caps)
	if defaultRes.Name() != "noop" {
		t.Fatalf("expected noop resolver by default, got %q", defaultRes.Name())
	}

	optInFlag := buildConflictResolver(config.Config{
		ForgeURL:             "https://api.github.com",
		ForgeToken:           "tok",
		GitCacheDir:          t.TempDir(),
		AutoResolveLockfiles: true,
	}, forge.DefaultCapabilities(forge.TypeGitHub))
	lr, ok := optInFlag.(*resolver.DeterministicLockfileResolver)
	if !ok || !lr.Enabled || lr.BaseURL != "https://github.com" {
		t.Fatalf("expected enabled lockfile resolver with normalized GitHub URL, got %T %+v", optInFlag, optInFlag)
	}

	explicitMode := buildConflictResolver(config.Config{
		ForgeURL:         "https://gitlab.example.com/api/v4",
		ForgeToken:       "tok",
		GitCacheDir:      t.TempDir(),
		ConflictResolver: "lockfile",
	}, caps)
	lr, ok = explicitMode.(*resolver.DeterministicLockfileResolver)
	if !ok || !lr.Enabled || lr.BaseURL != "https://gitlab.example.com" || lr.GitAuthUsername != "oauth2" || lr.PRRefFormat != "refs/merge-requests/%d/head" {
		t.Fatalf("unexpected GitLab lockfile resolver wiring: %T %+v", explicitMode, explicitMode)
	}

	explicitNoop := buildConflictResolver(config.Config{
		ForgeURL:             "https://gitea.example.com",
		ForgeToken:           "tok",
		GitCacheDir:          t.TempDir(),
		ConflictResolver:     "noop",
		AutoResolveLockfiles: true,
	}, forge.DefaultCapabilities(forge.TypeGitea))
	if explicitNoop.Name() != "noop" {
		t.Fatalf("expected explicit noop to override auto-resolve bool, got %q", explicitNoop.Name())
	}
}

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
