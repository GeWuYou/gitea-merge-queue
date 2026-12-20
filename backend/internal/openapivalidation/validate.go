// Package openapivalidation validates the canonical OpenAPI source graph,
// semantic schema integrity, and MergeRail contract style rules.
package openapivalidation

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"go.yaml.in/yaml/v3"
)

var operationIDPattern = regexp.MustCompile(`^[a-z][A-Za-z0-9]*$`)

// ValidateFile performs reference-boundary, kin-openapi semantic, and style validation.
func ValidateFile(specPath string) error {
	absSpecPath, err := filepath.Abs(specPath)
	if err != nil {
		return fmt.Errorf("resolve OpenAPI path: %w", err)
	}
	authorityDir, err := filepath.EvalSymlinks(filepath.Dir(absSpecPath))
	if err != nil {
		return fmt.Errorf("resolve OpenAPI authority directory: %w", err)
	}

	if err := validateReferenceGraph(absSpecPath, authorityDir, make(map[string]struct{})); err != nil {
		return err
	}

	loader := openapi3.NewLoader()
	loader.IsExternalRefsAllowed = true
	document, err := loader.LoadFromFile(absSpecPath)
	if err != nil {
		return fmt.Errorf("load OpenAPI document: %w", err)
	}
	if err := document.Validate(loader.Context); err != nil {
		return fmt.Errorf("validate OpenAPI semantics: %w", err)
	}

	findings := styleFindings(document)
	if len(findings) != 0 {
		return errors.New(strings.Join(findings, "\n"))
	}
	return nil
}

func validateReferenceGraph(specPath, authorityDir string, seen map[string]struct{}) error {
	cleanPath := filepath.Clean(specPath)
	if err := requireWithinAuthority(cleanPath, authorityDir); err != nil {
		return err
	}
	realPath, err := filepath.EvalSymlinks(cleanPath)
	if err != nil {
		return fmt.Errorf("resolve OpenAPI source %q: %w", specPath, err)
	}
	if err := requireWithinAuthority(realPath, authorityDir); err != nil {
		return err
	}
	if _, ok := seen[realPath]; ok {
		return nil
	}
	seen[realPath] = struct{}{}

	data, err := os.ReadFile(realPath) //nolint:gosec // G304: path verified within authorityDir before reading
	if err != nil {
		return fmt.Errorf("read OpenAPI source %q: %w", realPath, err)
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return fmt.Errorf("parse OpenAPI source %q: %w", realPath, err)
	}

	for _, ref := range referenceValues(&root) {
		if err := validateReferenceValue(ref, realPath, authorityDir, seen); err != nil {
			return err
		}
	}
	return nil
}

func validateReferenceValue(ref, currentFile, authorityDir string, seen map[string]struct{}) error {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return errors.New("OpenAPI $ref must be non-empty")
	}
	filePart := strings.SplitN(trimmed, "#", 2)[0]
	if filePart == "" {
		return nil
	}
	lower := strings.ToLower(filePart)
	if strings.HasPrefix(filePart, "//") ||
		strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "file:") {
		return fmt.Errorf("OpenAPI reference %q must be a repository-local relative path", ref)
	}
	parsed, err := url.Parse(filePart)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" {
		return fmt.Errorf("OpenAPI reference %q must be a repository-local relative path", ref)
	}
	unescaped, err := url.PathUnescape(parsed.Path)
	if err != nil || filepath.IsAbs(unescaped) {
		return fmt.Errorf("OpenAPI reference %q must be a repository-local relative path", ref)
	}
	target := filepath.Join(filepath.Dir(currentFile), filepath.FromSlash(unescaped))
	if err := validateReferenceGraph(target, authorityDir, seen); err != nil {
		return fmt.Errorf("resolve OpenAPI reference %q: %w", ref, err)
	}
	return nil
}

func requireWithinAuthority(path, authorityDir string) error {
	relative, err := filepath.Rel(authorityDir, path)
	if err != nil {
		return fmt.Errorf("compare OpenAPI source boundary: %w", err)
	}
	if relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return fmt.Errorf("OpenAPI source %q escapes authority directory %q", path, authorityDir)
	}
	return nil
}

func referenceValues(node *yaml.Node) []string {
	var refs []string
	if node == nil {
		return nil
	}
	if node.Kind == yaml.MappingNode {
		for index := 0; index+1 < len(node.Content); index += 2 {
			key, value := node.Content[index], node.Content[index+1]
			if key.Value == "$ref" && value.Kind == yaml.ScalarNode {
				refs = append(refs, value.Value)
			}
			refs = append(refs, referenceValues(value)...)
		}
		return refs
	}
	for _, child := range node.Content {
		refs = append(refs, referenceValues(child)...)
	}
	return refs
}

func styleFindings(document *openapi3.T) []string {
	var findings []string
	if !strings.HasPrefix(strings.TrimSpace(document.OpenAPI), "3.") {
		findings = append(findings, "openapi must start with 3.")
	}
	if document.Info == nil || strings.TrimSpace(document.Info.Title) == "" {
		findings = append(findings, "info.title must be non-empty")
	}
	if document.Info == nil || strings.TrimSpace(document.Info.Version) == "" {
		findings = append(findings, "info.version must be non-empty")
	}
	if document.Paths == nil || document.Paths.Len() == 0 {
		return append(findings, "paths must be non-empty")
	}

	operationIDs := make(map[string]string)
	paths := document.Paths.Map()
	pathNames := make([]string, 0, len(paths))
	for path := range paths {
		pathNames = append(pathNames, path)
	}
	slices.Sort(pathNames)
	opCount := 0
	for _, path := range pathNames {
		if !strings.HasPrefix(path, "/api/v1/") {
			findings = append(findings, fmt.Sprintf("path %q must be versioned under /api/v1/", path))
		}
		opFindings, count := pathOperationFindings(path, paths[path], operationIDs)
		findings = append(findings, opFindings...)
		opCount += count
	}
	if opCount == 0 {
		findings = append(findings, "OpenAPI specification defines 0 HTTP operations")
	}
	slices.Sort(findings)
	return findings
}

func pathOperationFindings(path string, item *openapi3.PathItem, operationIDs map[string]string) ([]string, int) {
	if item == nil {
		return nil, 0
	}
	var findings []string
	operations := item.Operations()
	methods := make([]string, 0, len(operations))
	for method := range operations {
		methods = append(methods, method)
	}
	slices.Sort(methods)
	for _, method := range methods {
		operation := operations[method]
		location := strings.ToUpper(method) + " " + path
		if !operationIDPattern.MatchString(operation.OperationID) {
			findings = append(findings, location+" must define a lowerCamelCase operationId")
		} else if previous, exists := operationIDs[operation.OperationID]; exists {
			findings = append(findings, fmt.Sprintf("operationId %q is duplicated by %s and %s", operation.OperationID, previous, location))
		} else {
			operationIDs[operation.OperationID] = location
		}
		if strings.TrimSpace(operation.Summary) == "" {
			findings = append(findings, location+" must define a non-empty summary")
		}
		if operation.Responses == nil || operation.Responses.Len() == 0 {
			findings = append(findings, location+" must define responses")
		}
	}
	return findings, len(methods)
}
