package domain

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestNamingDocsUpToDate(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("failed to resolve caller path")
	}
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", "..", ".."))
	docPath := filepath.Join(repoRoot, "docs", "naming.md")
	want := RenderNamingDocsMarkdown()

	if os.Getenv("UPDATE_NAMING_DOCS") == "1" {
		if err := os.MkdirAll(filepath.Dir(docPath), 0o755); err != nil {
			t.Fatalf("mkdir docs: %v", err)
		}
		if err := os.WriteFile(docPath, []byte(want), 0o644); err != nil {
			t.Fatalf("write %s: %v", docPath, err)
		}
	}

	gotBytes, err := os.ReadFile(docPath)
	if err != nil {
		t.Fatalf("read %s failed (run `UPDATE_NAMING_DOCS=1 go test ./internal/domain -run TestNamingDocsUpToDate`): %v", docPath, err)
	}
	if string(gotBytes) != want {
		t.Fatalf("docs/naming.md is out of date with domain/refs.go & domain/naming.go; regenerate via: UPDATE_NAMING_DOCS=1 go test ./internal/domain -run TestNamingDocsUpToDate")
	}
}
