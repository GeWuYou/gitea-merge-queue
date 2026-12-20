package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/identifier"
)

const migration013Version = "013_uuidv7_identifiers.sql"
const uuidPKCol = "id TEXT PRIMARY KEY CHECK (" + identifier.SQLiteIDCheck + ")"

type v7Mapper struct {
	seq uint16
}

func (m *v7Mapper) next(tsRaw string) (string, error) {
	ts := parseOptionalTime(tsRaw)
	id, err := identifier.NewV7At(ts, m.seq)
	if err != nil {
		return "", err
	}
	m.seq++
	return id, nil
}

func isRealFileDB(dbPath string) bool {
	trimmed := strings.TrimSpace(dbPath)
	return trimmed != "" && trimmed != ":memory:" && !strings.HasPrefix(trimmed, "file:")
}

func hasAnyEntityRows(ctx context.Context, db *sql.DB) (bool, error) {
	queries := []string{
		`SELECT EXISTS(SELECT 1 FROM users LIMIT 1)`,
		`SELECT EXISTS(SELECT 1 FROM api_tokens LIMIT 1)`,
		`SELECT EXISTS(SELECT 1 FROM user_passkeys LIMIT 1)`,
		`SELECT EXISTS(SELECT 1 FROM queue_items LIMIT 1)`,
		`SELECT EXISTS(SELECT 1 FROM queue_batches LIMIT 1)`,
		`SELECT EXISTS(SELECT 1 FROM audit_events LIMIT 1)`,
		`SELECT EXISTS(SELECT 1 FROM security_audit_logs LIMIT 1)`,
		`SELECT EXISTS(SELECT 1 FROM auth_sessions LIMIT 1)`,
		`SELECT EXISTS(SELECT 1 FROM cli_auth_requests LIMIT 1)`,
	}
	for _, q := range queries {
		var exists int
		if err := db.QueryRowContext(ctx, q).Scan(&exists); err != nil {
			return false, err
		}
		if exists != 0 {
			return true, nil
		}
	}
	return false, nil
}

func mapOptionalIntFK(oldID int64, mapping map[int64]string) sql.NullString {
	if oldID <= 0 {
		return sql.NullString{}
	}
	if mapped, ok := mapping[oldID]; ok && mapped != "" {
		return sql.NullString{String: mapped, Valid: true}
	}
	return sql.NullString{}
}

func nullIfEmpty(s string) sql.NullString {
	if strings.TrimSpace(s) == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: s, Valid: true}
}

func (s *Store) applyMigration013(ctx context.Context, version string) error {
	if err := s.backupBeforeMigration013(ctx); err != nil {
		return err
	}

	conn, err := s.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire sqlite conn for migration 013: %w", err)
	}
	fkRestored := false
	defer func() {
		if !fkRestored {
			_, _ = conn.ExecContext(context.Background(), `PRAGMA foreign_keys = ON`)
		}
		_ = conn.Close()
	}()

	// CRITICAL SQLITE REQUIREMENT: PRAGMA foreign_keys MUST be toggled outside an active transaction.
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return fmt.Errorf("disable foreign_keys before migration 013: %w", err)
	}

	if err := runMigration013Tx(ctx, conn, version); err != nil {
		return err
	}

	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`); err != nil {
		return fmt.Errorf("re-enable foreign_keys after migration 013: %w", err)
	}
	fkRestored = true

	return verifyForeignKeys(ctx, conn)
}

func (s *Store) backupBeforeMigration013(ctx context.Context) error {
	if !isRealFileDB(s.dbPath) {
		return nil
	}
	nonEmpty, err := hasAnyEntityRows(ctx, s.db)
	if err != nil {
		return fmt.Errorf("check entity rows before migration 013: %w", err)
	}
	if !nonEmpty {
		return nil
	}
	if err := s.Backup(ctx, s.dbPath+".pre-013.bak"); err != nil {
		return fmt.Errorf("pre-013 backup failed: %w", err)
	}
	return nil
}

func runMigration013Tx(ctx context.Context, conn *sql.Conn, version string) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration 013 tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	maps := &migration013Maps{
		users:    make(map[int64]string),
		tokens:   make(map[int64]string),
		passkeys: make(map[int64]string),
		sessions: make(map[int64]string),
		families: make(map[string]string),
		cliAuth:  make(map[string]string),
		batches:  make(map[int64]string),
	}
	gen := &v7Mapper{}

	steps := []struct {
		name string
		fn   func() error
	}{
		{"users", func() error { return rebuildUsers013(ctx, tx, gen, maps) }},
		{"api_tokens", func() error { return rebuildAPITokens013(ctx, tx, gen, maps) }},
		{"user_passkeys", func() error { return rebuildUserPasskeys013(ctx, tx, gen, maps) }},
		{"auth_sessions", func() error { return rebuildAuthSessions013(ctx, tx, gen, maps) }},
		{"cli_auth_requests", func() error { return rebuildCLIAuthRequests013(ctx, tx, gen, maps) }},
		{"queue_batches", func() error { return rebuildQueueBatches013(ctx, tx, gen, maps) }},
		{"queue_items", func() error { return rebuildQueueItems013(ctx, tx, gen, maps) }},
		{"audit_events", func() error { return rebuildAuditEvents013(ctx, tx, gen) }},
		{"security_audit_logs", func() error { return rebuildSecurityAuditLogs013(ctx, tx, gen, maps) }},
	}
	for _, step := range steps {
		if err := step.fn(); err != nil {
			return fmt.Errorf("rebuild %s: %w", step.name, err)
		}
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`,
		version, formatTime(time.Now().UTC()),
	); err != nil {
		return fmt.Errorf("record migration 013: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration 013: %w", err)
	}
	return nil
}

func verifyForeignKeys(ctx context.Context, conn *sql.Conn) error {
	rows, err := conn.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return fmt.Errorf("run foreign_key_check after migration 013: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var violations []string
	for rows.Next() {
		var tbl, parent string
		var rowid sql.NullInt64
		var fkid int
		if err := rows.Scan(&tbl, &rowid, &parent, &fkid); err != nil {
			return fmt.Errorf("scan foreign_key_check row: %w", err)
		}
		violations = append(violations, fmt.Sprintf("table=%s rowid=%d parent=%s fkid=%d", tbl, rowid.Int64, parent, fkid))
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(violations) > 0 {
		return fmt.Errorf("foreign_key_check failed after migration 013: %s", strings.Join(violations, "; "))
	}
	return nil
}

type migration013Maps struct {
	users    map[int64]string
	tokens   map[int64]string
	passkeys map[int64]string
	sessions map[int64]string
	families map[string]string
	cliAuth  map[string]string
	batches  map[int64]string
}

func remapNumericID(raw string, m map[int64]string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return raw
	}
	if n, err := strconv.ParseInt(trimmed, 10, 64); err == nil && n > 0 {
		if mapped, ok := m[n]; ok {
			return mapped
		}
	}
	return raw
}

func remapSecurityTargetID(targetType, targetID string, maps *migration013Maps) string {
	trimmed := strings.TrimSpace(targetID)
	if trimmed == "" {
		return targetID
	}
	switch strings.ToLower(strings.TrimSpace(targetType)) {
	case "user":
		return remapNumericID(trimmed, maps.users)
	case "api_token":
		return remapNumericID(trimmed, maps.tokens)
	case "passkey", "user_passkey":
		return remapNumericID(trimmed, maps.passkeys)
	case "session", "auth_session":
		if mapped := remapNumericID(trimmed, maps.sessions); mapped != trimmed {
			return mapped
		}
		if mapped, ok := maps.families[trimmed]; ok {
			return mapped
		}
		return targetID
	case "cli_auth", "cli_auth_request":
		if mapped, ok := maps.cliAuth[trimmed]; ok {
			return mapped
		}
		return targetID
	default:
		return targetID
	}
}
