// Command sql-check enforces Go AST SQL safety invariants (SQL001/SQL002) across backend sources.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/GeWuYou/mergerail/internal/sqlguard"
)

func main() {
	backendRoot, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "sql-check: resolve cwd: %v\n", err)
		os.Exit(1)
	}
	if _, statErr := os.Stat(filepath.Join(backendRoot, "go.mod")); statErr != nil {
		candidate := filepath.Join(backendRoot, "backend")
		if _, cErr := os.Stat(filepath.Join(candidate, "go.mod")); cErr == nil {
			backendRoot = candidate
		}
	}

	report, err := sqlguard.InspectSources(backendRoot)
	if err != nil {
		fmt.Fprintf(os.Stderr, "sql-check: inspect sources: %v\n", err)
		os.Exit(1)
	}
	if len(report.Findings) > 0 {
		for _, f := range report.Findings {
			fmt.Fprintln(os.Stderr, f)
		}
		fmt.Fprintf(os.Stderr, "✗ sql-check failed with %d violation(s)\n", len(report.Findings))
		os.Exit(1)
	}

	fmt.Printf("✓ sql-check passed (%d static SQL statements audited, 0 violations)\n", len(report.Queries))
}
