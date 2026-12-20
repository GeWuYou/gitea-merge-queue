// Command id-check audits SQLite schemas and Go sources for identifier governance rules.
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/GeWuYou/mergerail/internal/idguard"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
)

func main() {
	ctx := context.Background()

	st, err := sqlite.Open(ctx, ":memory:")
	if err != nil {
		fmt.Fprintf(os.Stderr, "id-check: open :memory: sqlite store: %v\n", err)
		os.Exit(1)
	}
	defer func() { _ = st.Close() }()

	schemaFindings, err := idguard.InspectSQLiteDB(ctx, st.DB(), sqlite.IdentifierPolicies)
	if err != nil {
		fmt.Fprintf(os.Stderr, "id-check: inspect sqlite schema: %v\n", err)
		os.Exit(1)
	}

	backendRoot, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "id-check: resolve cwd: %v\n", err)
		os.Exit(1)
	}
	if _, statErr := os.Stat(filepath.Join(backendRoot, "go.mod")); statErr != nil {
		candidate := filepath.Join(backendRoot, "backend")
		if _, cErr := os.Stat(filepath.Join(candidate, "go.mod")); cErr == nil {
			backendRoot = candidate
		}
	}

	sourceFindings, err := idguard.InspectSources(backendRoot)
	if err != nil {
		fmt.Fprintf(os.Stderr, "id-check: inspect Go sources: %v\n", err)
		os.Exit(1)
	}

	all := append(schemaFindings, sourceFindings...)
	if len(all) > 0 {
		for _, f := range all {
			fmt.Fprintln(os.Stderr, f.String())
		}
		fmt.Fprintf(os.Stderr, "id-check: FAILED with %d violation(s)\n", len(all))
		os.Exit(1)
	}

	fmt.Printf("id-check: OK (%d SQLite tables classified, backend Go AST clean)\n", len(sqlite.IdentifierPolicies))
}
