package idguard

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"

	"github.com/GeWuYou/mergerail/internal/identifier"
)

// TableKind classifies the identifier ownership policy of a SQLite table.
type TableKind string

const (
	KindEntity    TableKind = "entity"
	KindInternal  TableKind = "internal"
	KindSingleton TableKind = "singleton"
	KindNatural   TableKind = "natural"
	KindSecurity  TableKind = "security"
)

// TablePolicy declares the identifier policy and non-FK reference exceptions for one SQLite table.
type TablePolicy struct {
	Kind           TableKind
	Reason         string
	References     map[string]string
	TextReferences map[string]string
}

// Finding represents a single deterministic identifier-governance violation.
type Finding struct {
	Rule    string
	Subject string
	Message string
}

func (f Finding) String() string {
	return fmt.Sprintf("[%s] %s: %s", f.Rule, f.Subject, f.Message)
}

type tableColumn struct {
	Name    string
	Type    string
	NotNull bool
	PK      int
}

type foreignKey struct {
	FromColumn string
	TargetTbl  string
	TargetCol  string
}

type tableMeta struct {
	Name        string
	CreateSQL   string
	Columns     map[string]tableColumn
	ColumnOrder []string
	PKColumns   []tableColumn
	ForeignKeys map[string]foreignKey
}

// InspectSQLiteDB audits all owned SQLite tables in db against policies (rules ID001-ID006, ID010).
func InspectSQLiteDB(ctx context.Context, db *sql.DB, policies map[string]TablePolicy) ([]Finding, error) {
	tables, err := loadSQLiteTables(ctx, db)
	if err != nil {
		return nil, err
	}

	var findings []Finding
	tableNames := make([]string, 0, len(tables))
	for name := range tables {
		tableNames = append(tableNames, name)
	}
	sort.Strings(tableNames)

	// ID001-ID006: inspect every actual SQLite table.
	for _, name := range tableNames {
		meta := tables[name]
		pol, ok := policies[name]
		if !ok {
			findings = append(findings, Finding{
				Rule:    "ID001",
				Subject: name,
				Message: "table is missing from IdentifierPolicies classification",
			})
			continue
		}
		if !isValidKind(pol.Kind) {
			findings = append(findings, Finding{
				Rule:    "ID001",
				Subject: name,
				Message: fmt.Sprintf("invalid table kind %q (expected entity|internal|singleton|natural|security)", pol.Kind),
			})
			continue
		}
		if pol.Kind != KindEntity && strings.TrimSpace(pol.Reason) == "" {
			findings = append(findings, Finding{
				Rule:    "ID001",
				Subject: name,
				Message: fmt.Sprintf("non-entity table (%s) must declare a non-empty Reason", pol.Kind),
			})
		}

		if pol.Kind == KindEntity {
			findings = append(findings, inspectEntityTable(meta)...)
		}
		findings = append(findings, inspectTableReferences(meta, pol, tables)...)
	}

	// ID010: detect stale table or column entries in policies.
	policyNames := make([]string, 0, len(policies))
	for name := range policies {
		policyNames = append(policyNames, name)
	}
	sort.Strings(policyNames)
	for _, name := range policyNames {
		meta, exists := tables[name]
		if !exists {
			findings = append(findings, Finding{
				Rule:    "ID010",
				Subject: name,
				Message: "stale IdentifierPolicies entry: table does not exist in migrated SQLite schema",
			})
			continue
		}
		pol := policies[name]
		for col := range pol.References {
			if _, ok := meta.Columns[col]; !ok {
				findings = append(findings, Finding{
					Rule:    "ID010",
					Subject: name + "." + col,
					Message: "stale References entry: column does not exist on table",
				})
			}
		}
		for col := range pol.TextReferences {
			if _, ok := meta.Columns[col]; !ok {
				findings = append(findings, Finding{
					Rule:    "ID010",
					Subject: name + "." + col,
					Message: "stale TextReferences entry: column does not exist on table",
				})
			}
		}
	}

	sortFindings(findings)
	return findings, nil
}

func inspectEntityTable(meta tableMeta) []Finding {
	var findings []Finding
	if len(meta.PKColumns) != 1 || meta.PKColumns[0].Name != "id" || normalizeSQLiteType(meta.PKColumns[0].Type) != "TEXT" {
		findings = append(findings, Finding{
			Rule:    "ID002",
			Subject: meta.Name,
			Message: "entity table must have a single TEXT primary key named id",
		})
	}
	upperDDL := strings.ToUpper(meta.CreateSQL)
	if strings.Contains(upperDDL, "AUTOINCREMENT") {
		findings = append(findings, Finding{
			Rule:    "ID003",
			Subject: meta.Name,
			Message: "entity table must not use AUTOINCREMENT",
		})
	}
	if !strings.Contains(meta.CreateSQL, identifier.SQLiteIDCheck) {
		findings = append(findings, Finding{
			Rule:    "ID004",
			Subject: meta.Name,
			Message: "entity table must enforce the canonical lowercase UUIDv7 CHECK constraint on id",
		})
	}
	return findings
}

func inspectTableReferences(meta tableMeta, pol TablePolicy, tables map[string]tableMeta) []Finding {
	var findings []Finding

	// ID005: declared SQLite foreign keys must match target column storage type.
	fkCols := make([]string, 0, len(meta.ForeignKeys))
	for col := range meta.ForeignKeys {
		fkCols = append(fkCols, col)
	}
	sort.Strings(fkCols)
	for _, colName := range fkCols {
		fk := meta.ForeignKeys[colName]
		col := meta.Columns[colName]
		targetTbl, ok := tables[fk.TargetTbl]
		if !ok {
			findings = append(findings, Finding{
				Rule:    "ID005",
				Subject: meta.Name + "." + colName,
				Message: fmt.Sprintf("foreign key references unknown table %q", fk.TargetTbl),
			})
			continue
		}
		targetColName := fk.TargetCol
		if targetColName == "" && len(targetTbl.PKColumns) == 1 {
			targetColName = targetTbl.PKColumns[0].Name
		}
		targetCol, ok := targetTbl.Columns[targetColName]
		if !ok {
			findings = append(findings, Finding{
				Rule:    "ID005",
				Subject: meta.Name + "." + colName,
				Message: fmt.Sprintf("foreign key references missing column %s.%s", fk.TargetTbl, targetColName),
			})
			continue
		}
		if normalizeSQLiteType(col.Type) != normalizeSQLiteType(targetCol.Type) {
			findings = append(findings, Finding{
				Rule:    "ID005",
				Subject: meta.Name + "." + colName,
				Message: fmt.Sprintf("foreign key type %s does not match target %s.%s (%s)", col.Type, fk.TargetTbl, targetColName, targetCol.Type),
			})
		}
	}

	// ID006: every non-PK *_id column must be backed by a FK, declared Reference, or reasoned TextReference.
	for _, colName := range meta.ColumnOrder {
		col := meta.Columns[colName]
		if col.PK > 0 || !strings.HasSuffix(colName, "_id") {
			continue
		}
		if _, hasFK := meta.ForeignKeys[colName]; hasFK {
			continue
		}
		if refTable, hasRef := pol.References[colName]; hasRef {
			targetTbl, exists := tables[refTable]
			if !exists {
				findings = append(findings, Finding{
					Rule:    "ID006",
					Subject: meta.Name + "." + colName,
					Message: fmt.Sprintf("declared reference target table %q does not exist", refTable),
				})
				continue
			}
			if len(targetTbl.PKColumns) == 1 && normalizeSQLiteType(col.Type) != normalizeSQLiteType(targetTbl.PKColumns[0].Type) {
				findings = append(findings, Finding{
					Rule:    "ID006",
					Subject: meta.Name + "." + colName,
					Message: fmt.Sprintf("column type %s does not match referenced table %s PK type %s", col.Type, refTable, targetTbl.PKColumns[0].Type),
				})
			}
			continue
		}
		if reason, hasTextRef := pol.TextReferences[colName]; hasTextRef {
			if strings.TrimSpace(reason) == "" {
				findings = append(findings, Finding{
					Rule:    "ID006",
					Subject: meta.Name + "." + colName,
					Message: "TextReferences exception must include a non-empty reason",
				})
			}
			if normalizeSQLiteType(col.Type) != "TEXT" {
				findings = append(findings, Finding{
					Rule:    "ID006",
					Subject: meta.Name + "." + colName,
					Message: fmt.Sprintf("TextReferences column must use TEXT storage, got %s", col.Type),
				})
			}
			continue
		}
		findings = append(findings, Finding{
			Rule:    "ID006",
			Subject: meta.Name + "." + colName,
			Message: "non-FK *_id column must declare a FOREIGN KEY, References target, or reasoned TextReferences exception",
		})
	}

	return findings
}

func loadSQLiteTables(ctx context.Context, db *sql.DB) (map[string]tableMeta, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT name, sql FROM sqlite_master
		WHERE type = 'table' AND name NOT LIKE 'sqlite_%'
		ORDER BY name ASC`)
	if err != nil {
		return nil, fmt.Errorf("list sqlite tables: %w", err)
	}
	defer func() { _ = rows.Close() }()

	result := map[string]tableMeta{}
	for rows.Next() {
		var name, createSQL string
		if err := rows.Scan(&name, &createSQL); err != nil {
			return nil, fmt.Errorf("scan sqlite_master: %w", err)
		}
		result[name] = tableMeta{
			Name:        name,
			CreateSQL:   createSQL,
			Columns:     map[string]tableColumn{},
			ForeignKeys: map[string]foreignKey{},
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for name, meta := range result {
		if err := populateTableMeta(ctx, db, &meta); err != nil {
			return nil, err
		}
		result[name] = meta
	}

	return result, nil
}

func populateTableMeta(ctx context.Context, db *sql.DB, meta *tableMeta) error {
	quoted := `"` + strings.ReplaceAll(meta.Name, `"`, `""`) + `"`
	colRows, err := db.QueryContext(ctx, `PRAGMA table_info(`+quoted+`)`)
	if err != nil {
		return fmt.Errorf("pragma table_info(%s): %w", meta.Name, err)
	}
	defer func() { _ = colRows.Close() }()
	for colRows.Next() {
		var cid, notNull, pk int
		var colName, colType string
		var dflt sql.NullString
		if err := colRows.Scan(&cid, &colName, &colType, &notNull, &dflt, &pk); err != nil {
			return fmt.Errorf("scan table_info(%s): %w", meta.Name, err)
		}
		tc := tableColumn{Name: colName, Type: colType, NotNull: notNull != 0, PK: pk}
		meta.Columns[colName] = tc
		meta.ColumnOrder = append(meta.ColumnOrder, colName)
		if pk > 0 {
			meta.PKColumns = append(meta.PKColumns, tc)
		}
	}
	if err := colRows.Err(); err != nil {
		return err
	}
	sort.Slice(meta.PKColumns, func(i, j int) bool { return meta.PKColumns[i].PK < meta.PKColumns[j].PK })

	fkRows, err := db.QueryContext(ctx, `PRAGMA foreign_key_list(`+quoted+`)`)
	if err != nil {
		return fmt.Errorf("pragma foreign_key_list(%s): %w", meta.Name, err)
	}
	defer func() { _ = fkRows.Close() }()
	for fkRows.Next() {
		var id, seq int
		var targetTbl, fromCol, onUpdate, onDelete, match string
		var targetCol sql.NullString
		if err := fkRows.Scan(&id, &seq, &targetTbl, &fromCol, &targetCol, &onUpdate, &onDelete, &match); err != nil {
			return fmt.Errorf("scan foreign_key_list(%s): %w", meta.Name, err)
		}
		meta.ForeignKeys[fromCol] = foreignKey{
			FromColumn: fromCol,
			TargetTbl:  targetTbl,
			TargetCol:  targetCol.String,
		}
	}
	return fkRows.Err()
}

func isValidKind(kind TableKind) bool {
	switch kind {
	case KindEntity, KindInternal, KindSingleton, KindNatural, KindSecurity:
		return true
	default:
		return false
	}
}

func normalizeSQLiteType(raw string) string {
	upper := strings.ToUpper(strings.TrimSpace(raw))
	if idx := strings.IndexByte(upper, '('); idx >= 0 {
		upper = strings.TrimSpace(upper[:idx])
	}
	switch {
	case strings.Contains(upper, "INT"):
		return "INTEGER"
	case strings.Contains(upper, "CHAR"), strings.Contains(upper, "CLOB"), strings.Contains(upper, "TEXT"):
		return "TEXT"
	case strings.Contains(upper, "BLOB"):
		return "BLOB"
	default:
		return upper
	}
}

func sortFindings(findings []Finding) {
	sort.Slice(findings, func(i, j int) bool {
		if findings[i].Rule != findings[j].Rule {
			return findings[i].Rule < findings[j].Rule
		}
		if findings[i].Subject != findings[j].Subject {
			return findings[i].Subject < findings[j].Subject
		}
		return findings[i].Message < findings[j].Message
	})
}
