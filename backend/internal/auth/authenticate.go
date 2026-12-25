package auth

import (
	"context"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/gin-gonic/gin"
)

func extractBearerToken(c *gin.Context) (string, bool) {
	authz := strings.TrimSpace(c.GetHeader("Authorization"))
	if !strings.HasPrefix(strings.ToLower(authz), "bearer ") {
		return "", false
	}
	raw := strings.TrimSpace(authz[7:])
	return raw, raw != ""
}

// AuthenticateRequest resolves the Actor from Authorization: Bearer header (JWT, mrk_ API token, or legacy MERGERAIL_ADMIN_TOKEN).
// When auth is disabled, returns a synthetic local admin actor.
func (s *Service) AuthenticateRequest(c *gin.Context) (*Actor, error) {
	if !s.AuthRequired() {
		a := s.SyntheticLocalAdmin()
		return &a, nil
	}
	raw, ok := extractBearerToken(c)
	if !ok {
		return nil, domain.ErrUnauthorized
	}
	ctx := context.Background()
	if c.Request != nil {
		ctx = WithClientIP(c.Request.Context(), c.ClientIP())
	}

	// 1. Short-lived Access JWT (reload authoritative role/disabled state and active session family from SQLite).
	if strings.Count(raw, ".") == 2 {
		return s.authenticateStandardJWT(ctx, raw)
	}
	// 2. Service API Token (mrk_...).
	if strings.HasPrefix(raw, APITokenPrefix) {
		return s.authenticateAPIToken(ctx, raw)
	}
	// 3. Backward-compatible static MERGERAIL_ADMIN_TOKEN Bearer header (Prometheus / CLI scripts).
	if s.ValidateAdminToken(raw) {
		return s.authenticateAdminToken(ctx)
	}
	return nil, domain.ErrUnauthorized
}

func (s *Service) authenticateStandardJWT(ctx context.Context, raw string) (*Actor, error) {
	claims, err := VerifyAccessToken(s.jwtSecret, raw, s.now())
	if err != nil {
		return nil, domain.ErrUnauthorized
	}
	// RFC 8707 audience isolation: MCP-scoped OAuth 2.1 tokens must not access /api/v1/*.
	if strings.TrimSpace(claims.Audience) != "" {
		return nil, domain.ErrUnauthorized
	}
	uid, err := claims.UserID()
	if err != nil {
		return nil, domain.ErrUnauthorized
	}
	user, err := s.store.GetUserByID(ctx, uid)
	if err != nil || user == nil || user.Disabled {
		return nil, domain.ErrUnauthorized
	}
	sessionKind, roleCap, scopes, err := s.resolveStandardSessionFamily(ctx, claims.SessionID, user.ID)
	if err != nil {
		return nil, err
	}
	a := actorFromUserWithCap(*user, "jwt", claims.SessionID, sessionKind, roleCap, scopes)
	return &a, nil
}

func (s *Service) resolveStandardSessionFamily(ctx context.Context, sessionID, userID string) (string, string, []string, error) {
	if sessionID == "" {
		return "web", "", nil, nil
	}
	fam, err := s.store.GetAuthSessionFamilyStatus(ctx, sessionID)
	if err != nil || fam == nil || !fam.Active {
		return "", "", nil, domain.ErrUnauthorized
	}
	if fam.UserID != "" && fam.UserID != userID {
		return "", "", nil, domain.ErrUnauthorized
	}
	if fam.SessionKind == "mcp" {
		return "", "", nil, domain.ErrUnauthorized
	}
	return fam.SessionKind, fam.RoleCap, fam.Scopes, nil
}

// AuthenticateMCPRequest resolves the Actor for Streamable HTTP /mcp requests.
// Accepts audience-bound MCP OAuth 2.1 JWTs (aud == expectedResource, session_kind == "mcp"),
// revocable mrk_... Service API Tokens, or MERGERAIL_ADMIN_TOKEN.
func (s *Service) AuthenticateMCPRequest(c *gin.Context, expectedResource string) (*Actor, error) {
	if !s.AuthRequired() {
		a := s.SyntheticLocalAdmin()
		return &a, nil
	}
	raw, ok := extractBearerToken(c)
	if !ok {
		return nil, domain.ErrUnauthorized
	}
	ctx := context.Background()
	if c.Request != nil {
		ctx = WithClientIP(c.Request.Context(), c.ClientIP())
	}

	// 1. Audience-bound MCP OAuth 2.1 Access JWT.
	if strings.Count(raw, ".") == 2 {
		return s.authenticateMCPJWT(ctx, raw, expectedResource)
	}
	// 2. Service API Token (mrk_...).
	if strings.HasPrefix(raw, APITokenPrefix) {
		return s.authenticateAPIToken(ctx, raw)
	}
	// 3. Static MERGERAIL_ADMIN_TOKEN Bearer header.
	if s.ValidateAdminToken(raw) {
		return s.authenticateAdminToken(ctx)
	}
	return nil, domain.ErrUnauthorized
}

func (s *Service) authenticateMCPJWT(ctx context.Context, raw, expectedResource string) (*Actor, error) {
	claims, err := VerifyAccessToken(s.jwtSecret, raw, s.now())
	if err != nil {
		return nil, domain.ErrUnauthorized
	}
	audNorm := NormalizeResourceURI(claims.Audience)
	expNorm := NormalizeResourceURI(expectedResource)
	if audNorm == "" || expNorm == "" || audNorm != expNorm {
		return nil, domain.ErrUnauthorized
	}
	if strings.TrimSpace(claims.SessionID) == "" {
		return nil, domain.ErrUnauthorized
	}
	uid, err := claims.UserID()
	if err != nil {
		return nil, domain.ErrUnauthorized
	}
	user, err := s.store.GetUserByID(ctx, uid)
	if err != nil || user == nil || user.Disabled {
		return nil, domain.ErrUnauthorized
	}
	fam, err := s.store.GetAuthSessionFamilyStatus(ctx, claims.SessionID)
	if err != nil || fam == nil || !fam.Active || fam.SessionKind != "mcp" {
		return nil, domain.ErrUnauthorized
	}
	if fam.UserID != "" && fam.UserID != user.ID {
		return nil, domain.ErrUnauthorized
	}
	a := actorFromUserWithCap(*user, "jwt", claims.SessionID, "mcp", fam.RoleCap, fam.Scopes)
	return &a, nil
}

func (s *Service) authenticateAPIToken(ctx context.Context, raw string) (*Actor, error) {
	tok, err := s.store.FindAPITokenByHash(ctx, hashSecret(raw))
	if err != nil || tok == nil {
		return nil, domain.ErrUnauthorized
	}
	if tok.RevokedAt != nil && !tok.RevokedAt.IsZero() {
		return nil, domain.ErrUnauthorized
	}
	if tok.ExpiresAt != nil && !tok.ExpiresAt.IsZero() && s.now().After(*tok.ExpiresAt) {
		return nil, domain.ErrUnauthorized
	}
	owner, err := s.store.GetUserByID(ctx, tok.UserID)
	if err != nil || owner == nil || owner.Disabled {
		return nil, domain.ErrUnauthorized
	}
	_ = s.store.TouchAPIToken(ctx, tok.ID, s.now())
	// Effective role cannot exceed token role or owner's current role.
	effRole := minRole(Role(tok.Role), Role(owner.Role))
	caps := ResolveEffectiveCapabilities(effRole, tok.Scopes)
	a := Actor{
		UserID:       owner.ID,
		Username:     owner.Username,
		DisplayName:  owner.DisplayName,
		AvatarURL:    owner.AvatarURL,
		Role:         effRole,
		AuthMethod:   "api_token",
		Scopes:       caps,
		Capabilities: caps,
	}
	return &a, nil
}

const (
	adminBearerAuditInterval   = 5 * time.Minute
	adminBearerAuditMaxEntries = 512
)

func (s *Service) authenticateAdminToken(ctx context.Context) (*Actor, error) {
	user, err := s.store.EnsureBreakGlassUser(ctx)
	var a Actor
	if err == nil {
		a = actorFromUser(user, "admin_token", "", nil)
	} else {
		a = Actor{
			UserID:       "",
			Username:     "admin-token",
			DisplayName:  "Admin Token",
			Role:         RoleAdmin,
			AuthMethod:   "admin_token",
			Capabilities: CapabilitiesForRole(RoleAdmin),
		}
	}
	s.auditAdminBearerUse(ctx, a)
	return &a, nil
}

func (s *Service) auditAdminBearerUse(ctx context.Context, actor Actor) {
	if s == nil || s.store == nil {
		return
	}
	_, ip := RequestAuditMeta(ctx)
	key := ip
	if key == "" {
		key = "unknown"
	}
	now := s.now()
	s.adminBearerAuditMu.Lock()
	if s.adminBearerAuditAt == nil {
		s.adminBearerAuditAt = make(map[string]time.Time)
	}
	if last, ok := s.adminBearerAuditAt[key]; ok && now.Sub(last) < adminBearerAuditInterval {
		s.adminBearerAuditMu.Unlock()
		return
	}
	if len(s.adminBearerAuditAt) >= adminBearerAuditMaxEntries {
		for k, ts := range s.adminBearerAuditAt {
			if now.Sub(ts) >= adminBearerAuditInterval {
				delete(s.adminBearerAuditAt, k)
			}
		}
		if len(s.adminBearerAuditAt) >= adminBearerAuditMaxEntries {
			clear(s.adminBearerAuditAt)
		}
	}
	s.adminBearerAuditAt[key] = now
	s.adminBearerAuditMu.Unlock()

	s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
		Category:     domain.AuditCategoryAuth,
		Action:       domain.AuditActionAdminTokenLogin,
		Result:       domain.AuditResultSuccess,
		ActorType:    domain.AuditActorUser,
		ActorID:      actor.UserID,
		ActorName:    actor.Username,
		TargetType:   "auth",
		TargetID:     "admin_token_bearer",
		Summary:      "Authenticated request via static MERGERAIL_ADMIN_TOKEN bearer header",
		SummaryKey:   "audit_summary.admin_token_login",
		MetadataJSON: MarshalAuditMetadata(map[string]any{"role": string(actor.Role), "auth_method": "admin_token", "bearer": true}),
	})
}

// CreateServiceAPIToken mints a revocable mrk_... token returning plaintext once.
func (s *Service) CreateServiceAPIToken(
	ctx context.Context,
	actor Actor,
	name string,
	role Role,
	scopes []string,
	expiresInDays int,
) (domain.APIToken, string, error) {
	name = strings.TrimSpace(name)
	cleanScopes, err := validateServiceTokenRequest(actor, name, role, scopes)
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
	rawBytes, err := randomBytes(24)
	if err != nil {
		return domain.APIToken{}, "", err
	}
	plain := APITokenPrefix + hex.EncodeToString(rawBytes)
	prefix := plain[:12]

	var expPtr *time.Time
	if expiresInDays > 0 {
		if expiresInDays > 365 {
			expiresInDays = 365
		}
		exp := s.now().Add(time.Duration(expiresInDays) * 24 * time.Hour)
		expPtr = &exp
	}
	created, err := s.store.CreateAPIToken(ctx, domain.APIToken{
		Name:        name,
		UserID:      userID,
		Username:    actor.Username,
		Role:        string(role),
		Scopes:      cleanScopes,
		TokenPrefix: prefix,
		TokenHash:   hashSecret(plain),
		ExpiresAt:   expPtr,
		CreatedAt:   s.now(),
	})
	if err != nil {
		return domain.APIToken{}, "", err
	}
	return created, plain, nil
}

func validateServiceTokenRequest(actor Actor, name string, role Role, scopes []string) ([]string, error) {
	if IsNonInteractiveActor(&actor) {
		return nil, fmt.Errorf("%w: API tokens can only be created from an interactive web session", domain.ErrForbidden)
	}
	if name == "" || len(name) > 80 {
		return nil, fmt.Errorf("%w: token name must be 1..80 chars", domain.ErrInvalidPolicy)
	}
	if !IsValidRole(string(role)) {
		return nil, fmt.Errorf("%w: invalid token role %q", domain.ErrInvalidPolicy, role)
	}
	if roleRank(role) > roleRank(actor.Role) {
		return nil, fmt.Errorf("%w: cannot mint token above your own role", domain.ErrForbidden)
	}
	cleanScopes := make([]string, 0, len(scopes))
	for _, sc := range scopes {
		sc = strings.TrimSpace(sc)
		if sc == "" {
			continue
		}
		if !IsValidCapability(sc) {
			return nil, fmt.Errorf("%w: unknown capability scope %q", domain.ErrInvalidPolicy, sc)
		}
		cleanScopes = append(cleanScopes, sc)
	}
	for _, c := range ResolveEffectiveCapabilities(role, cleanScopes) {
		if err := Authorize(&actor, c); err != nil {
			return nil, err
		}
	}
	return cleanScopes, nil
}
