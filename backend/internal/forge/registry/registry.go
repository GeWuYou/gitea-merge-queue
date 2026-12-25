// Package registry constructs forge.Client adapters for configured providers.
package registry

import (
	"fmt"
	"net/http"

	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/forge/gitea"
	"github.com/GeWuYou/mergerail/internal/forge/github"
	"github.com/GeWuYou/mergerail/internal/forge/gitlab"
)

// NewClient constructs a forge.Client for the configured forge provider (gitea, forgejo, github, or gitlab).
func NewClient(forgeType, baseURL, token string, httpClient *http.Client) (forge.Client, error) {
	normalized, err := forge.ParseType(forgeType)
	if err != nil {
		return nil, err
	}
	switch normalized {
	case forge.TypeGitea, forge.TypeForgejo:
		// Forgejo maintains Gitea REST v1 API compatibility while declaring its own provider type.
		return gitea.NewClientForType(normalized, baseURL, token, httpClient), nil
	case forge.TypeGitHub:
		return github.NewClient(baseURL, token, httpClient), nil
	case forge.TypeGitLab:
		return gitlab.NewClient(baseURL, token, httpClient), nil
	default:
		return nil, fmt.Errorf("no forge adapter registered for %q", normalized)
	}
}
