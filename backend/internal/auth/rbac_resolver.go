package auth

import (
	"context"
	"strings"

	"github.com/GeWuYou/mergerail/internal/domain"
)

type roleSnapshot struct {
	id           string
	slug         string
	rank         int
	isSystem     bool
	capabilities []Capability
}

// InvalidateRoleCache clears the in-memory DB role/permission cache so subsequent
// authorization checks reload fresh role definitions from the store.
func (s *Service) InvalidateRoleCache() {
	if s == nil {
		return
	}
	s.roleCacheMu.Lock()
	s.roleCache = nil
	s.roleCacheMu.Unlock()
}

func builtinRoleSnapshots() map[string]roleSnapshot {
	return map[string]roleSnapshot{
		string(RoleViewer): {
			id:           domain.SystemRoleViewerID,
			slug:         string(RoleViewer),
			rank:         10,
			isSystem:     true,
			capabilities: CapabilitiesForRole(RoleViewer),
		},
		string(RoleOperator): {
			id:           domain.SystemRoleOperatorID,
			slug:         string(RoleOperator),
			rank:         20,
			isSystem:     true,
			capabilities: CapabilitiesForRole(RoleOperator),
		},
		string(RoleAdmin): {
			id:           domain.SystemRoleAdminID,
			slug:         string(RoleAdmin),
			rank:         30,
			isSystem:     true,
			capabilities: CapabilitiesForRole(RoleAdmin),
		},
	}
}

func (s *Service) loadRoleCache(ctx context.Context) map[string]roleSnapshot {
	if s == nil {
		return builtinRoleSnapshots()
	}
	s.roleCacheMu.RLock()
	cached := s.roleCache
	s.roleCacheMu.RUnlock()
	if cached != nil {
		return cached
	}
	if s.store == nil {
		return builtinRoleSnapshots()
	}
	roles, err := s.store.ListRoles(ctx)
	if err != nil || len(roles) == 0 {
		return builtinRoleSnapshots()
	}
	built := make(map[string]roleSnapshot, len(roles))
	for _, rec := range roles {
		slug := domain.NormalizeRoleSlug(rec.Slug)
		if slug == "" {
			continue
		}
		caps := make([]Capability, 0, len(rec.Permissions))
		for _, p := range rec.Permissions {
			if IsValidCapability(p) {
				caps = append(caps, Capability(strings.TrimSpace(p)))
			}
		}
		built[slug] = roleSnapshot{
			id:           rec.ID,
			slug:         slug,
			rank:         rec.Rank,
			isSystem:     rec.IsSystem,
			capabilities: caps,
		}
	}
	if len(built) == 0 {
		return builtinRoleSnapshots()
	}
	s.roleCacheMu.Lock()
	s.roleCache = built
	s.roleCacheMu.Unlock()
	return built
}

// IsKnownRole reports whether slug matches a persisted DB role (or built-in fallback).
func (s *Service) IsKnownRole(ctx context.Context, slug string) bool {
	norm := domain.NormalizeRoleSlug(slug)
	if norm == "" {
		return false
	}
	_, ok := s.loadRoleCache(ctx)[norm]
	return ok
}

// RoleCapabilities returns a fresh slice of capabilities currently assigned to role.
func (s *Service) RoleCapabilities(ctx context.Context, role Role) []Capability {
	norm := domain.NormalizeRoleSlug(string(role))
	snap, ok := s.loadRoleCache(ctx)[norm]
	if !ok {
		return nil
	}
	out := make([]Capability, len(snap.capabilities))
	copy(out, snap.capabilities)
	return out
}

// RoleRank returns the configured hierarchy rank for role (0 if unknown).
func (s *Service) RoleRank(ctx context.Context, role Role) int {
	norm := domain.NormalizeRoleSlug(string(role))
	if snap, ok := s.loadRoleCache(ctx)[norm]; ok {
		return snap.rank
	}
	return 0
}

// ResolveEffectiveCapabilities resolves dynamic DB role capabilities intersected with optional scopes.
func (s *Service) ResolveEffectiveCapabilities(ctx context.Context, role Role, scopes []string) []Capability {
	return intersectCapabilities(s.RoleCapabilities(ctx, role), scopes)
}

func intersectCapabilities(base []Capability, scopes []string) []Capability {
	if len(scopes) == 0 {
		out := make([]Capability, len(base))
		copy(out, base)
		return out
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

func intersectCapabilitySlices(a, b []Capability) []Capability {
	setB := make(map[Capability]bool, len(b))
	for _, c := range b {
		setB[c] = true
	}
	out := make([]Capability, 0, len(a))
	seen := make(map[Capability]bool, len(a))
	for _, c := range a {
		if setB[c] && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

func (s *Service) minRoleDynamic(ctx context.Context, a, b Role) Role {
	if s.RoleRank(ctx, a) <= s.RoleRank(ctx, b) {
		return a
	}
	return b
}

func (s *Service) resolveEffectiveSessionRoleDynamic(ctx context.Context, u domain.User, roleCap string) Role {
	cache := s.loadRoleCache(ctx)
	normUser := domain.NormalizeRoleSlug(u.Role)
	effRole := Role(normUser)
	if _, ok := cache[normUser]; !ok {
		effRole = RoleViewer
	}
	normCap := domain.NormalizeRoleSlug(roleCap)
	if normCap != "" {
		if _, ok := cache[normCap]; ok {
			effRole = s.minRoleDynamic(ctx, Role(normCap), effRole)
		}
	}
	return effRole
}

func (s *Service) resolveActorFromUser(ctx context.Context, u domain.User, authMethod, familyID string, scopes []string) Actor {
	return s.resolveActorFromUserWithCap(ctx, u, authMethod, familyID, "", "", scopes)
}

func (s *Service) resolveActorFromUserWithCap(
	ctx context.Context,
	u domain.User,
	authMethod, familyID, sessionKind, roleCap string,
	scopes []string,
) Actor {
	return s.resolveActorFromUserWithScope(ctx, u, authMethod, familyID, sessionKind, roleCap, scopes, nil)
}

func (s *Service) resolveActorFromUserWithScope(
	ctx context.Context,
	u domain.User,
	authMethod, familyID, sessionKind, roleCap string,
	scopes []string,
	allowedRepos []string,
) Actor {
	cache := s.loadRoleCache(ctx)
	normUser := domain.NormalizeRoleSlug(u.Role)
	userRole := Role(normUser)
	if _, ok := cache[normUser]; !ok {
		userRole = RoleViewer
	}
	caps := s.RoleCapabilities(ctx, userRole)
	effRole := userRole
	normCap := domain.NormalizeRoleSlug(roleCap)
	if normCap != "" {
		if _, ok := cache[normCap]; ok {
			capRole := Role(normCap)
			effRole = s.minRoleDynamic(ctx, capRole, userRole)
			caps = intersectCapabilitySlices(caps, s.RoleCapabilities(ctx, capRole))
		}
	}
	caps = intersectCapabilities(caps, scopes)
	var reposCopy []string
	if len(allowedRepos) > 0 {
		reposCopy = make([]string, len(allowedRepos))
		copy(reposCopy, allowedRepos)
	}
	return Actor{
		UserID:          u.ID,
		Username:        u.Username,
		DisplayName:     u.DisplayName,
		AvatarURL:       u.AvatarURL,
		Role:            effRole,
		AuthMethod:      authMethod,
		SessionFamilyID: familyID,
		SessionKind:     sessionKind,
		Scopes:          caps,
		Capabilities:    caps,
		AllowedRepos:    reposCopy,
	}
}
