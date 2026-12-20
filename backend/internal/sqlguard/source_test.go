package sqlguard_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/GeWuYou/mergerail/internal/sqlguard"
)

func writeProjectFile(t *testing.T, root, rel, content string) {
	t.Helper()
	target := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", target, err)
	}
	if err := os.WriteFile(target, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", target, err)
	}
}

func TestInspectSources_RealBackendClean(t *testing.T) {
	backendRoot := filepath.Join("..", "..")
	report, err := sqlguard.InspectSources(backendRoot)
	if err != nil {
		t.Fatalf("InspectSources(real backend) error: %v", err)
	}
	if len(report.Findings) != 0 {
		t.Fatalf("expected 0 SQL guard findings on real backend, got %d:\n%s",
			len(report.Findings), strings.Join(report.Findings, "\n"))
	}
	if len(report.Queries) < 40 {
		t.Fatalf("expected at least 40 audited SQL statements across backend, got %d", len(report.Queries))
	}
}

func TestInspectSources_SQL001Wildcards(t *testing.T) {
	root := t.TempDir()
	writeProjectFile(t, root, "go.mod", "module example.com/testmod\n\ngo 1.26\n")
	writeProjectFile(t, root, "internal/store/bad_wildcards.go", `package store

import (
	"context"
	"database/sql"
)

func badWildcards(ctx context.Context, db *sql.DB) {
	_, _ = db.QueryContext(ctx, "SELECT * FROM users")
	_, _ = db.QueryContext(ctx, "SELECT u.* FROM users u")
	_, _ = db.QueryContext(ctx, "SELECT id, * FROM users")
	_, _ = db.QueryContext(ctx, "SELECT DISTINCT * FROM users")
	_, _ = db.ExecContext(ctx, "INSERT INTO users (id) VALUES (?) RETURNING *")
	_, _ = db.ExecContext(ctx, "UPDATE users SET name = ? RETURNING u.*")
	for _, q := range []string{"SELECT id FROM t", "SELECT * FROM t2"} {
		_, _ = db.QueryContext(ctx, q)
	}
}
`)

	report, err := sqlguard.InspectSources(root)
	if err != nil {
		t.Fatalf("InspectSources error: %v", err)
	}
	sql001 := 0
	for _, f := range report.Findings {
		if strings.Contains(f, "SQL001") {
			sql001++
		}
	}
	if sql001 < 7 {
		t.Fatalf("expected at least 7 SQL001 findings, got %d:\n%s", sql001, strings.Join(report.Findings, "\n"))
	}
}

const badSQLHandlerFixture = `package handler

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
)

func badQueries(ctx context.Context, db *sql.DB, userID string, dynamicSQL string) {
	_, _ = db.QueryContext(ctx, fmt.Sprintf("SELECT id FROM users WHERE id = %s", userID))
	q := fmt.Sprintf("DELETE FROM users WHERE id = %s", userID)
	_, _ = db.ExecContext(ctx, q)
	_, _ = db.Exec("DELETE FROM users WHERE id = " + userID)
	_, _ = db.Query("SELECT id FROM users WHERE id = " + userID)
	_ = db.QueryRow("SELECT id FROM users WHERE id = " + userID)
	_, _ = db.Prepare("SELECT id FROM users WHERE id = " + userID)
	_, _ = db.PrepareContext(ctx, dynamicSQL)

	dynQuery := "SELECT id FROM users"
	dynQuery += " WHERE id = '" + userID + "'"
	_, _ = db.QueryContext(ctx, dynQuery)

	var conds []string
	conds = append(conds, "active = 1")
	conds = append(conds, "id = '"+userID+"'")
	_, _ = db.QueryContext(ctx, "SELECT id FROM users WHERE "+strings.Join(conds, " AND "))

	raw, _ := os.ReadFile("/tmp/untrusted.sql")
	_, _ = db.ExecContext(ctx, string(raw))
}
`

const badSQLCmdFixture = `package main

import (
	"database/sql"
	"fmt"
)

func run(db *sql.DB, name string) {
	_ = fmt.Sprintf("UPDATE users SET name = '%s'", name)
	_, _ = db.Exec("DELETE FROM users WHERE name = " + name)
}
`

func TestInspectSources_SQL002DynamicAndSprintfAcrossPackages(t *testing.T) {
	root := t.TempDir()
	writeProjectFile(t, root, "go.mod", "module example.com/testmod\n\ngo 1.26\n")
	writeProjectFile(t, root, "internal/handler/bad_sql.go", badSQLHandlerFixture)
	writeProjectFile(t, root, "cmd/tool/main.go", badSQLCmdFixture)

	report, err := sqlguard.InspectSources(root)
	if err != nil {
		t.Fatalf("InspectSources error: %v", err)
	}
	var handlerFindings, cmdFindings int
	for _, f := range report.Findings {
		if !strings.Contains(f, "SQL002") {
			t.Errorf("unexpected non-SQL002 finding: %s", f)
		}
		if strings.HasPrefix(f, "internal/handler/bad_sql.go:") {
			handlerFindings++
		}
		if strings.HasPrefix(f, "cmd/tool/main.go:") {
			cmdFindings++
		}
	}
	if handlerFindings < 10 {
		t.Fatalf("expected at least 10 SQL002 findings in internal/handler/bad_sql.go, got %d:\n%s",
			handlerFindings, strings.Join(report.Findings, "\n"))
	}
	if cmdFindings < 2 {
		t.Fatalf("expected at least 2 SQL002 findings in cmd/tool/main.go, got %d:\n%s",
			cmdFindings, strings.Join(report.Findings, "\n"))
	}
}

const safeQueriesFixture = `package store

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

func safeQueries(ctx context.Context, db *sql.DB, c *gin.Context, r *http.Request, userID string, wantFilter bool) {
	// COUNT(*), arithmetic *, literals, and comments must not trigger SQL001.
	_ = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users WHERE note = 'SELECT * FROM fake' -- SELECT *")
	_, _ = db.QueryContext(ctx, "SELECT id, a * b FROM orders /* SELECT * FROM fake */")

	// Package-level & cross-package constant concatenation.
	_, _ = db.QueryContext(ctx, "SELECT "+userCols+" FROM users WHERE id = ?", userID)
	_, _ = db.ExecContext(ctx, "CREATE TABLE users_v7 ("+uuidPKCol+")")

	// Conditional static += assembly.
	query := "SELECT " + userCols + " FROM users"
	if wantFilter {
		query += " WHERE id = ?"
	}
	query += " ORDER BY id DESC"
	_, _ = db.QueryContext(ctx, query, userID)

	// Static predicate slices joined with strings.Join.
	var conds []string
	if wantFilter {
		conds = append(conds, "id = ?")
	}
	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}
	_, _ = db.QueryContext(ctx, "SELECT id FROM users "+where, userID)

	pageConds := append(append([]string(nil), conds...), "created_at < ?")
	_, _ = db.QueryContext(ctx, "SELECT id FROM users WHERE "+strings.Join(pageConds, " AND "), userID)

	// Static range slices.
	for _, ddl := range []string{"CREATE INDEX idx_a ON users(id)", "CREATE INDEX idx_b ON users(username)"} {
		_, _ = db.ExecContext(ctx, ddl)
	}

	// Embedded migration file.
	raw, _ := migrationsFS.ReadFile("migrations/001.sql")
	_, _ = db.ExecContext(ctx, string(raw))

	// Non-SQL prose fmt.Sprintf and HTTP query helpers.
	_ = fmt.Sprintf("Update available: %s -> %s", "v1", "v2")
	_ = fmt.Sprintf("Delete passkey %s", userID)
	_ = c.Query(userID)
	_ = r.URL.Query().Get("state")
}
`

func writeSafeProjectFixtures(t *testing.T, root string) {
	t.Helper()
	writeProjectFile(t, root, "go.mod", "module example.com/testmod\n\ngo 1.26\n")
	writeProjectFile(t, root, "internal/identifier/id.go", "package identifier\n\nconst CheckExpr = \"length(id) = 36\"\n")
	writeProjectFile(t, root, "internal/store/consts.go", `package store

import "example.com/testmod/internal/identifier"

const (
	userCols  = "id, username"
	uuidPKCol = "id TEXT PRIMARY KEY CHECK (" + identifier.CheckExpr + ")"
)
`)
	writeProjectFile(t, root, "internal/store/safe.go", safeQueriesFixture)
}

func TestInspectSources_AllowsSafePatternsAndExclusions(t *testing.T) {
	root := t.TempDir()
	writeSafeProjectFixtures(t, root)
	writeProjectFile(t, root, "internal/store/safe_test.go", "package store\nimport \"database/sql\"\nfunc badInTest(db *sql.DB, x string) { _, _ = db.Exec(\"SELECT * FROM users WHERE id = \" + x) }\n")
	writeProjectFile(t, root, "internal/api/generated/gen.go", "package generated\nimport \"database/sql\"\nfunc badInGen(db *sql.DB, x string) { _, _ = db.Exec(\"SELECT * FROM users WHERE id = \" + x) }\n")
	writeProjectFile(t, root, "internal/idguard/guard.go", "package idguard\nimport \"database/sql\"\nfunc badInIDGuard(db *sql.DB, q string) { _, _ = db.Exec(\"PRAGMA table_info(\" + q + \")\") }\n")
	writeProjectFile(t, root, "internal/sqlguard/self.go", "package sqlguard\nimport \"database/sql\"\nfunc badInSelf(db *sql.DB, x string) { _, _ = db.Exec(\"SELECT * FROM users WHERE id = \" + x) }\n")

	report, err := sqlguard.InspectSources(root)
	if err != nil {
		t.Fatalf("InspectSources error: %v", err)
	}
	if len(report.Findings) != 0 {
		t.Fatalf("expected 0 findings for safe patterns & exclusions, got %d:\n%s",
			len(report.Findings), strings.Join(report.Findings, "\n"))
	}
}
