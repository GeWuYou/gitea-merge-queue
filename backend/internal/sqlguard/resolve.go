package sqlguard

import (
	"fmt"
	"go/ast"
	"go/token"
	"strconv"
	"strings"
)

type writeKind int

const (
	writeDeclZero writeKind = iota
	writeAssign
	writeAddAssign
	writeRangeVal
	writeOther
)

type varWrite struct {
	kind writeKind
	expr ast.Expr
}

type funcAnalyzer struct {
	file          sourceFile
	fset          *token.FileSet
	idx           *projectIndex
	fn            *ast.FuncDecl
	params        map[string]bool
	ginCtxParams  map[string]bool
	writes        map[string][]varWrite
	tainted       map[string]bool
	embedReadVars map[string]bool
}

func newFuncAnalyzer(file sourceFile, fset *token.FileSet, idx *projectIndex, fn *ast.FuncDecl) *funcAnalyzer {
	fa := &funcAnalyzer{
		file:          file,
		fset:          fset,
		idx:           idx,
		fn:            fn,
		params:        map[string]bool{},
		ginCtxParams:  map[string]bool{},
		writes:        map[string][]varWrite{},
		tainted:       map[string]bool{},
		embedReadVars: map[string]bool{},
	}
	fa.recordFieldList(fn.Recv)
	if fn.Type != nil {
		fa.recordFieldList(fn.Type.Params)
	}
	ast.Inspect(fn.Body, fa.collectBodyFacts)
	return fa
}

func (fa *funcAnalyzer) recordFieldList(fields *ast.FieldList) {
	if fields == nil {
		return
	}
	for _, field := range fields.List {
		isGin := isGinContextType(field.Type, fa.file.imports)
		for _, name := range field.Names {
			fa.params[name.Name] = true
			if isGin {
				fa.ginCtxParams[name.Name] = true
			}
		}
	}
}

func isGinContextType(expr ast.Expr, imports map[string]string) bool {
	star, ok := expr.(*ast.StarExpr)
	if !ok {
		return false
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Context" {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && imports[id.Name] == "github.com/gin-gonic/gin"
}

func (fa *funcAnalyzer) collectBodyFacts(node ast.Node) bool {
	switch n := node.(type) {
	case *ast.FuncLit:
		if n.Type != nil {
			fa.recordFieldList(n.Type.Params)
		}
	case *ast.ValueSpec:
		for i, name := range n.Names {
			if len(n.Values) == 0 {
				fa.writes[name.Name] = append(fa.writes[name.Name], varWrite{kind: writeDeclZero})
			} else if len(n.Values) == len(n.Names) {
				fa.writes[name.Name] = append(fa.writes[name.Name], varWrite{kind: writeAssign, expr: n.Values[i]})
			} else {
				fa.writes[name.Name] = append(fa.writes[name.Name], varWrite{kind: writeOther})
			}
		}
	case *ast.AssignStmt:
		fa.collectAssign(n)
	case *ast.RangeStmt:
		if id, ok := n.Value.(*ast.Ident); ok && id.Name != "_" {
			fa.writes[id.Name] = append(fa.writes[id.Name], varWrite{kind: writeRangeVal, expr: n.X})
		}
	case *ast.UnaryExpr:
		if n.Op == token.AND {
			if id, ok := n.X.(*ast.Ident); ok {
				fa.tainted[id.Name] = true
			}
		}
	}
	return true
}

func (fa *funcAnalyzer) collectAssign(stmt *ast.AssignStmt) {
	// Detect single-source `raw, err := migrationsFS.ReadFile(...)` from embed.FS.
	if (stmt.Tok == token.DEFINE || stmt.Tok == token.ASSIGN) && len(stmt.Lhs) == 2 && len(stmt.Rhs) == 1 {
		if id, ok := stmt.Lhs[0].(*ast.Ident); ok && fa.isEmbedFSReadFileCall(stmt.Rhs[0]) {
			fa.embedReadVars[id.Name] = true
			fa.writes[id.Name] = append(fa.writes[id.Name], varWrite{kind: writeOther})
			return
		}
	}

	for i, lhs := range stmt.Lhs {
		if idxExpr, ok := lhs.(*ast.IndexExpr); ok {
			if id, ok := idxExpr.X.(*ast.Ident); ok {
				fa.tainted[id.Name] = true
			}
			continue
		}
		id, ok := lhs.(*ast.Ident)
		if !ok || id.Name == "_" {
			continue
		}
		if len(stmt.Rhs) != len(stmt.Lhs) {
			fa.writes[id.Name] = append(fa.writes[id.Name], varWrite{kind: writeOther})
			continue
		}
		switch stmt.Tok {
		case token.DEFINE, token.ASSIGN:
			fa.writes[id.Name] = append(fa.writes[id.Name], varWrite{kind: writeAssign, expr: stmt.Rhs[i]})
		case token.ADD_ASSIGN:
			fa.writes[id.Name] = append(fa.writes[id.Name], varWrite{kind: writeAddAssign, expr: stmt.Rhs[i]})
		default:
			fa.writes[id.Name] = append(fa.writes[id.Name], varWrite{kind: writeOther})
		}
	}
}

func (fa *funcAnalyzer) isEmbedFSReadFileCall(expr ast.Expr) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "ReadFile" {
		return false
	}
	recv, ok := sel.X.(*ast.Ident)
	return ok && fa.idx.embedVars[fa.file.pkg][recv.Name]
}

func (fa *funcAnalyzer) inspect(seenQueries map[string]bool, report *SourceReport, addFinding func(string), checkWildcard func(string, token.Pos)) {
	ast.Inspect(fa.fn.Body, func(node ast.Node) bool {
		if call, ok := node.(*ast.CallExpr); ok {
			fa.inspectCall(call, seenQueries, report, addFinding, checkWildcard)
		}
		return true
	})
}

func (fa *funcAnalyzer) inspectCall(call *ast.CallExpr, seenQueries map[string]bool, report *SourceReport, addFinding func(string), checkWildcard func(string, token.Pos)) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return
	}
	line := fa.fset.Position(call.Pos()).Line
	if fa.isFmtSprintf(sel) {
		fa.checkFmtSprintfCall(call, line, addFinding)
		return
	}
	queryArg, isSQLCall := fa.sqlCallQueryArg(call, sel)
	if !isSQLCall {
		return
	}
	values, ok := fa.resolveExprs(queryArg, fa.file.pkg, fa.file.imports, map[string]bool{}, 0)
	if !ok {
		addFinding(fmt.Sprintf("%s:%d SQL002: %s query must be statically assembled without fmt.Sprintf or dynamic string concatenation", fa.file.path, line, sel.Sel.Name))
		return
	}
	fa.recordResolvedQueries(values, call.Pos(), line, seenQueries, report, checkWildcard)
}

func (fa *funcAnalyzer) checkFmtSprintfCall(call *ast.CallExpr, line int, addFinding func(string)) {
	if len(call.Args) == 0 {
		return
	}
	templates, ok := fa.resolveExprs(call.Args[0], fa.file.pkg, fa.file.imports, map[string]bool{}, 0)
	if !ok {
		return
	}
	for _, tmpl := range templates {
		if unsafeSQLFormat(tmpl) {
			addFinding(fmt.Sprintf("%s:%d SQL002: fmt.Sprintf must not construct SQL; use static SQL with ? bind parameters", fa.file.path, line))
			return
		}
	}
}

func (fa *funcAnalyzer) recordResolvedQueries(values []string, pos token.Pos, line int, seenQueries map[string]bool, report *SourceReport, checkWildcard func(string, token.Pos)) {
	for _, val := range values {
		if val == "" {
			continue
		}
		checkWildcard(val, pos)
		if !isSQLStatement(sqlTokens(val)) {
			continue
		}
		key := fa.file.path + "\x00" + val
		if !seenQueries[key] {
			seenQueries[key] = true
			report.Queries = append(report.Queries, Query{Path: fa.file.path, Line: line, SQL: val})
		}
	}
}

func (fa *funcAnalyzer) isFmtSprintf(sel *ast.SelectorExpr) bool {
	if sel.Sel.Name != "Sprintf" {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && fa.file.imports[id.Name] == "fmt"
}

func (fa *funcAnalyzer) sqlCallQueryArg(call *ast.CallExpr, sel *ast.SelectorExpr) (ast.Expr, bool) {
	switch sel.Sel.Name {
	case "QueryContext", "QueryRowContext", "ExecContext", "PrepareContext":
		if len(call.Args) >= 2 {
			return call.Args[1], true
		}
	case "Query", "QueryRow", "Exec", "Prepare":
		if len(call.Args) >= 1 {
			if sel.Sel.Name == "Query" && len(call.Args) == 1 {
				if recv, ok := sel.X.(*ast.Ident); ok && fa.ginCtxParams[recv.Name] {
					return nil, false
				}
			}
			return call.Args[0], true
		}
	}
	return nil, false
}

func (fa *funcAnalyzer) resolveExprs(expr ast.Expr, pkg string, imports map[string]string, visiting map[string]bool, depth int) ([]string, bool) {
	if depth > 32 || expr == nil {
		return nil, false
	}
	switch v := expr.(type) {
	case *ast.BasicLit:
		if v.Kind == token.STRING {
			s, err := strconv.Unquote(v.Value)
			if err != nil {
				return nil, false
			}
			return []string{s}, true
		}
	case *ast.ParenExpr:
		return fa.resolveExprs(v.X, pkg, imports, visiting, depth+1)
	case *ast.BinaryExpr:
		if v.Op == token.ADD {
			left, okL := fa.resolveExprs(v.X, pkg, imports, visiting, depth+1)
			right, okR := fa.resolveExprs(v.Y, pkg, imports, visiting, depth+1)
			if okL && okR {
				return []string{strings.Join(left, " ") + strings.Join(right, " ")}, true
			}
		}
	case *ast.SelectorExpr:
		return fa.resolvePackageConstSelector(v, imports, visiting, depth+1)
	case *ast.CallExpr:
		return fa.resolveCallExpr(v, pkg, imports, visiting, depth+1)
	case *ast.Ident:
		return fa.resolveIdent(v.Name, pkg, imports, visiting, depth+1)
	}
	return nil, false
}

func (fa *funcAnalyzer) resolvePackageConstSelector(sel *ast.SelectorExpr, imports map[string]string, visiting map[string]bool, depth int) ([]string, bool) {
	id, ok := sel.X.(*ast.Ident)
	if !ok {
		return nil, false
	}
	impPath, ok := imports[id.Name]
	if !ok || fa.idx.modulePath == "" {
		return nil, false
	}
	prefix := fa.idx.modulePath + "/"
	targetPkg, ok := strings.CutPrefix(impPath, prefix)
	if !ok {
		return nil, false
	}
	def, ok := fa.idx.constants[targetPkg][sel.Sel.Name]
	if !ok {
		return nil, false
	}
	return fa.resolveExprs(def.expr, targetPkg, def.imports, visiting, depth+1)
}

func (fa *funcAnalyzer) resolveCallExpr(call *ast.CallExpr, pkg string, imports map[string]string, visiting map[string]bool, depth int) ([]string, bool) {
	if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "string" && len(call.Args) == 1 {
		if arg, ok := call.Args[0].(*ast.Ident); ok && fa.embedReadVars[arg.Name] && !fa.tainted[arg.Name] && len(fa.writes[arg.Name]) == 1 {
			return []string{""}, true
		}
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Join" || len(call.Args) != 2 {
		return nil, false
	}
	recv, ok := sel.X.(*ast.Ident)
	if !ok || imports[recv.Name] != "strings" {
		return nil, false
	}
	elems, okElems := fa.resolveSliceExpr(call.Args[0], "", pkg, imports, visiting, depth+1)
	seps, okSep := fa.resolveExprs(call.Args[1], pkg, imports, visiting, depth+1)
	if !okElems || !okSep || len(seps) == 0 {
		return nil, false
	}
	return []string{strings.Join(elems, seps[0])}, true
}

func (fa *funcAnalyzer) resolveIdent(name, pkg string, imports map[string]string, visiting map[string]bool, depth int) ([]string, bool) {
	if pkg == fa.file.pkg {
		if writes, hasLocal := fa.writes[name]; hasLocal {
			if fa.tainted[name] || visiting[name] {
				return nil, false
			}
			visiting[name] = true
			defer delete(visiting, name)
			return fa.resolveLocalWrites(writes, pkg, imports, visiting, depth+1)
		}
		if fa.params[name] {
			return nil, false
		}
	}
	if def, ok := fa.idx.constants[pkg][name]; ok {
		key := pkg + "." + name
		if visiting[key] {
			return nil, false
		}
		visiting[key] = true
		defer delete(visiting, key)
		return fa.resolveExprs(def.expr, pkg, def.imports, visiting, depth+1)
	}
	return nil, false
}

func (fa *funcAnalyzer) resolveLocalWrites(writes []varWrite, pkg string, imports map[string]string, visiting map[string]bool, depth int) ([]string, bool) {
	if len(writes) == 1 && writes[0].kind == writeRangeVal {
		return fa.resolveSliceExpr(writes[0].expr, "", pkg, imports, visiting, depth+1)
	}
	var combined strings.Builder
	for _, w := range writes {
		switch w.kind {
		case writeDeclZero:
			continue
		case writeAssign, writeAddAssign:
			vals, ok := fa.resolveExprs(w.expr, pkg, imports, visiting, depth+1)
			if !ok {
				return nil, false
			}
			for _, s := range vals {
				if combined.Len() > 0 && s != "" && !strings.HasPrefix(s, " ") {
					combined.WriteByte(' ')
				}
				combined.WriteString(s)
			}
		default:
			return nil, false
		}
	}
	return []string{combined.String()}, true
}

func (fa *funcAnalyzer) resolveSliceExpr(expr ast.Expr, selfName, pkg string, imports map[string]string, visiting map[string]bool, depth int) ([]string, bool) {
	if depth > 32 || expr == nil {
		return nil, false
	}
	switch v := expr.(type) {
	case *ast.CompositeLit:
		return fa.resolveSliceCompositeLit(v, pkg, imports, visiting, depth+1)
	case *ast.CallExpr:
		return fa.resolveSliceCallExpr(v, selfName, pkg, imports, visiting, depth+1)
	case *ast.Ident:
		if v.Name == "nil" || (selfName != "" && v.Name == selfName) {
			return nil, true
		}
		return fa.resolveSliceIdent(v.Name, pkg, imports, visiting, depth+1)
	}
	return nil, false
}

func (fa *funcAnalyzer) resolveSliceCompositeLit(lit *ast.CompositeLit, pkg string, imports map[string]string, visiting map[string]bool, depth int) ([]string, bool) {
	if !isStringSliceType(lit.Type) {
		return nil, false
	}
	var out []string
	for _, elt := range lit.Elts {
		vals, ok := fa.resolveExprs(elt, pkg, imports, visiting, depth)
		if !ok {
			return nil, false
		}
		out = append(out, vals...)
	}
	return out, true
}

func (fa *funcAnalyzer) resolveSliceCallExpr(call *ast.CallExpr, selfName, pkg string, imports map[string]string, visiting map[string]bool, depth int) ([]string, bool) {
	if isStringSliceType(call.Fun) && len(call.Args) == 1 {
		id, ok := call.Args[0].(*ast.Ident)
		return nil, ok && id.Name == "nil"
	}
	if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "append" && len(call.Args) >= 1 {
		return fa.resolveAppendCall(call, selfName, pkg, imports, visiting, depth)
	}
	return nil, false
}

func (fa *funcAnalyzer) resolveAppendCall(call *ast.CallExpr, selfName, pkg string, imports map[string]string, visiting map[string]bool, depth int) ([]string, bool) {
	base, ok := fa.resolveSliceExpr(call.Args[0], selfName, pkg, imports, visiting, depth+1)
	if !ok {
		return nil, false
	}
	out := append([]string(nil), base...)
	for i := 1; i < len(call.Args); i++ {
		arg := call.Args[i]
		if i == len(call.Args)-1 && call.Ellipsis.IsValid() {
			more, okMore := fa.resolveSliceExpr(arg, "", pkg, imports, visiting, depth+1)
			if !okMore {
				return nil, false
			}
			out = append(out, more...)
			continue
		}
		vals, okVal := fa.resolveExprs(arg, pkg, imports, visiting, depth+1)
		if !okVal {
			return nil, false
		}
		out = append(out, vals...)
	}
	return out, true
}

func (fa *funcAnalyzer) resolveSliceIdent(name, pkg string, imports map[string]string, visiting map[string]bool, depth int) ([]string, bool) {
	if pkg != fa.file.pkg || fa.tainted[name] || fa.params[name] {
		return nil, false
	}
	writes, ok := fa.writes[name]
	if !ok || visiting["slice:"+name] {
		return nil, false
	}
	visiting["slice:"+name] = true
	defer delete(visiting, "slice:"+name)

	var out []string
	for _, w := range writes {
		switch w.kind {
		case writeDeclZero:
			continue
		case writeAssign:
			elems, okElems := fa.resolveSliceExpr(w.expr, name, pkg, imports, visiting, depth+1)
			if !okElems {
				return nil, false
			}
			out = append(out, elems...)
		default:
			return nil, false
		}
	}
	return out, true
}

func isStringSliceType(expr ast.Expr) bool {
	arr, ok := expr.(*ast.ArrayType)
	if !ok || arr.Len != nil {
		return false
	}
	elt, ok := arr.Elt.(*ast.Ident)
	return ok && elt.Name == "string"
}
