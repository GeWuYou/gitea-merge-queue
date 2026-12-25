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

// Supported self-hosted forge provider identifiers.
const (
	TypeGitea   = "gitea"
	TypeForgejo = "forgejo"
)

// ParseType normalizes and validates a configured forge type. Empty defaults to "gitea".
func ParseType(raw string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return TypeGitea, nil
	}
	switch v {
	case TypeGitea, TypeForgejo:
		return v, nil
	default:
		return "", fmt.Errorf("unsupported forge type %q (supported: gitea, forgejo)", raw)
	}
}

// DisplayName returns the human-friendly display name for a normalized forge type.
func DisplayName(forgeType string) string {
	switch strings.ToLower(strings.TrimSpace(forgeType)) {
	case TypeForgejo:
		return "Forgejo"
	default:
		return "Gitea"
	}
}
