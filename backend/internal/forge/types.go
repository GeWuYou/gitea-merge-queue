package forge

import (
	"fmt"
	"strings"
	"time"
)

// PullReview represents a formal review submitted on a pull request.
type PullReview struct {
	ID          int64
	User        string
	State       string // APPROVED, REQUEST_CHANGES, COMMENT, PENDING, etc.
	Dismissed   bool
	SubmittedAt time.Time
}

// Supported forge provider identifiers.
const (
	TypeGitea   = "gitea"
	TypeForgejo = "forgejo"
	TypeGitHub  = "github"
	TypeGitLab  = "gitlab"
)

// Capabilities describes provider-specific Git, CI, and merge behaviors without leaking
// provider checks into the scheduler or gitops packages.
type Capabilities struct {
	ProviderType       string
	SupportsVerifiedFF bool
	PRRefFormat        string // e.g. "refs/pull/%d/head" or "refs/merge-requests/%d/head"
	GitAuthUsername    string // e.g. "x-access-token" or "oauth2"
}

// DefaultCapabilities returns the standard capability set for a normalized forge type.
func DefaultCapabilities(forgeType string) Capabilities {
	switch strings.ToLower(strings.TrimSpace(forgeType)) {
	case TypeForgejo:
		return Capabilities{
			ProviderType:       TypeForgejo,
			SupportsVerifiedFF: true,
			PRRefFormat:        "refs/pull/%d/head",
			GitAuthUsername:    "x-access-token",
		}
	case TypeGitHub:
		return Capabilities{
			ProviderType:       TypeGitHub,
			SupportsVerifiedFF: false,
			PRRefFormat:        "refs/pull/%d/head",
			GitAuthUsername:    "x-access-token",
		}
	case TypeGitLab:
		return Capabilities{
			ProviderType:       TypeGitLab,
			SupportsVerifiedFF: false,
			PRRefFormat:        "refs/merge-requests/%d/head",
			GitAuthUsername:    "oauth2",
		}
	default:
		return Capabilities{
			ProviderType:       TypeGitea,
			SupportsVerifiedFF: true,
			PRRefFormat:        "refs/pull/%d/head",
			GitAuthUsername:    "x-access-token",
		}
	}
}

// CapabilityProvider is an optional interface implemented by forge adapters to declare provider capabilities.
type CapabilityProvider interface {
	Capabilities() Capabilities
}

// CapabilitiesOf resolves provider capabilities from client if supported, otherwise from fallbackType.
func CapabilitiesOf(client Client, fallbackType string) Capabilities {
	if cp, ok := client.(CapabilityProvider); ok && cp != nil {
		caps := cp.Capabilities()
		if caps.PRRefFormat != "" && caps.GitAuthUsername != "" {
			return caps
		}
	}
	return DefaultCapabilities(fallbackType)
}

// ParseType normalizes and validates a configured forge type. Empty defaults to "gitea".
func ParseType(raw string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return TypeGitea, nil
	}
	switch v {
	case TypeGitea, TypeForgejo, TypeGitHub, TypeGitLab:
		return v, nil
	default:
		return "", fmt.Errorf("unsupported forge type %q (supported: gitea, forgejo, github, gitlab)", raw)
	}
}

// DisplayName returns the human-friendly display name for a normalized forge type.
func DisplayName(forgeType string) string {
	switch strings.ToLower(strings.TrimSpace(forgeType)) {
	case TypeForgejo:
		return "Forgejo"
	case TypeGitHub:
		return "GitHub"
	case TypeGitLab:
		return "GitLab"
	default:
		return "Gitea"
	}
}
