package auth

import (
	"context"
	"fmt"
	"strings"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/gin-gonic/gin"
)

// Role identifies one of the built-in RBAC roles (R1 capability-backed model).
type Role string

// Built-in RBAC roles ordered from least to most privileged.
const (
	RoleViewer   Role = "viewer"
	RoleOperator Role = "operator"
	RoleAdmin    Role = "admin"
)

// IsValidRole checks whether a role string matches a known built-in role.
func IsValidRole(r string) bool {
	switch Role(strings.ToLower(strings.TrimSpace(r))) {
	case RoleViewer, RoleOperator, RoleAdmin:
		return true
	default:
		return false
	}
}

// Capability identifies a fine-grained authorization action in domain.action format.
type Capability string

// Supported fine-grained authorization capabilities.
const (
	CapDashboardRead Capability = "dashboard.read"
	CapQueuesRead    Capability = "queues.read"
	CapQueuesOperate Capability = "queues.operate"
	CapReposRead     Capability = "repos.read"
	CapReposWrite    Capability = "repos.write"
	CapPoliciesRead  Capability = "policies.read"
	CapPoliciesWrite Capability = "policies.write"
	CapEventsRead    Capability = "events.read"
	CapMetricsRead   Capability = "metrics.read"
	CapSystemUpdate  Capability = "system.update"
	CapUsersManage   Capability = "users.manage"
)

var allCapabilities = []Capability{
	CapDashboardRead,
	CapQueuesRead,
	CapQueuesOperate,
	CapReposRead,
	CapReposWrite,
	CapPoliciesRead,
	CapPoliciesWrite,
	CapEventsRead,
	CapMetricsRead,
	CapSystemUpdate,
	CapUsersManage,
}

var knownCapabilitySet = func() map[Capability]bool {
	m := make(map[Capability]bool, len(allCapabilities))
	for _, c := range allCapabilities {
		m[c] = true
	}
	return m
}()

var roleCapabilities = map[Role][]Capability{
	RoleViewer: {
		CapDashboardRead,
		CapQueuesRead,
		CapReposRead,
		CapPoliciesRead,
		CapEventsRead,
		CapMetricsRead,
	},
	RoleOperator: {
		CapDashboardRead,
		CapQueuesRead,
		CapQueuesOperate,
		CapReposRead,
		CapReposWrite,
		CapPoliciesRead,
		CapEventsRead,
		CapMetricsRead,
	},
	RoleAdmin: allCapabilities,
}

// IsValidCapability reports whether capability is registered in the capability registry.
func IsValidCapability(capability string) bool {
	return knownCapabilitySet[Capability(strings.TrimSpace(capability))]
}

// CapabilitiesForRole returns a fresh slice of capabilities granted to role.
func CapabilitiesForRole(role Role) []Capability {
	caps, ok := roleCapabilities[role]
	if !ok {
		return nil
	}
	out := make([]Capability, len(caps))
	copy(out, caps)
	return out
}

// CapabilityStrings converts capabilities to string slice for API serialization.
func CapabilityStrings(caps []Capability) []string {
	out := make([]string, 0, len(caps))
	for _, c := range caps {
		out = append(out, string(c))
	}
	return out
}

// Actor represents the authenticated principal for a request.
type Actor struct {
	UserID          string
	Username        string
	DisplayName     string
	AvatarURL       string
	Role            Role
	AuthMethod      string // "jwt" | "api_token" | "admin_token" | "anonymous_local"
	SessionFamilyID string
	SessionKind     string // "web" | "cli" | ""
	Scopes          []Capability
	Capabilities    []Capability
	AllowedRepos    []string
}

// AllowsRepo reports whether actor is permitted to access repoFullName.
// An empty AllowedRepos slice means unrestricted access to all repositories.
func (a Actor) AllowsRepo(repo string) bool {
	return domain.MatchAnyRepoPattern(a.AllowedRepos, repo)
}

// IsNonInteractiveActor reports whether actor came from a non-interactive credential
// (service API token, CLI session, or MCP session) rather than an interactive browser session.
func IsNonInteractiveActor(actor *Actor) bool {
	if actor == nil {
		return false
	}
	if actor.AuthMethod == "api_token" {
		return true
	}
	kind := strings.TrimSpace(actor.SessionKind)
	return kind != "" && kind != "web"
}

// Authorize enforces fail-closed capability authorization for actor.
func Authorize(actor *Actor, required Capability) error {
	if actor == nil {
		return domain.ErrUnauthorized
	}
	if !knownCapabilitySet[required] {
		return fmt.Errorf("%w: unknown capability %q", domain.ErrForbidden, required)
	}
	for _, c := range actor.Capabilities {
		if c == required {
			return nil
		}
	}
	return fmt.Errorf("%w: missing capability %s", domain.ErrForbidden, required)
}

// ResolveEffectiveCapabilities intersects role capabilities with optional explicit token scopes.
func ResolveEffectiveCapabilities(role Role, scopes []string) []Capability {
	base := CapabilitiesForRole(role)
	if len(scopes) == 0 {
		return base
	}
	baseSet := make(map[Capability]bool, len(base))
	for _, c := range base {
		baseSet[c] = true
	}
	out := make([]Capability, 0, len(scopes))
	seen := make(map[Capability]bool, len(scopes))
	for _, raw := range scopes {
		c := Capability(strings.TrimSpace(raw))
		if baseSet[c] && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

type actorContextKey struct{}

const ginActorKey = "mq_auth_actor"

// WithActor attaches an authenticated Actor to a standard context.
func WithActor(ctx context.Context, actor *Actor) context.Context {
	return context.WithValue(ctx, actorContextKey{}, actor)
}

// SetGinActor stores an authenticated Actor on both Gin keys and Request.Context.
func SetGinActor(c *gin.Context, actor *Actor) {
	c.Set(ginActorKey, actor)
	c.Request = c.Request.WithContext(WithActor(c.Request.Context(), actor))
}

// ActorFromContext extracts the authenticated Actor from a *gin.Context or standard context.
func ActorFromContext(ctx context.Context) *Actor {
	if ctx == nil {
		return nil
	}
	if gc, ok := ctx.(*gin.Context); ok {
		return actorFromGinContext(gc)
	}
	if a, ok := ctx.Value(actorContextKey{}).(*Actor); ok {
		return a
	}
	return nil
}

func actorFromGinContext(gc *gin.Context) *Actor {
	if v, exists := gc.Get(ginActorKey); exists {
		if a, ok := v.(*Actor); ok {
			return a
		}
	}
	if gc.Request == nil {
		return nil
	}
	a, _ := gc.Request.Context().Value(actorContextKey{}).(*Actor)
	return a
}

// ActorUsername returns the actor username or empty string if unauthenticated/system.
func ActorUsername(ctx context.Context) string {
	if a := ActorFromContext(ctx); a != nil {
		return a.Username
	}
	return ""
}
