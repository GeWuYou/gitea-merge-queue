// Command openapi-check validates static structural and contract invariants of openapi/openapi.yaml.
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"go.yaml.in/yaml/v3"
)

var httpMethods = map[string]bool{
	"get":     true,
	"post":    true,
	"put":     true,
	"patch":   true,
	"delete":  true,
	"head":    true,
	"options": true,
	"trace":   true,
}

func main() {
	specPath := flag.String("spec", "../openapi/openapi.yaml", "path to OpenAPI YAML specification")
	flag.Parse()

	violations, opCount, err := validateSpecFile(*specPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "openapi-check error: %v\n", err)
		os.Exit(1)
	}
	if len(violations) > 0 {
		fmt.Fprintf(os.Stderr, "✗ openapi-check failed with %d violation(s):\n", len(violations))
		for _, v := range violations {
			fmt.Fprintf(os.Stderr, "  - %s\n", v)
		}
		os.Exit(1)
	}
	fmt.Printf("✓ openapi-check passed (%d operations validated in %s)\n", opCount, *specPath)
}

func validateSpecFile(specPath string) ([]string, int, error) {
	raw, err := os.ReadFile(specPath) //nolint:gosec // G304: CLI reads user-specified OpenAPI spec path via -spec flag
	if err != nil {
		return nil, 0, fmt.Errorf("read spec %s: %w", specPath, err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, 0, fmt.Errorf("parse yaml %s: %w", specPath, err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return []string{"OpenAPI document root must be a YAML mapping"}, 0, nil
	}
	root := doc.Content[0]
	var violations []string

	// 1. Validate top-level openapi version & info fields.
	openapiNode := mapValue(root, "openapi")
	if openapiNode == nil || !strings.HasPrefix(strings.TrimSpace(openapiNode.Value), "3.") {
		violations = append(violations, "top-level 'openapi' version must start with '3.'")
	}
	infoNode := mapValue(root, "info")
	if infoNode == nil || infoNode.Kind != yaml.MappingNode {
		violations = append(violations, "missing top-level 'info' object")
	} else {
		if title := mapValue(infoNode, "title"); title == nil || strings.TrimSpace(title.Value) == "" {
			violations = append(violations, "info.title must be non-empty")
		}
		if version := mapValue(infoNode, "version"); version == nil || strings.TrimSpace(version.Value) == "" {
			violations = append(violations, "info.version must be non-empty")
		}
	}

	// 2. Reject any remote or escaping $ref across the entire document.
	checkRefs(root, &violations)

	// 3. Validate paths prefix, unique operationId, non-empty summary & responses.
	pathsNode := mapValue(root, "paths")
	if pathsNode == nil || pathsNode.Kind != yaml.MappingNode || len(pathsNode.Content) == 0 {
		violations = append(violations, "top-level 'paths' must be a non-empty mapping")
		return violations, 0, nil
	}

	seenOpIDs := make(map[string]string)
	opCount := 0
	for i := 0; i+1 < len(pathsNode.Content); i += 2 {
		pathKey := pathsNode.Content[i].Value
		pathItem := pathsNode.Content[i+1]
		if !strings.HasPrefix(pathKey, "/api/v1/") {
			violations = append(violations, fmt.Sprintf("path %q (line %d) must start with /api/v1/", pathKey, pathsNode.Content[i].Line))
		}
		if pathItem.Kind != yaml.MappingNode {
			violations = append(violations, fmt.Sprintf("path %q value must be a mapping", pathKey))
			continue
		}
		for j := 0; j+1 < len(pathItem.Content); j += 2 {
			method := strings.ToLower(pathItem.Content[j].Value)
			if !httpMethods[method] {
				continue
			}
			opNode := pathItem.Content[j+1]
			opLabel := fmt.Sprintf("%s %s (line %d)", strings.ToUpper(method), pathKey, pathItem.Content[j].Line)
			if opNode.Kind != yaml.MappingNode {
				violations = append(violations, fmt.Sprintf("%s operation must be a mapping", opLabel))
				continue
			}
			opCount++

			opIDNode := mapValue(opNode, "operationId")
			if opIDNode == nil || strings.TrimSpace(opIDNode.Value) == "" {
				violations = append(violations, fmt.Sprintf("%s missing non-empty operationId", opLabel))
			} else {
				opID := strings.TrimSpace(opIDNode.Value)
				if prev, dup := seenOpIDs[opID]; dup {
					violations = append(violations, fmt.Sprintf("%s duplicate operationId %q (already defined at %s)", opLabel, opID, prev))
				} else {
					seenOpIDs[opID] = opLabel
				}
			}

			summaryNode := mapValue(opNode, "summary")
			if summaryNode == nil || strings.TrimSpace(summaryNode.Value) == "" {
				violations = append(violations, fmt.Sprintf("%s missing non-empty summary", opLabel))
			}

			responsesNode := mapValue(opNode, "responses")
			if responsesNode == nil || responsesNode.Kind != yaml.MappingNode || len(responsesNode.Content) == 0 {
				violations = append(violations, fmt.Sprintf("%s missing non-empty responses mapping", opLabel))
			}
		}
	}

	if opCount == 0 {
		violations = append(violations, "OpenAPI specification defines 0 HTTP operations")
	}

	return violations, opCount, nil
}

func mapValue(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func checkRefs(node *yaml.Node, violations *[]string) {
	if node == nil {
		return
	}
	if node.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(node.Content); i += 2 {
			k := node.Content[i]
			v := node.Content[i+1]
			if k.Value == "$ref" && v.Kind == yaml.ScalarNode {
				ref := strings.TrimSpace(v.Value)
				lower := strings.ToLower(ref)
				if !strings.HasPrefix(ref, "#/") ||
					strings.Contains(ref, "..") ||
					strings.HasPrefix(lower, "http://") ||
					strings.HasPrefix(lower, "https://") ||
					strings.HasPrefix(lower, "file:") ||
					strings.HasPrefix(ref, "//") {
					*violations = append(*violations, fmt.Sprintf("forbidden remote or escaping $ref %q at line %d (must be local #/... ref)", ref, v.Line))
				}
			} else {
				checkRefs(v, violations)
			}
		}
		return
	}
	for _, child := range node.Content {
		checkRefs(child, violations)
	}
}
