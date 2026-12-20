// Package registry constructs forge.Client adapters for configured providers.
package registry

import (
	"fmt"
	"net/http"

	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/forge/gitea"
)

// NewClient constructs a forge.Client for the configured self-hosted forge provider.
func NewClient(forgeType, baseURL, token string, httpClient *http.Client) (forge.Client, error) {
	normalized, err := forge.ParseType(forgeType)
	if err != nil {
		return nil, err
	}
	switch normalized {
	case forge.TypeGitea, forge.TypeForgejo:
		// Forgejo maintains Gitea REST v1 API compatibility.
		return gitea.NewClient(baseURL, token, httpClient), nil
	default:
		return nil, fmt.Errorf("no forge adapter registered for %q", normalized)
	}
}
