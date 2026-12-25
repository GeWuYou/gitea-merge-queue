// Package sqlite implements MergeRail's persistent store backed by pure-Go SQLite in WAL mode.
package sqlite

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/store"
	_ "modernc.org/sqlite" // Register pure-Go SQLite driver for database/sql.
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// Store implements store.Store backed by pure-Go SQLite in WAL mode.
type Store struct {
	db     *sql.DB
	dbPath string
}

var _ store.Store = (*Store)(nil)
var _ store.KnownRepoChangeTracker = (*Store)(nil)
var _ store.WALCheckpointer = (*Store)(nil)
var _ store.HistoryMaintainer = (*Store)(nil)
var _ store.MetricsReader = (*Store)(nil)
var _ store.StorageStatsProvider = (*Store)(nil)

// Open initializes the SQLite database, enables WAL & foreign keys, and runs forward-only migrations.
func Open(ctx context.Context, dbPath string) (*Store, error) {
	if dbPath != ":memory:" && !strings.HasPrefix(dbPath, "file:") {
		if dir := filepath.Dir(dbPath); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o750); err != nil {
				return nil, fmt.Errorf("create sqlite directory %s: %w", dir, err)
			}
		}
	}
	dsn := dbPath
	if !strings.Contains(dsn, "?") {
		dsn += "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_pragma=synchronous(NORMAL)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// Serializing connections eliminates SQLITE_BUSY under concurrent webhook + reconciler goroutines.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	s := &Store{db: db, dbPath: dbPath}
	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate sqlite: %w", err)
	}
	return s, nil
}

// DB exposes the underlying SQL handle for read-only schema inspection tools (e.g. id-check).
func (s *Store) DB() *sql.DB { return s.db }

func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		return err
	}
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		return err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		if err := s.applyMigrationVersion(ctx, entry.Name()); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) applyMigrationVersion(ctx context.Context, version string) error {
	var exists int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM schema_migrations WHERE version = ?`, version).Scan(&exists); err != nil {
		return err
	}
	if exists > 0 {
		return nil
	}
	if version == migration013Version {
		if err := s.applyMigration013(ctx, version); err != nil {
			return fmt.Errorf("apply migration %s: %w", version, err)
		}
		return nil
	}
	raw, err := migrationsFS.ReadFile("migrations/" + version)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, string(raw)); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("apply migration %s: %w", version, err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`, version, formatTime(time.Now().UTC())); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// Ping verifies database connectivity using the provided context.
func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

// Close releases the underlying SQLite database handle.
func (s *Store) Close() error { return s.db.Close() }

// CheckpointWAL runs a passive WAL checkpoint so long-lived instances keep the WAL file bounded.
func (s *Store) CheckpointWAL(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `PRAGMA wal_checkpoint(PASSIVE)`)
	return err
}

// Optimize refreshes SQLite query planner statistics without blocking readers.
func (s *Store) Optimize(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `PRAGMA optimize`)
	return err
}

// Backup creates a consistent WAL-safe SQLite snapshot at destPath using VACUUM INTO
// and verifies backup integrity via read-only PRAGMA quick_check before returning success.
func (s *Store) Backup(ctx context.Context, destPath string) error {
	clean := filepath.Clean(strings.TrimSpace(destPath))
	if clean == "" || clean == "." {
		return errors.New("backup destination path is required")
	}
	if err := os.MkdirAll(filepath.Dir(clean), 0o750); err != nil {
		return fmt.Errorf("create backup directory: %w", err)
	}
	if err := os.Remove(clean); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("clear existing backup file: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, clean); err != nil {
		return fmt.Errorf("sqlite vacuum backup: %w", err)
	}
	if err := verifyBackupIntegrity(ctx, clean); err != nil {
		_ = os.Remove(clean)
		return err
	}
	return nil
}

func verifyBackupIntegrity(ctx context.Context, backupPath string) error {
	checkDB, err := sql.Open("sqlite", backupPath+"?mode=ro&_pragma=query_only(ON)&_pragma=busy_timeout(5000)")
	if err != nil {
		return fmt.Errorf("open backup for integrity check: %w", err)
	}
	defer func() { _ = checkDB.Close() }()
	checkDB.SetMaxOpenConns(1)

	rows, err := checkDB.QueryContext(ctx, `PRAGMA quick_check`)
	if err != nil {
		return fmt.Errorf("backup quick_check query: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var results []string
	for rows.Next() {
		var line string
		if scanErr := rows.Scan(&line); scanErr != nil {
			return fmt.Errorf("backup quick_check scan: %w", scanErr)
		}
		results = append(results, strings.TrimSpace(line))
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("backup quick_check rows: %w", err)
	}
	if len(results) == 0 {
		return errors.New("backup quick_check returned no rows")
	}
	for _, r := range results {
		if !strings.EqualFold(r, "ok") {
			return fmt.Errorf("backup quick_check failed: %s", strings.Join(results, "; "))
		}
	}
	return nil
}

// StorageStats reports the current SQLite main database and WAL file sizes in bytes.
func (s *Store) StorageStats(ctx context.Context) (store.StorageStats, error) {
	if s.isFileBacked() {
		var out store.StorageStats
		if fi, err := os.Stat(s.dbPath); err == nil {
			out.DBBytes = fi.Size()
		} else if !errors.Is(err, os.ErrNotExist) {
			return out, err
		}
		if fi, err := os.Stat(s.dbPath + "-wal"); err == nil {
			out.WALBytes = fi.Size()
		}
		return out, nil
	}
	pageCount, pageSize, _, err := s.readDBPageStats(ctx)
	if err != nil {
		return store.StorageStats{}, err
	}
	return store.StorageStats{DBBytes: pageCount * pageSize, WALBytes: 0}, nil
}

func marshalCIObservation(obs domain.CIObservation) string {
	if obs.Reason == "" {
		return ""
	}
	b, _ := json.Marshal(obs)
	return string(b)
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func formatOptionalTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return formatTime(t)
}

func parseOptionalTime(s string) time.Time {
	if strings.TrimSpace(s) == "" {
		return time.Time{}
	}
	return parseTime(s)
}

func marshalInts(v []int) string {
	if len(v) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t, _ = time.Parse(time.RFC3339, s)
	}
	return t
}
