// Package sqlguard enforces Go AST SQL safety invariants across production
// backend sources: SQL001 (forbid SELECT/RETURNING *) and SQL002 (forbid
// fmt.Sprintf and dynamic non-constant SQL query assembly).
package sqlguard

import (
	"bufio"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Query is a statically resolved production SQL statement with its source site.
type Query struct {
	Path string
	Line int
	SQL  string
}

// SourceReport aggregates statically resolved queries and SQL001/SQL002 findings.
type SourceReport struct {
	Queries  []Query
	Findings []string
}

type sourceFile struct {
	path    string
	pkg     string
	node    *ast.File
	imports map[string]string
}

type constDef struct {
	expr    ast.Expr
	imports map[string]string
}

type projectIndex struct {
	modulePath string
	constants  map[string]map[string]constDef
	embedVars  map[string]map[string]bool
}

// InspectSources audits handwritten production Go files under backend/internal
// and backend/cmd, excluding tests, generated files, sqlguard, and idguard.
func InspectSources(backend string) (SourceReport, error) {
	var report SourceReport
	absBackend, err := filepath.Abs(backend)
	if err != nil {
		return report, err
	}
	idx := &projectIndex{
		modulePath: readModulePath(filepath.Join(absBackend, "go.mod")),
		constants:  map[string]map[string]constDef{},
		embedVars:  map[string]map[string]bool{},
	}

	fset := token.NewFileSet()
	var files []sourceFile
	for _, rootName := range []string{"internal", "cmd"} {
		rootDir := filepath.Join(absBackend, rootName)
		if _, statErr := os.Stat(rootDir); errors.Is(statErr, os.ErrNotExist) {
			continue
		}
		walkErr := filepath.WalkDir(rootDir, func(path string, entry fs.DirEntry, wErr error) error {
			return collectSourceFile(absBackend, fset, &files, idx, path, entry, wErr)
		})
		if walkErr != nil {
			return report, walkErr
		}
	}

	seenQueries := map[string]bool{}
	seenFindings := map[string]bool{}
	for _, file := range files {
		inspectSourceFile(file, fset, idx, seenQueries, seenFindings, &report)
	}
	sort.Strings(report.Findings)
	return report, nil
}

func readModulePath(goModPath string) string {
	f, err := os.Open(goModPath) //nolint:gosec // G304: reads backend/go.mod to map internal import paths
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if after, ok := strings.CutPrefix(line, "module "); ok {
			return strings.TrimSpace(after)
		}
	}
	return ""
}

func shouldSkipDir(relSlash string) bool {
	base := filepath.Base(relSlash)
	if strings.HasPrefix(base, ".") || base == "vendor" || base == "testdata" {
		return true
	}
	switch relSlash {
	case "internal/api/generated", "internal/sqlguard", "internal/idguard":
		return true
	}
	return strings.HasPrefix(relSlash, "internal/api/generated/") ||
		strings.HasPrefix(relSlash, "internal/sqlguard/") ||
		strings.HasPrefix(relSlash, "internal/idguard/")
}

func collectSourceFile(backend string, fset *token.FileSet, files *[]sourceFile, idx *projectIndex, path string, entry fs.DirEntry, walkErr error) error {
	if walkErr != nil {
		return walkErr
	}
	rel, err := filepath.Rel(backend, path)
	if err != nil {
		return err
	}
	rel = filepath.ToSlash(rel)
	if entry.IsDir() {
		if shouldSkipDir(rel) {
			return filepath.SkipDir
		}
		return nil
	}
	if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
		return nil
	}
	file, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
	if err != nil {
		return err
	}
	if ast.IsGenerated(file) {
		return nil
	}
	imports := collectFileImports(file)
	pkg := filepath.ToSlash(filepath.Dir(rel))
	*files = append(*files, sourceFile{path: rel, pkg: pkg, node: file, imports: imports})

	if idx.constants[pkg] == nil {
		idx.constants[pkg] = map[string]constDef{}
	}
	if idx.embedVars[pkg] == nil {
		idx.embedVars[pkg] = map[string]bool{}
	}
	for _, decl := range file.Decls {
		collectPackageDecl(decl, pkg, imports, idx)
	}
	return nil
}

func collectFileImports(file *ast.File) map[string]string {
	imports := map[string]string{}
	for _, imp := range file.Imports {
		importPath, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		alias := filepath.Base(importPath)
		if imp.Name != nil {
			alias = imp.Name.Name
		}
		imports[alias] = importPath
	}
	return imports
}

func collectPackageDecl(decl ast.Decl, pkg string, imports map[string]string, idx *projectIndex) {
	gen, ok := decl.(*ast.GenDecl)
	if !ok {
		return
	}
	switch gen.Tok {
	case token.CONST:
		for _, spec := range gen.Specs {
			value, ok := spec.(*ast.ValueSpec)
			if !ok || len(value.Names) != len(value.Values) {
				continue
			}
			for i, name := range value.Names {
				idx.constants[pkg][name.Name] = constDef{expr: value.Values[i], imports: imports}
			}
		}
	case token.VAR:
		for _, spec := range gen.Specs {
			value, ok := spec.(*ast.ValueSpec)
			if !ok || !isEmbedFSType(value.Type, imports) {
				continue
			}
			for _, name := range value.Names {
				idx.embedVars[pkg][name.Name] = true
			}
		}
	}
}

func isEmbedFSType(expr ast.Expr, imports map[string]string) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "FS" {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && imports[id.Name] == "embed"
}

func inspectSourceFile(file sourceFile, fset *token.FileSet, idx *projectIndex, seenQueries, seenFindings map[string]bool, report *SourceReport) {
	addFinding := func(msg string) {
		if !seenFindings[msg] {
			seenFindings[msg] = true
			report.Findings = append(report.Findings, msg)
		}
	}
	checkWildcard := func(value string, pos token.Pos) {
		tokens := sqlTokens(value)
		if isStatement(tokens) && wildcardProjection(tokens) {
			addFinding(fmt.Sprintf("%s:%d SQL001: enumerate SELECT/RETURNING columns; COUNT(*) is allowed", file.path, fset.Position(pos).Line))
		}
	}

	// Scan raw literals so a dynamic suffix never hides SELECT */RETURNING *.
	ast.Inspect(file.node, func(node ast.Node) bool {
		if lit, ok := node.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if value, err := strconv.Unquote(lit.Value); err == nil {
				checkWildcard(value, lit.Pos())
			}
		}
		return true
	})

	for _, decl := range file.node.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		analyzer := newFuncAnalyzer(file, fset, idx, fn)
		analyzer.inspect(seenQueries, report, addFinding, checkWildcard)
	}
}
