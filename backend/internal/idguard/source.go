package idguard

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var (
	uuidPatternHints = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\[0-9a-f\]\{8\}-\[0-9a-f\]\{4\}`),
		regexp.MustCompile(`(?i)7\[0-9a-f\]`),
		regexp.MustCompile(`(?i)\[89ab\]\[0-9a-f\]`),
	}
	idFactoryNameRe = regexp.MustCompile(`(?i)^(new|gen|generate|next|make|create|build)[A-Za-z0-9_]*id$`)
)

// InspectSources audits handwritten production Go files under backendRoot (rules ID007-ID009).
func InspectSources(backendRoot string) ([]Finding, error) {
	absRoot, err := filepath.Abs(backendRoot)
	if err != nil {
		return nil, err
	}

	fset := token.NewFileSet()
	var findings []Finding

	err = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, relErr := filepath.Rel(absRoot, path)
		if relErr != nil {
			return relErr
		}
		relSlash := filepath.ToSlash(rel)

		if d.IsDir() {
			if shouldSkipDir(relSlash) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		if isApprovedGeneratorFile(relSlash) {
			return nil
		}

		file, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			return fmt.Errorf("parse %s: %w", relSlash, parseErr)
		}
		findings = append(findings, inspectGoFile(fset, relSlash, file)...)
		return nil
	})
	if err != nil {
		return nil, err
	}

	sortFindings(findings)
	return findings, nil
}

func shouldSkipDir(relSlash string) bool {
	if relSlash == "." {
		return false
	}
	base := filepath.Base(relSlash)
	if strings.HasPrefix(base, ".") || base == "vendor" || base == "testdata" {
		return true
	}
	switch relSlash {
	case "api", "tools", "internal/api/generated", "internal/idguard":
		return true
	}
	return strings.HasPrefix(relSlash, "internal/api/generated/") ||
		strings.HasPrefix(relSlash, "internal/idguard/")
}

func isApprovedGeneratorFile(relSlash string) bool {
	return strings.HasPrefix(relSlash, "internal/identifier/") ||
		strings.HasPrefix(relSlash, "internal/businessid/") ||
		strings.HasPrefix(relSlash, "internal/diagnosticid/")
}

func inspectGoFile(fset *token.FileSet, relSlash string, file *ast.File) []Finding {
	importsByAlias, findings := collectImportsAndAuditUUID(fset, relSlash, file)

	ast.Inspect(file, func(n ast.Node) bool {
		if f := inspectGoNode(fset, relSlash, n, importsByAlias); f != nil {
			findings = append(findings, *f)
		}
		return true
	})

	return findings
}

func collectImportsAndAuditUUID(fset *token.FileSet, relSlash string, file *ast.File) (map[string]string, []Finding) {
	importsByAlias := map[string]string{}
	var findings []Finding
	for _, imp := range file.Imports {
		importPath, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		alias := filepath.Base(importPath)
		if imp.Name != nil {
			alias = imp.Name.Name
		}
		importsByAlias[alias] = importPath

		// ID007: no direct github.com/google/uuid imports outside internal/identifier.
		if importPath == "github.com/google/uuid" {
			pos := fset.Position(imp.Pos())
			findings = append(findings, Finding{
				Rule:    "ID007",
				Subject: fmt.Sprintf("%s:%d", relSlash, pos.Line),
				Message: "direct github.com/google/uuid import is forbidden outside internal/identifier; use businessid or diagnosticid",
			})
		}
	}
	return importsByAlias, findings
}

func inspectGoNode(fset *token.FileSet, relSlash string, n ast.Node, importsByAlias map[string]string) *Finding {
	switch node := n.(type) {
	case *ast.CallExpr:
		return checkUUIDCallExpr(fset, relSlash, node, importsByAlias)
	case *ast.FuncDecl:
		return checkAdHocIDFactory(fset, relSlash, node, importsByAlias)
	case *ast.BasicLit:
		return checkUUIDRegexLiteral(fset, relSlash, node)
	case *ast.BinaryExpr:
		return checkLen36BinaryExpr(fset, relSlash, node)
	default:
		return nil
	}
}

func checkUUIDCallExpr(fset *token.FileSet, relSlash string, node *ast.CallExpr, importsByAlias map[string]string) *Finding {
	// ID007: catch uuid.New* / uuid.Must* calls even via aliased imports.
	sel, ok := node.Fun.(*ast.SelectorExpr)
	if !ok {
		return nil
	}
	ident, ok := sel.X.(*ast.Ident)
	if !ok {
		return nil
	}
	if importsByAlias[ident.Name] != "github.com/google/uuid" {
		return nil
	}
	if !strings.HasPrefix(sel.Sel.Name, "New") && !strings.HasPrefix(sel.Sel.Name, "Must") {
		return nil
	}
	pos := fset.Position(node.Pos())
	return &Finding{
		Rule:    "ID007",
		Subject: fmt.Sprintf("%s:%d", relSlash, pos.Line),
		Message: fmt.Sprintf("uuid.%s is forbidden outside internal/identifier", sel.Sel.Name),
	}
}

func checkAdHocIDFactory(fset *token.FileSet, relSlash string, node *ast.FuncDecl, importsByAlias map[string]string) *Finding {
	// ID008: forbid local ad-hoc ID factories synthesizing IDs from clock/random/hash/format/counters.
	if node.Body == nil || !idFactoryNameRe.MatchString(node.Name.Name) {
		return nil
	}
	synth := detectAdHocIDSynthesis(node.Body, importsByAlias)
	if synth == "" {
		return nil
	}
	pos := fset.Position(node.Pos())
	return &Finding{
		Rule:    "ID008",
		Subject: fmt.Sprintf("%s:%d", relSlash, pos.Line),
		Message: fmt.Sprintf("local ID factory %s synthesizes IDs via %s instead of businessid/diagnosticid", node.Name.Name, synth),
	}
}

func checkUUIDRegexLiteral(fset *token.FileSet, relSlash string, node *ast.BasicLit) *Finding {
	// ID009: forbid duplicated UUIDv7 regex/glob patterns outside internal/identifier.
	if node.Kind != token.STRING {
		return nil
	}
	val, err := strconv.Unquote(node.Value)
	if err != nil {
		return nil
	}
	for _, re := range uuidPatternHints {
		if re.MatchString(val) {
			pos := fset.Position(node.Pos())
			return &Finding{
				Rule:    "ID009",
				Subject: fmt.Sprintf("%s:%d", relSlash, pos.Line),
				Message: "duplicated UUIDv7 regex/pattern outside internal/identifier; reuse businessid.Valid or diagnosticid.Valid",
			}
		}
	}
	return nil
}

func checkLen36BinaryExpr(fset *token.FileSet, relSlash string, node *ast.BinaryExpr) *Finding {
	// ID009: forbid manual fixed len(x) == 36 / len(x) != 36 UUID validators outside approved packages.
	if (node.Op != token.EQL && node.Op != token.NEQ) || !isLenEquals36(node) {
		return nil
	}
	pos := fset.Position(node.Pos())
	return &Finding{
		Rule:    "ID009",
		Subject: fmt.Sprintf("%s:%d", relSlash, pos.Line),
		Message: "manual len(x) == 36 UUID validation is forbidden; use businessid.Valid or diagnosticid.Valid",
	}
}

func detectAdHocIDSynthesis(body *ast.BlockStmt, imports map[string]string) string {
	var found string
	ast.Inspect(body, func(n ast.Node) bool {
		if found != "" {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		ident, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		pkg := imports[ident.Name]
		switch pkg {
		case "crypto/rand", "math/rand", "math/rand/v2", "crypto/sha256", "crypto/sha512", "crypto/md5", "hash/fnv":
			found = pkg + "." + sel.Sel.Name
		case "time":
			if sel.Sel.Name == "Now" {
				found = "time.Now"
			}
		case "fmt":
			if sel.Sel.Name == "Sprintf" {
				found = "fmt.Sprintf"
			}
		case "sync/atomic":
			found = "sync/atomic." + sel.Sel.Name
		}
		return true
	})
	return found
}

func isLenEquals36(bin *ast.BinaryExpr) bool {
	return (isLenCall(bin.X) && isIntLit36(bin.Y)) || (isLenCall(bin.Y) && isIntLit36(bin.X))
}

func isLenCall(expr ast.Expr) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return false
	}
	ident, ok := call.Fun.(*ast.Ident)
	return ok && ident.Name == "len"
}

func isIntLit36(expr ast.Expr) bool {
	lit, ok := expr.(*ast.BasicLit)
	return ok && lit.Kind == token.INT && lit.Value == "36"
}
