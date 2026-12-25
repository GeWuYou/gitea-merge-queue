package backupfile

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	_ "modernc.org/sqlite" // Register pure-Go SQLite driver for read-only quick_check verification.
)

// ListBackups discovers SQLite backup files (.db, .sqlite, .sqlite3) in dir,
// classifies each by prefix, sorts newest-first, and optionally verifies each via PRAGMA quick_check.
func ListBackups(dir string, verifyQuickCheck bool) ([]domain.BackupFileInfo, error) {
	cleanDir := strings.TrimSpace(dir)
	if cleanDir == "" {
		return []domain.BackupFileInfo{}, nil
	}
	entries, err := os.ReadDir(cleanDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []domain.BackupFileInfo{}, nil
		}
		return nil, fmt.Errorf("read backup directory %s: %w", cleanDir, err)
	}

	now := time.Now().UTC()
	out := make([]domain.BackupFileInfo, 0)
	for _, entry := range entries {
		if rec, ok := inspectBackupEntry(cleanDir, entry, now, verifyQuickCheck); ok {
			out = append(out, rec)
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if !out[i].ModifiedAt.Equal(out[j].ModifiedAt) {
			return out[i].ModifiedAt.After(out[j].ModifiedAt)
		}
		return out[i].Name > out[j].Name
	})
	return out, nil
}

func inspectBackupEntry(dir string, entry os.DirEntry, now time.Time, verifyQuickCheck bool) (domain.BackupFileInfo, bool) {
	if entry.IsDir() || !isSQLiteBackupExt(entry.Name()) {
		return domain.BackupFileInfo{}, false
	}
	info, err := entry.Info()
	if err != nil || !info.Mode().IsRegular() {
		return domain.BackupFileInfo{}, false
	}
	mod := info.ModTime().UTC()
	ageSec := max(int64(now.Sub(mod).Seconds()), 0)
	rec := domain.BackupFileInfo{
		Name:       entry.Name(),
		Kind:       classifyBackupKind(entry.Name()),
		SizeBytes:  info.Size(),
		ModifiedAt: mod,
		AgeSec:     ageSec,
		QuickCheck: "skipped",
	}
	if verifyQuickCheck {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		checkErr := VerifyQuickCheck(ctx, filepath.Join(dir, entry.Name()))
		cancel()
		if checkErr == nil {
			rec.QuickCheck = "ok"
		} else {
			rec.QuickCheck = "failed"
			rec.CheckDetail = checkErr.Error()
		}
	}
	return rec, true
}

// RestoreBackup verifies backupPath via PRAGMA quick_check, saves a pre-restore safety copy
// of an existing targetDBPath, clears stale WAL/SHM sidecars, and atomically replaces targetDBPath.
func RestoreBackup(backupPath, targetDBPath string) (safetyBackupPath string, err error) {
	src := filepath.Clean(strings.TrimSpace(backupPath))
	dst := filepath.Clean(strings.TrimSpace(targetDBPath))
	if src == "" || src == "." {
		return "", errors.New("backup path is required")
	}
	if dst == "" || dst == "." || dst == ":memory:" || strings.HasPrefix(dst, "file:") {
		return "", errors.New("target database path must be a regular file path")
	}

	srcInfo, err := os.Stat(src)
	if err != nil {
		return "", fmt.Errorf("stat backup %s: %w", src, err)
	}
	if !srcInfo.Mode().IsRegular() {
		return "", fmt.Errorf("backup path %s is not a regular file", src)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := VerifyQuickCheck(ctx, src); err != nil {
		return "", fmt.Errorf("backup integrity check failed: %w", err)
	}

	targetDir := filepath.Dir(dst)
	if err := os.MkdirAll(targetDir, 0o750); err != nil {
		return "", fmt.Errorf("create target database directory %s: %w", targetDir, err)
	}

	if dstInfo, statErr := os.Stat(dst); statErr == nil && dstInfo.Mode().IsRegular() {
		safetyBackupPath = uniqueSafetyBackupPath(targetDir, time.Now().UTC())
		if err := copyFileAtomic(dst, safetyBackupPath, 0o600); err != nil {
			return "", fmt.Errorf("create pre-restore safety backup: %w", err)
		}
	} else if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return "", fmt.Errorf("stat target database %s: %w", dst, statErr)
	}

	if err := copyFileAtomic(src, dst, 0o600); err != nil {
		return safetyBackupPath, fmt.Errorf("restore backup into %s: %w", dst, err)
	}
	for _, sidecar := range []string{dst + "-wal", dst + "-shm"} {
		if rmErr := os.Remove(sidecar); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return safetyBackupPath, fmt.Errorf("remove stale sidecar %s: %w", sidecar, rmErr)
		}
	}
	return safetyBackupPath, nil
}

// VerifyQuickCheck opens a SQLite database file read-only and verifies PRAGMA quick_check returns only "ok".
func VerifyQuickCheck(ctx context.Context, backupPath string) error {
	clean := filepath.Clean(strings.TrimSpace(backupPath))
	if clean == "" || clean == "." {
		return errors.New("backup path is required")
	}
	checkDB, err := sql.Open("sqlite", clean+"?mode=ro&_pragma=query_only(ON)&_pragma=busy_timeout(5000)")
	if err != nil {
		return fmt.Errorf("open sqlite backup: %w", err)
	}
	defer func() { _ = checkDB.Close() }()
	checkDB.SetMaxOpenConns(1)

	rows, err := checkDB.QueryContext(ctx, `PRAGMA quick_check`)
	if err != nil {
		return fmt.Errorf("quick_check query: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var results []string
	for rows.Next() {
		var line string
		if scanErr := rows.Scan(&line); scanErr != nil {
			return fmt.Errorf("quick_check scan: %w", scanErr)
		}
		results = append(results, strings.TrimSpace(line))
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("quick_check rows: %w", err)
	}
	if len(results) == 0 {
		return errors.New("quick_check returned no rows")
	}
	for _, r := range results {
		if !strings.EqualFold(r, "ok") {
			return fmt.Errorf("quick_check failed: %s", strings.Join(results, "; "))
		}
	}
	return nil
}

func isSQLiteBackupExt(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".db", ".sqlite", ".sqlite3":
		return true
	default:
		return false
	}
}

func classifyBackupKind(name string) string {
	switch {
	case strings.HasPrefix(name, "mergerail-backup-"):
		return "manual"
	case strings.HasPrefix(name, "pre-update-"), strings.HasPrefix(name, "mergerail-pre-"):
		return "pre_update"
	case strings.HasPrefix(name, "pre-restore-"):
		return "pre_restore"
	default:
		return "other"
	}
}

func uniqueSafetyBackupPath(dir string, now time.Time) string {
	stamp := now.UTC().Format("20060102-150405.000")
	candidate := filepath.Join(dir, fmt.Sprintf("pre-restore-%s.db", stamp))
	if _, err := os.Stat(candidate); errors.Is(err, os.ErrNotExist) {
		return candidate
	}
	return filepath.Join(dir, fmt.Sprintf("pre-restore-%s-%d.db", stamp, now.UTC().UnixNano()))
}

func copyFileAtomic(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src) //nolint:gosec // G304: operator-specified SQLite backup/database file path
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	dir := filepath.Dir(dst)
	tmp, err := os.CreateTemp(dir, ".mergerail-backup-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		return err
	}
	cleanup = false
	return nil
}
