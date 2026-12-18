// Package api exposes the embedded OpenAPI contract to the backend runtime.
package api

import _ "embed"

// OpenAPISpec holds the canonical OpenAPI contract YAML.
//
//go:embed generated/openapi.yaml
var OpenAPISpec []byte
