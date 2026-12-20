// Command openapi-check validates OpenAPI reference-graph, semantic, and style invariants.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/GeWuYou/mergerail/internal/openapivalidation"
)

func main() {
	specPath := flag.String("spec", "../openapi/openapi.yaml", "path to OpenAPI YAML specification")
	flag.Parse()

	if err := openapivalidation.ValidateFile(*specPath); err != nil {
		fmt.Fprintf(os.Stderr, "✗ openapi-check failed:\n%v\n", err)
		os.Exit(1)
	}
	fmt.Printf("✓ openapi-check passed (%s)\n", *specPath)
}
