package domain

import (
	"errors"
	"regexp"
	"strings"
	"time"
)

// Sentinel RBAC errors shared across storage, auth, and HTTP API layers.
var (
	ErrRoleNotFound        = errors.New("role not found")
	ErrRoleInUse           = errors.New("role is assigned to one or more users")
	ErrSystemRoleProtected = errors.New("system role is protected")
	ErrUserNotFound        = errors.New("user not found")
	ErrRoleAlreadyExists   = errors.New("role slug already exists")
	ErrUserAlreadyExists   = errors.New("username already exists")
	ErrSelfDelete          = errors.New("cannot delete your own account")
	ErrAdminLockout        = errors.New("built-in admin role must retain users.manage capability")
)

// Deterministic canonical UUIDv7 IDs for built-in system roles seeded in migration 016.
const (
	SystemRoleViewerID   = "01900000-0000-7000-8000-000000000001"
	SystemRoleOperatorID = "01900000-0000-7000-8000-000000000002"
	SystemRoleAdminID    = "01900000-0000-7000-8000-000000000003"
)

var roleSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,47}$`)

// RoleRecord represents a persisted RBAC role and its normalized permission set.
type RoleRecord struct {
	ID          string    `json:"id"`
	Slug        string    `json:"slug"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	IsSystem    bool      `json:"is_system"`
	Rank        int       `json:"rank"`
	Permissions []string  `json:"permissions"`
	UserCount   int       `json:"user_count"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// PermissionDefinition describes one canonical MergeRail RBAC capability in the catalog.
type PermissionDefinition struct {
	Key           string `json:"key"`
	Domain        string `json:"domain"`
	Description   string `json:"description"`
	IsDestructive bool   `json:"is_destructive"`
}

// IsValidRoleSlug reports whether slug matches the canonical lowercase role identifier format.
func IsValidRoleSlug(slug string) bool {
	return roleSlugPattern.MatchString(strings.ToLower(strings.TrimSpace(slug)))
}

// NormalizeRoleSlug trims and lowercases a role slug.
func NormalizeRoleSlug(slug string) string {
	return strings.ToLower(strings.TrimSpace(slug))
}

// PermissionCatalog returns the complete catalog of all 11 canonical capabilities.
func PermissionCatalog() []PermissionDefinition {
	return []PermissionDefinition{
		{
			Key:           "dashboard.read",
			Domain:        "dashboard",
			Description:   "View overview dashboard, health summary, and live queue status.",
			IsDestructive: false,
		},
		{
			Key:           "queues.read",
			Domain:        "queues",
			Description:   "Inspect active merge queues, batches, history, and item diagnostics.",
			IsDestructive: false,
		},
		{
			Key:           "queues.operate",
			Domain:        "queues",
			Description:   "Pause, resume, reconcile, retry, promote, eject items, or abort batches.",
			IsDestructive: true,
		},
		{
			Key:           "repos.read",
			Domain:        "repos",
			Description:   "View linked repositories, branch diagnostics, and runner topology.",
			IsDestructive: false,
		},
		{
			Key:           "repos.write",
			Domain:        "repos",
			Description:   "Link or unlink repositories, sync labels, and enable batch prerequisites.",
			IsDestructive: true,
		},
		{
			Key:           "policies.read",
			Domain:        "policies",
			Description:   "Read global policy, runner pools, repo overrides, and naming templates.",
			IsDestructive: false,
		},
		{
			Key:           "policies.write",
			Domain:        "policies",
			Description:   "Modify global policy, runner pools, repo overrides, and naming templates.",
			IsDestructive: true,
		},
		{
			Key:           "events.read",
			Domain:        "events",
			Description:   "Read queue transition audit events and analytics timelines.",
			IsDestructive: false,
		},
		{
			Key:           "metrics.read",
			Domain:        "metrics",
			Description:   "Scrape Prometheus/OpenMetrics telemetry from /metrics.",
			IsDestructive: false,
		},
		{
			Key:           "system.update",
			Domain:        "system",
			Description:   "Inspect and apply MergeRail server updates and system settings.",
			IsDestructive: true,
		},
		{
			Key:           "users.manage",
			Domain:        "access",
			Description:   "Manage users, roles, permissions, security audit logs, and all sessions/tokens.",
			IsDestructive: true,
		},
	}
}
