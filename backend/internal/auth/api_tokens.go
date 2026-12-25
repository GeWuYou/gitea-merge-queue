package auth

import (
	"context"
	"encoding/hex"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
)

const (
	maxAllowedRepoPatterns   = 64
	maxAllowedRepoPatternLen = 200
)

type apiTokenIDFinder interface {
	FindAPITokenByID(ctx context.Context, id string) (*domain.APIToken, error)
}

// CreateScopedAPIToken mints a revocable mrk_... token optionally restricted to allowedRepos globs.
func (s *Service) CreateScopedAPIToken(
	ctx context.Context,
	actor Actor,
	name string,
	role Role,
	scopes []string,
	allowedRepos []string,
	expiresInDays int,
) (domain.APIToken, string, error) {
	name = strings.TrimSpace(name)
	cleanScopes, err := s.validateServiceTokenRequest(ctx, actor, name, role, scopes)
	if err != nil {
		return domain.APIToken{}, "", err
	}
	cleanRepos, err := normalizeAllowedRepos(actor, allowedRepos)
	if err != nil {
		return domain.APIToken{}, "", err
	}
	userID := actor.UserID
	if userID == "" {
		u, err := s.store.EnsureBreakGlassUser(ctx)
		if err != nil {
			return domain.APIToken{}, "", err
		}
		userID = u.ID
	}
	plain, prefix, err := generateServiceAPITokenSecret()
	if err != nil {
		return domain.APIToken{}, "", err
	}

	var expPtr *time.Time
	if expiresInDays > 0 {
		if expiresInDays > 365 {
			expiresInDays = 365
		}
		exp := s.now().Add(time.Duration(expiresInDays) * 24 * time.Hour)
		expPtr = &exp
	}
	created, err := s.store.CreateAPIToken(ctx, domain.APIToken{
		Name:         name,
		UserID:       userID,
		Username:     actor.Username,
		Role:         string(role),
		Scopes:       cleanScopes,
		AllowedRepos: cleanRepos,
		TokenPrefix:  prefix,
		TokenHash:    hashSecret(plain),
		ExpiresAt:    expPtr,
		CreatedAt:    s.now(),
	})
	if err != nil {
		return domain.APIToken{}, "", err
	}
	return created, plain, nil
}

// RotateAPIToken replaces an active non-revoked API token with a freshly minted mrk_... token
// inheriting Name, Role, Scopes, AllowedRepos, and expiry window, then revokes the old token.
func (s *Service) RotateAPIToken(ctx context.Context, actor Actor, id string) (domain.APIToken, string, error) {
	if IsNonInteractiveActor(&actor) {
		return domain.APIToken{}, "", fmt.Errorf("%w: API tokens can only be rotated from an interactive web session", domain.ErrForbidden)
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return domain.APIToken{}, "", fmt.Errorf("%w: api token id is required", domain.ErrNotFound)
	}

	existing, err := s.lookupAPITokenByID(ctx, id)
	if err != nil {
		return domain.APIToken{}, "", err
	}
	if existing == nil {
		return domain.APIToken{}, "", fmt.Errorf("%w: api token %s", domain.ErrNotFound, id)
	}

	canManageAny := Authorize(&actor, CapUsersManage) == nil
	if !canManageAny && existing.UserID != actor.UserID {
		return domain.APIToken{}, "", fmt.Errorf("%w: cannot rotate another user's API token", domain.ErrForbidden)
	}
	now := s.now()
	if existing.RevokedAt != nil && !existing.RevokedAt.IsZero() {
		return domain.APIToken{}, "", fmt.Errorf("%w: api token %s is already revoked", domain.ErrVersionConflict, id)
	}
	if existing.ExpiresAt != nil && !existing.ExpiresAt.IsZero() && now.After(*existing.ExpiresAt) {
		return domain.APIToken{}, "", fmt.Errorf("%w: api token %s has expired", domain.ErrVersionConflict, id)
	}
	if !canManageAny && s.RoleRank(ctx, Role(existing.Role)) > s.RoleRank(ctx, actor.Role) {
		return domain.APIToken{}, "", fmt.Errorf("%w: cannot rotate token above your current role", domain.ErrForbidden)
	}

	plain, prefix, err := generateServiceAPITokenSecret()
	if err != nil {
		return domain.APIToken{}, "", err
	}
	expPtr := rotatedTokenExpiry(now, existing.CreatedAt, existing.ExpiresAt)

	created, err := s.store.CreateAPIToken(ctx, domain.APIToken{
		Name:         existing.Name,
		UserID:       existing.UserID,
		Username:     existing.Username,
		Role:         existing.Role,
		Scopes:       append([]string(nil), existing.Scopes...),
		AllowedRepos: append([]string(nil), existing.AllowedRepos...),
		TokenPrefix:  prefix,
		TokenHash:    hashSecret(plain),
		ExpiresAt:    expPtr,
		CreatedAt:    now,
	})
	if err != nil {
		return domain.APIToken{}, "", err
	}
	if err := s.store.RevokeAPIToken(ctx, existing.ID, actor.UserID, canManageAny); err != nil {
		_ = s.store.RevokeAPIToken(ctx, created.ID, created.UserID, true)
		return domain.APIToken{}, "", err
	}

	actorType, actorID, actorName := ActorAuditIdentity(&actor)
	s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryAccess,
		Action:        domain.AuditActionAPITokenRotated,
		Result:        domain.AuditResultSuccess,
		ActorType:     actorType,
		ActorID:       actorID,
		ActorName:     actorName,
		TargetType:    "api_token",
		TargetID:      created.ID,
		Summary:       fmt.Sprintf("Rotated service API token %q (%s... -> %s...)", created.Name, existing.TokenPrefix, created.TokenPrefix),
		SummaryKey:    "audit_summary.api_token_rotated",
		SummaryParams: map[string]string{"name": created.Name, "old_prefix": existing.TokenPrefix, "new_prefix": created.TokenPrefix},
		MetadataJSON: MarshalAuditMetadata(map[string]any{
			"old_token_id":  existing.ID,
			"new_token_id":  created.ID,
			"name":          created.Name,
			"role":          created.Role,
			"allowed_repos": created.AllowedRepos,
		}),
	})
	return created, plain, nil
}

func (s *Service) lookupAPITokenByID(ctx context.Context, id string) (*domain.APIToken, error) {
	if finder, ok := s.store.(apiTokenIDFinder); ok {
		return finder.FindAPITokenByID(ctx, id)
	}
	tokens, err := s.store.ListAPITokens(ctx, "")
	if err != nil {
		return nil, err
	}
	for i := range tokens {
		if tokens[i].ID == id {
			tok := tokens[i]
			return &tok, nil
		}
	}
	return nil, nil
}

func generateServiceAPITokenSecret() (plain, prefix string, err error) {
	rawBytes, err := randomBytes(24)
	if err != nil {
		return "", "", err
	}
	plain = APITokenPrefix + hex.EncodeToString(rawBytes)
	return plain, plain[:12], nil
}

func rotatedTokenExpiry(now, createdAt time.Time, expiresAt *time.Time) *time.Time {
	if expiresAt == nil || expiresAt.IsZero() {
		return nil
	}
	window := expiresAt.Sub(createdAt)
	if window <= 0 {
		window = expiresAt.Sub(now)
	}
	const maxWindow = 365 * 24 * time.Hour
	if window > maxWindow {
		window = maxWindow
	}
	if window <= 0 {
		return nil
	}
	exp := now.Add(window)
	return &exp
}

func normalizeAllowedRepos(actor Actor, repos []string) ([]string, error) {
	clean := make([]string, 0, len(repos))
	seen := make(map[string]bool, len(repos))
	for _, raw := range repos {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		if len(p) > maxAllowedRepoPatternLen {
			return nil, fmt.Errorf("%w: allowed_repos pattern exceeds %d characters", domain.ErrInvalidPolicy, maxAllowedRepoPatternLen)
		}
		if _, err := path.Match(strings.ToLower(p), "owner/repo"); err != nil {
			return nil, fmt.Errorf("%w: invalid allowed_repos glob pattern %q", domain.ErrInvalidPolicy, p)
		}
		lower := strings.ToLower(p)
		if seen[lower] {
			continue
		}
		seen[lower] = true
		clean = append(clean, p)
	}
	if len(clean) > maxAllowedRepoPatterns {
		return nil, fmt.Errorf("%w: allowed_repos exceeds maximum %d patterns", domain.ErrInvalidPolicy, maxAllowedRepoPatterns)
	}
	if len(actor.AllowedRepos) > 0 {
		if len(clean) == 0 {
			return nil, fmt.Errorf("%w: repo-scoped actor cannot mint unrestricted credentials", domain.ErrForbidden)
		}
		for _, p := range clean {
			if !domain.MatchAnyRepoPattern(actor.AllowedRepos, p) {
				return nil, fmt.Errorf("%w: allowed_repos pattern %q exceeds actor repository scope", domain.ErrForbidden, p)
			}
		}
	}
	return clean, nil
}
