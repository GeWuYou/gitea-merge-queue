package openapivalidation_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/GeWuYou/mergerail/internal/openapivalidation"
)

func writeTempSpec(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

func TestValidateFile_CanonicalSpec(t *testing.T) {
	spec := filepath.Join("..", "..", "..", "openapi", "openapi.yaml")
	if err := openapivalidation.ValidateFile(spec); err != nil {
		t.Fatalf("canonical openapi.yaml failed validation: %v", err)
	}
}

func TestValidateFile_ValidMinimal30And31(t *testing.T) {
	for _, version := range []string{"3.0.3", "3.1.0"} {
		t.Run("openapi_"+version, func(t *testing.T) {
			dir := t.TempDir()
			spec := writeTempSpec(t, dir, "openapi.yaml", `openapi: `+version+`
info:
  title: Example API
  version: 1.0.0
paths:
  /api/v1/health:
    get:
      operationId: getHealth
      summary: Health check
      responses:
        '200':
          description: OK
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/Health'
components:
  schemas:
    Health:
      type: object
      properties:
        ok:
          type: boolean
`)
			if err := openapivalidation.ValidateFile(spec); err != nil {
				t.Fatalf("expected valid %s spec, got error: %v", version, err)
			}
		})
	}
}

func TestValidateFile_DanglingRefFails(t *testing.T) {
	dir := t.TempDir()
	spec := writeTempSpec(t, dir, "openapi.yaml", `openapi: 3.0.3
info:
  title: Example API
  version: 1.0.0
paths:
  /api/v1/health:
    get:
      operationId: getHealth
      summary: Health check
      responses:
        '200':
          description: OK
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/DoesNotExist'
`)
	err := openapivalidation.ValidateFile(spec)
	if err == nil {
		t.Fatal("expected dangling $ref to fail validation")
	}
}

func TestValidateFile_RemoteAndEscapingRefsFail(t *testing.T) {
	cases := []struct {
		name string
		ref  string
	}{
		{name: "https", ref: "https://example.com/schema.yaml#/Foo"},
		{name: "http", ref: "http://example.com/schema.yaml#/Foo"},
		{name: "file_scheme", ref: "file:///etc/passwd"},
		{name: "protocol_relative", ref: "//example.com/schema.yaml#/Foo"},
		{name: "parent_escape", ref: "../outside.yaml#/Foo"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			specDir := filepath.Join(root, "spec")
			writeTempSpec(t, root, "outside.yaml", "Foo:\n  type: string\n")
			spec := writeTempSpec(t, specDir, "openapi.yaml", `openapi: 3.0.3
info:
  title: Example API
  version: 1.0.0
paths:
  /api/v1/health:
    get:
      operationId: getHealth
      summary: Health check
      responses:
        '200':
          description: OK
          content:
            application/json:
              schema:
                $ref: '`+tc.ref+`'
`)
			err := openapivalidation.ValidateFile(spec)
			if err == nil {
				t.Fatalf("expected ref %q to fail validation", tc.ref)
			}
		})
	}
}

func TestValidateFile_InvalidSchemaTypeFails(t *testing.T) {
	dir := t.TempDir()
	spec := writeTempSpec(t, dir, "openapi.yaml", `openapi: 3.0.3
info:
  title: Example API
  version: 1.0.0
paths:
  /api/v1/health:
    get:
      operationId: getHealth
      summary: Health check
      responses:
        '200':
          description: OK
          content:
            application/json:
              schema:
                type: not_a_valid_type
`)
	err := openapivalidation.ValidateFile(spec)
	if err == nil {
		t.Fatal("expected invalid schema type to fail semantic validation")
	}
}

var styleRuleTestCases = []struct {
	name        string
	spec        string
	wantContain string
}{
	{
		name: "non_lower_camel_operation_id",
		spec: `openapi: 3.0.3
info:
  title: Example API
  version: 1.0.0
paths:
  /api/v1/health:
    get:
      operationId: Get_Health
      summary: Health check
      responses:
        '200':
          description: OK
`,
		wantContain: "lowerCamelCase operationId",
	},
	{
		name: "duplicate_operation_id",
		spec: `openapi: 3.0.3
info:
  title: Example API
  version: 1.0.0
paths:
  /api/v1/health:
    get:
      operationId: getHealth
      summary: Health check
      responses:
        '200':
          description: OK
  /api/v1/ready:
    get:
      operationId: getHealth
      summary: Ready check
      responses:
        '200':
          description: OK
`,
		wantContain: "same operation id",
	},
	{
		name: "non_v1_path",
		spec: `openapi: 3.0.3
info:
  title: Example API
  version: 1.0.0
paths:
  /health:
    get:
      operationId: getHealth
      summary: Health check
      responses:
        '200':
          description: OK
`,
		wantContain: "/api/v1/",
	},
	{
		name: "missing_summary",
		spec: `openapi: 3.0.3
info:
  title: Example API
  version: 1.0.0
paths:
  /api/v1/health:
    get:
      operationId: getHealth
      responses:
        '200':
          description: OK
`,
		wantContain: "non-empty summary",
	},
}

func TestValidateFile_StyleRulesFail(t *testing.T) {
	for _, tc := range styleRuleTestCases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			spec := writeTempSpec(t, dir, "openapi.yaml", tc.spec)
			err := openapivalidation.ValidateFile(spec)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantContain)
			}
			if !strings.Contains(err.Error(), tc.wantContain) {
				t.Fatalf("expected error containing %q, got: %v", tc.wantContain, err)
			}
		})
	}
}
