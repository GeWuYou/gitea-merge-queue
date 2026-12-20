package idguard

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/GeWuYou/mergerail/internal/identifier"
	_ "modernc.org/sqlite"
)

func openMemDB(t *testing.T, ddl ...string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open memory sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, stmt := range ddl {
		if _, err := db.ExecContext(context.Background(), stmt); err != nil {
			t.Fatalf("exec ddl: %v\n%s", err, stmt)
		}
	}
	return db
}

func hasRule(findings []Finding, rule string) bool {
	for _, f := range findings {
		if f.Rule == rule {
			return true
		}
	}
	return false
}

func TestInspectSQLiteDB_SchemaRulesID001ThroughID006AndID010(t *testing.T) {
	ctx := context.Background()

	// Valid entity + child FK + reasoned text reference + non-entity table passes cleanly.
	validDB := openMemDB(t,
		`CREATE TABLE widgets (id TEXT PRIMARY KEY CHECK (`+identifier.SQLiteIDCheck+`), external_id TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE child_items (id TEXT PRIMARY KEY CHECK (`+identifier.SQLiteIDCheck+`), widget_id TEXT REFERENCES widgets(id))`,
		`CREATE TABLE settings (id INTEGER PRIMARY KEY CHECK (id = 1))`,
	)
	validPolicies := map[string]TablePolicy{
		"widgets": {
			Kind:           KindEntity,
			TextReferences: map[string]string{"external_id": "External system identifier."},
		},
		"child_items": {Kind: KindEntity},
		"settings":    {Kind: KindSingleton, Reason: "Single-row settings."},
	}
	findings, err := InspectSQLiteDB(ctx, validDB, validPolicies)
	if err != nil {
		t.Fatalf("InspectSQLiteDB valid: %v", err)
	}
	if len(findings) != 0 {
		t.Fatalf("expected 0 findings for valid schema, got %v", findings)
	}

	// Violating schema triggers ID001, ID002, ID003, ID004, ID005, ID006, ID010.
	badDB := openMemDB(t,
		`CREATE TABLE unclassified (id TEXT PRIMARY KEY)`,
		`CREATE TABLE bad_entity (id INTEGER PRIMARY KEY AUTOINCREMENT, orphan_id TEXT NOT NULL)`,
		`CREATE TABLE bad_fk (id TEXT PRIMARY KEY CHECK (`+identifier.SQLiteIDCheck+`), bad_entity_id TEXT REFERENCES bad_entity(id))`,
		`CREATE TABLE bad_singleton (id INTEGER PRIMARY KEY)`,
	)
	badPolicies := map[string]TablePolicy{
		"bad_entity":    {Kind: KindEntity},
		"bad_fk":        {Kind: KindEntity},
		"bad_singleton": {Kind: KindSingleton}, // missing Reason -> ID001
		"stale_table":   {Kind: KindInternal, Reason: "Removed table."},
	}
	badFindings, err := InspectSQLiteDB(ctx, badDB, badPolicies)
	if err != nil {
		t.Fatalf("InspectSQLiteDB bad: %v", err)
	}
	for _, rule := range []string{"ID001", "ID002", "ID003", "ID004", "ID005", "ID006", "ID010"} {
		if !hasRule(badFindings, rule) {
			t.Errorf("expected finding for %s, got %v", rule, badFindings)
		}
	}
}

func TestInspectSources_RulesID007ThroughID009(t *testing.T) {
	dir := t.TempDir()
	pkgDir := filepath.Join(dir, "internal", "sample")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	src := `package sample

import (
	"crypto/rand"
	"encoding/hex"
	"github.com/google/uuid"
)

const dupPattern = "^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$"

func badUUID() string { return uuid.NewString() }

func newLocalID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func looksLikeUUID(s string) bool { return len(s) == 36 }
`
	if err := os.WriteFile(filepath.Join(pkgDir, "bad.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}

	findings, err := InspectSources(dir)
	if err != nil {
		t.Fatalf("InspectSources: %v", err)
	}
	for _, rule := range []string{"ID007", "ID008", "ID009"} {
		if !hasRule(findings, rule) {
			t.Errorf("expected finding for %s, got %v", rule, findings)
		}
	}
}
