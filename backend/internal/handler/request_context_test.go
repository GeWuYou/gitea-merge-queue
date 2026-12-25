package handler_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestStrictHandlersUnwrapRequestContext verifies via Go AST inspection that every exported
// StrictServerInterface method on *Server calls requestContext(ctx) before passing context to
// store, policy, engine, updater, settings, notifier, or authSvc.
func TestStrictHandlersUnwrapRequestContext(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read handler dir: %v", err)
	}

	fset := token.NewFileSet()
	strictHandlerCount := 0
	var violations []string

	for _, ent := range entries {
		name := ent.Name()
		if ent.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Clean(name), nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || !isStrictServerHandler(fn) {
				continue
			}
			strictHandlerCount++
			violations = append(violations, auditHandlerRequestContext(fset, fn)...)
		}
	}

	if strictHandlerCount < 40 {
		t.Fatalf("expected at least 40 strict server handler methods, found %d", strictHandlerCount)
	}
	if len(violations) > 0 {
		t.Fatalf("found %d handler(s) passing raw gin context instead of requestContext(ctx):\n%s",
			len(violations), strings.Join(violations, "\n"))
	}
}

func isStrictServerHandler(fn *ast.FuncDecl) bool {
	if fn.Recv == nil || len(fn.Recv.List) != 1 || !fn.Name.IsExported() || fn.Body == nil {
		return false
	}
	star, ok := fn.Recv.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	recvIdent, ok := star.X.(*ast.Ident)
	if !ok || recvIdent.Name != "Server" {
		return false
	}
	if fn.Type.Params == nil || len(fn.Type.Params.List) != 2 {
		return false
	}
	if !isContextType(fn.Type.Params.List[0].Type) {
		return false
	}
	return isGeneratedRequestObject(fn.Type.Params.List[1].Type)
}

func isContextType(expr ast.Expr) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	x, ok := sel.X.(*ast.Ident)
	return ok && x.Name == "context" && sel.Sel.Name == "Context"
}

func isGeneratedRequestObject(expr ast.Expr) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	x, ok := sel.X.(*ast.Ident)
	return ok && x.Name == "generated" && strings.HasSuffix(sel.Sel.Name, "RequestObject")
}

var guardedServerDeps = map[string]bool{
	"store":    true,
	"policy":   true,
	"engine":   true,
	"updater":  true,
	"settings": true,
	"notifier": true,
	"authSvc":  true,
}

var guardedServerHelpers = map[string]bool{
	"countActiveHeads":            true,
	"computeLiveQueues":           true,
	"buildRepoQueueView":          true,
	"computeAnalytics":            true,
	"updateGlobalPolicyWithRetry": true,
	"actorToUserProfile":          true,
	"toCLITokenResponse":          true,
	"resolveNamingSampleContext":  true,
}

func auditHandlerRequestContext(fset *token.FileSet, fn *ast.FuncDecl) []string {
	recvName, ctxParam := extractRecvAndCtxParam(fn)
	if recvName == "" || ctxParam == "" || ctxParam == "_" {
		return nil
	}

	isRaw := true
	var violations []string
	for _, stmt := range fn.Body.List {
		if unwrapsCtxParam(stmt, ctxParam) {
			isRaw = false
		}
		if !isRaw {
			continue
		}
		violations = append(violations, findRawCtxViolations(fset, fn.Name.Name, stmt, recvName, ctxParam)...)
	}
	return violations
}

func extractRecvAndCtxParam(fn *ast.FuncDecl) (string, string) {
	recvName, ctxParam := "", ""
	if len(fn.Recv.List[0].Names) > 0 {
		recvName = fn.Recv.List[0].Names[0].Name
	}
	if len(fn.Type.Params.List[0].Names) > 0 {
		ctxParam = fn.Type.Params.List[0].Names[0].Name
	}
	return recvName, ctxParam
}

func unwrapsCtxParam(stmt ast.Stmt, ctxParam string) bool {
	assign, ok := stmt.(*ast.AssignStmt)
	if !ok {
		return false
	}
	for i, lhs := range assign.Lhs {
		ident, ok := lhs.(*ast.Ident)
		if ok && ident.Name == ctxParam && i < len(assign.Rhs) && isRequestContextCall(assign.Rhs[i]) {
			return true
		}
	}
	return false
}

func findRawCtxViolations(fset *token.FileSet, fnName string, stmt ast.Stmt, recvName, ctxParam string) []string {
	var violations []string
	ast.Inspect(stmt, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		target, guarded := guardedCallTarget(call, recvName)
		if !guarded {
			return true
		}
		for _, arg := range call.Args {
			if id, ok := arg.(*ast.Ident); ok && id.Name == ctxParam {
				pos := fset.Position(call.Pos())
				violations = append(violations, pos.String()+": "+fnName+" passes raw "+ctxParam+" to "+target)
			}
		}
		return true
	})
	return violations
}

func isRequestContextCall(expr ast.Expr) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	ident, ok := call.Fun.(*ast.Ident)
	return ok && ident.Name == "requestContext"
}

func guardedCallTarget(call *ast.CallExpr, recvName string) (string, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	// Pattern 1: s.<dep>.<Method>(...)
	if depSel, ok := sel.X.(*ast.SelectorExpr); ok {
		if recv, ok := depSel.X.(*ast.Ident); ok && recv.Name == recvName && guardedServerDeps[depSel.Sel.Name] {
			return recvName + "." + depSel.Sel.Name + "." + sel.Sel.Name, true
		}
	}
	// Pattern 2: s.<helper>(...)
	if recv, ok := sel.X.(*ast.Ident); ok && recv.Name == recvName && guardedServerHelpers[sel.Sel.Name] {
		return recvName + "." + sel.Sel.Name, true
	}
	return "", false
}
