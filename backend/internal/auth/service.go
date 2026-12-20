package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/GeWuYou/mergerail/internal/businessid"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/store"
	"github.com/gin-gonic/gin"
)

const (
	RefreshCookieName    = "mergerail_refresh"
	RefreshCookiePath    = "/api/v1/auth"
	OAuthStateCookieName = "mergerail_oauth_state"
	APITokenPrefix       = "mrk_"
)

// Options configures the dual-token authentication and RBAC service.
type Options struct {
	AdminToken             string
	JWTSecret              string
	PublicURL              string
	ForgeType              string
	ForgeURL               string
	ForgePublicURL         string
	ForgeOAuthClientID     string
	ForgeOAuthClientSecret string
	TrustedOrigins         []string
	WebAuthnEnabled        *bool
	WebAuthnRPID           string
	WebAuthnRPName         string
	WebAuthnRPOrigins      []string
	AccessTokenTTL         time.Duration
	RefreshTokenTTL        time.Duration
	HTTPClient             *http.Client
	Logger                 *slog.Logger
}

// TokenPair is returned on successful login or refresh.
type TokenPair struct {
	AccessToken      string
	ExpiresInSec     int
	RefreshToken     string
	RefreshExpiresAt time.Time
	Actor            Actor
}

// SettingsProvider supplies live dynamic runtime settings to the auth service.
type SettingsProvider interface {
	Current() domain.SystemSettings
}

// Service coordinates dual-token issuance, refresh rotation with reuse detection,
// Gitea OAuth2, break-glass MERGERAIL_ADMIN_TOKEN, and revocable service API tokens.
type Service struct {
	store              store.Store
	opts               Options
	jwtSecret          []byte
	httpClient         *http.Client
	logger             *slog.Logger
	settingsMu         sync.RWMutex
	settings           SettingsProvider
	loginLimiter         *RateLimiter
	refreshLimiter       *RateLimiter
	cliStartLimiter      *RateLimiter
	cliExchangeLimiter   *RateLimiter
	cliPollLimiter       *RateLimiter
	cliRefreshLimiter    *RateLimiter
	oauthRegisterLimiter *RateLimiter
	oauthTokenLimiter    *RateLimiter
	passkeys             *passkeyChallengeStore
	now                func() time.Time
	trustedOrigins     map[string]bool
}

// NewService initializes the auth service, loading or persisting a random HS256 secret when needed.
func NewService(ctx context.Context, st store.Store, opts Options) (*Service, error) {
	if opts.AccessTokenTTL <= 0 {
		opts.AccessTokenTTL = 15 * time.Minute
	}
	if opts.RefreshTokenTTL <= 0 {
		opts.RefreshTokenTTL = 7 * 24 * time.Hour
	}
	opts.AdminToken = strings.TrimSpace(opts.AdminToken)
	opts.PublicURL = strings.TrimRight(strings.TrimSpace(opts.PublicURL), "/")
	if ft, err := forge.ParseType(opts.ForgeType); err == nil {
		opts.ForgeType = ft
	} else {
		opts.ForgeType = forge.TypeGitea
	}
	opts.ForgeURL = strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(opts.ForgeURL), "/"), "/api/v1")
	opts.ForgePublicURL = strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(opts.ForgePublicURL), "/"), "/api/v1")
	if opts.ForgePublicURL == "" {
		opts.ForgePublicURL = opts.ForgeURL
	}
	opts.ForgeOAuthClientID = strings.TrimSpace(opts.ForgeOAuthClientID)
	opts.ForgeOAuthClientSecret = strings.TrimSpace(opts.ForgeOAuthClientSecret)

	var secretBytes []byte
	if s := strings.TrimSpace(opts.JWTSecret); s != "" {
		secretBytes = []byte(s)
		if len(secretBytes) < 32 {
			sum := sha256.Sum256(secretBytes)
			secretBytes = sum[:]
		}
	} else {
		persisted, err := st.GetOrCreateSystemSecret(ctx, "jwt_hs256_secret", func() (string, error) {
			raw, err := randomBytes(32)
			if err != nil {
				return "", err
			}
			return base64.RawURLEncoding.EncodeToString(raw), nil
		})
		if err != nil {
			return nil, fmt.Errorf("init jwt signing secret: %w", err)
		}
		decoded, decErr := base64.RawURLEncoding.DecodeString(persisted)
		if decErr == nil && len(decoded) >= 32 {
			secretBytes = decoded
		} else {
			sum := sha256.Sum256([]byte(persisted))
			secretBytes = sum[:]
		}
	}

	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}

	trusted := make(map[string]bool)
	for _, o := range opts.TrustedOrigins {
		if norm := normalizeOrigin(o); norm != "" {
			trusted[norm] = true
		}
	}
	if opts.PublicURL != "" {
		if norm := normalizeOrigin(opts.PublicURL); norm != "" {
			trusted[norm] = true
		}
	}

	return &Service{
		store:              st,
		opts:               opts,
		jwtSecret:          secretBytes,
		httpClient:         httpClient,
		logger:             opts.Logger,
		loginLimiter:         NewRateLimiter(15, time.Minute),
		refreshLimiter:       NewRateLimiter(45, time.Minute),
		cliStartLimiter:      NewRateLimiter(15, time.Minute),
		cliExchangeLimiter:   NewRateLimiter(30, time.Minute),
		cliPollLimiter:       NewRateLimiter(60, time.Minute),
		cliRefreshLimiter:    NewRateLimiter(45, time.Minute),
		oauthRegisterLimiter: NewRateLimiter(15, time.Minute),
		oauthTokenLimiter:    NewRateLimiter(45, time.Minute),
		passkeys:             newPasskeyChallengeStore(),
		now:                func() time.Time { return time.Now().UTC() },
		trustedOrigins:     trusted,
	}, nil
}

// AuthRequired reports whether authentication is enforced (either admin token or Forge OAuth2 configured).
func (s *Service) AuthRequired() bool {
	return s.opts.AdminToken != "" || s.ForgeOAuthEnabled()
}

// AdminTokenEnabled reports whether break-glass MERGERAIL_ADMIN_TOKEN login is configured.
func (s *Service) AdminTokenEnabled() bool {
	return s.opts.AdminToken != ""
}

// ForgeType returns the normalized configured forge type ("gitea" or "forgejo").
func (s *Service) ForgeType() string {
	return s.opts.ForgeType
}

// ForgeOAuthEnabled reports whether Forge OAuth2 authorization code login is configured.
func (s *Service) ForgeOAuthEnabled() bool {
	return s.opts.ForgeOAuthClientID != "" && s.opts.ForgeOAuthClientSecret != "" && s.opts.ForgeURL != ""
}

// WithSettingsProvider attaches a dynamic runtime settings provider to the auth service.
// When nil, static startup options are used.
func (s *Service) WithSettingsProvider(p SettingsProvider) *Service {
	s.settingsMu.Lock()
	s.settings = p
	s.settingsMu.Unlock()
	return s
}

func (s *Service) currentSettings() (domain.SystemSettings, bool) {
	if s == nil {
		return domain.SystemSettings{}, false
	}
	s.settingsMu.RLock()
	p := s.settings
	s.settingsMu.RUnlock()
	if p == nil {
		return domain.SystemSettings{}, false
	}
	return p.Current(), true
}

func (s *Service) accessTokenTTL() time.Duration {
	if cfg, ok := s.currentSettings(); ok && cfg.AccessTokenTTLMin > 0 {
		return time.Duration(cfg.AccessTokenTTLMin) * time.Minute
	}
	return s.opts.AccessTokenTTL
}

func (s *Service) refreshTokenTTL() time.Duration {
	if cfg, ok := s.currentSettings(); ok && cfg.RefreshTokenTTLDays > 0 {
		return time.Duration(cfg.RefreshTokenTTLDays) * 24 * time.Hour
	}
	return s.opts.RefreshTokenTTL
}

func (s *Service) cliRefreshTokenDays() int {
	if cfg, ok := s.currentSettings(); ok && cfg.CLIRefreshTokenTTLDays > 0 {
		return cfg.CLIRefreshTokenTTLDays
	}
	return DefaultCLIRefreshDays
}

func (s *Service) defaultOAuthRole() Role {
	if cfg, ok := s.currentSettings(); ok && IsValidRole(string(cfg.DefaultOAuthRole)) {
		return Role(cfg.DefaultOAuthRole)
	}
	return RoleViewer
}

// RefreshTTLSeconds returns cookie max-age matching the server refresh session lifetime.
func (s *Service) RefreshTTLSeconds() int {
	return int(s.refreshTokenTTL().Seconds())
}

// RewritePublicURL rewrites an internal Forge URL to the browser-reachable ForgePublicURL.
func (s *Service) RewritePublicURL(raw string) string {
	return RewritePublicForgeURL(raw, s.opts.ForgeURL, s.opts.ForgePublicURL)
}

// RewritePublicForgeURL replaces the internal Forge origin prefix with the public Forge origin when configured,
// and resolves Forge-relative paths (e.g. "/owner/repo/actions/runs/1") against the public Forge base.
func RewritePublicForgeURL(raw, internalURL, publicURL string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	internalBase := strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(internalURL), "/"), "/api/v1")
	publicBase := strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(publicURL), "/"), "/api/v1")
	if strings.HasPrefix(trimmed, "/") && !strings.HasPrefix(trimmed, "//") {
		if publicBase != "" {
			return publicBase + trimmed
		}
		if internalBase != "" {
			return internalBase + trimmed
		}
		return trimmed
	}
	if internalBase == "" || publicBase == "" || strings.EqualFold(internalBase, publicBase) {
		return trimmed
	}
	if strings.HasPrefix(trimmed, internalBase+"/") || trimmed == internalBase {
		return publicBase + trimmed[len(internalBase):]
	}
	parsedRaw, errRaw := url.Parse(trimmed)
	parsedInt, errInt := url.Parse(internalBase)
	parsedPub, errPub := url.Parse(publicBase)
	if errRaw == nil && errInt == nil && errPub == nil &&
		parsedRaw.Host != "" && strings.EqualFold(parsedRaw.Host, parsedInt.Host) &&
		strings.EqualFold(parsedRaw.Scheme, parsedInt.Scheme) {
		parsedRaw.Scheme = parsedPub.Scheme
		parsedRaw.Host = parsedPub.Host
		if pubPath := strings.TrimRight(parsedPub.Path, "/"); pubPath != "" {
			if intPath := strings.TrimRight(parsedInt.Path, "/"); intPath != "" && strings.HasPrefix(parsedRaw.Path, intPath) {
				parsedRaw.Path = pubPath + strings.TrimPrefix(parsedRaw.Path, intPath)
			} else if !strings.HasPrefix(parsedRaw.Path, pubPath+"/") && parsedRaw.Path != pubPath {
				parsedRaw.Path = pubPath + parsedRaw.Path
			}
		}
		return parsedRaw.String()
	}
	return trimmed
}

// ValidateAdminToken checks candidate against MERGERAIL_ADMIN_TOKEN in constant time.
func (s *Service) ValidateAdminToken(candidate string) bool {
	if s.opts.AdminToken == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(strings.TrimSpace(candidate)), []byte(s.opts.AdminToken)) == 1
}

// SyntheticLocalAdmin returns an anonymous local admin actor used only when authentication is disabled.
func (s *Service) SyntheticLocalAdmin() Actor {
	return Actor{
		UserID:       "",
		Username:     "local-admin",
		DisplayName:  "Local Admin",
		Role:         RoleAdmin,
		AuthMethod:   "anonymous_local",
		Capabilities: CapabilitiesForRole(RoleAdmin),
	}
}

// LoginWithAdminToken validates MERGERAIL_ADMIN_TOKEN and issues a standard dual-token session.
func (s *Service) LoginWithAdminToken(ctx context.Context, token, userAgent, ip string) (TokenPair, error) {
	if !s.ValidateAdminToken(token) {
		s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
			Category:     domain.AuditCategoryAuth,
			Action:       domain.AuditActionLoginFailed,
			Result:       domain.AuditResultFailed,
			ActorType:    domain.AuditActorSystem,
			TargetType:   "auth",
			TargetID:     "admin_token",
			IPAddress:    ip,
			Summary:      "Rejected sign-in attempt with invalid MERGERAIL_ADMIN_TOKEN",
			MetadataJSON: MarshalAuditMetadata(map[string]any{"method": "admin_token", "reason": "invalid_token"}),
		})
		return TokenPair{}, domain.ErrUnauthorized
	}
	user, err := s.store.EnsureBreakGlassUser(ctx)
	if err != nil {
		return TokenPair{}, err
	}
	pair, err := s.issueDualTokenSession(ctx, user, "admin_token_login", userAgent, ip)
	if err != nil {
		return TokenPair{}, err
	}
	s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
		Category:     domain.AuditCategoryAuth,
		Action:       domain.AuditActionAdminTokenLogin,
		Result:       domain.AuditResultSuccess,
		ActorType:    domain.AuditActorUser,
		ActorID:      user.ID,
		ActorName:    user.Username,
		TargetType:   "session",
		TargetID:     shortID(pair.Actor.SessionFamilyID),
		IPAddress:    ip,
		Summary:      "Signed in via MERGERAIL_ADMIN_TOKEN (dual-token session issued)",
		MetadataJSON: MarshalAuditMetadata(map[string]any{"role": user.Role, "auth_method": "admin_token"}),
	})
	return pair, nil
}

// Refresh rotates a refresh token atomically; replays revoke the whole session family.
func (s *Service) Refresh(ctx context.Context, rawRefreshToken, userAgent, ip string) (TokenPair, error) {
	rawRefreshToken = strings.TrimSpace(rawRefreshToken)
	if rawRefreshToken == "" {
		return TokenPair{}, domain.ErrUnauthorized
	}
	oldHash := hashSecret(rawRefreshToken)
	// Enforce strict web-vs-CLI session isolation: reject CLI refresh tokens on web cookie endpoint.
	if existing, findErr := s.store.FindAuthSessionByTokenHash(ctx, oldHash); findErr != nil {
		return TokenPair{}, findErr
	} else if existing != nil && existing.SessionKind != "" && existing.SessionKind != "web" {
		return TokenPair{}, domain.ErrUnauthorized
	}

	newRaw, err := randomTokenString(32)
	if err != nil {
		return TokenPair{}, err
	}
	newHash := hashSecret(newRaw)
	now := s.now()
	newExp := now.Add(s.refreshTokenTTL())

	rotated, reusedFamilyID, err := s.store.RotateAuthSession(ctx, oldHash, newHash, newExp, userAgent, ip)
	if err != nil {
		if errors.Is(err, domain.ErrTokenReused) {
			s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
				Category:     domain.AuditCategoryAuth,
				Action:       domain.AuditActionTokenReplayRevoked,
				Result:       domain.AuditResultDenied,
				ActorType:    domain.AuditActorSystem,
				TargetType:   "session",
				TargetID:     shortID(reusedFamilyID),
				IPAddress:    ip,
				Summary:      fmt.Sprintf("Revoked session family %s after refresh token replay from %s", shortID(reusedFamilyID), ip),
				MetadataJSON: MarshalAuditMetadata(map[string]any{"session_kind": "web", "family_prefix": shortID(reusedFamilyID)}),
			})
		}
		return TokenPair{}, err
	}
	if rotated.SessionKind != "" && rotated.SessionKind != "web" {
		_ = s.store.RevokeAuthSessionFamily(ctx, rotated.FamilyID)
		return TokenPair{}, domain.ErrUnauthorized
	}

	user, err := s.store.GetUserByID(ctx, rotated.UserID)
	if err != nil || user == nil || user.Disabled {
		_ = s.store.RevokeAuthSessionFamily(ctx, rotated.FamilyID)
		return TokenPair{}, domain.ErrUnauthorized
	}

	accessTTL := s.accessTokenTTL()
	accessJWT, err := IssueAccessToken(s.jwtSecret, user.ID, user.Username, user.Role, rotated.FamilyID, now, accessTTL)
	if err != nil {
		return TokenPair{}, err
	}
	return TokenPair{
		AccessToken:      accessJWT,
		ExpiresInSec:     int(accessTTL.Seconds()),
		RefreshToken:     newRaw,
		RefreshExpiresAt: newExp,
		Actor:            actorFromUserWithCap(*user, "jwt", rotated.FamilyID, "web", "", nil),
	}, nil
}

// Logout revokes the session family associated with rawRefreshToken or the current actor's family.
func (s *Service) Logout(ctx context.Context, rawRefreshToken string, actor *Actor) error {
	if actor != nil && actor.SessionFamilyID != "" {
		if err := s.store.RevokeAuthSessionFamily(ctx, actor.SessionFamilyID); err != nil {
			return err
		}
		actorType, actorID, actorName := ActorAuditIdentity(actor)
		s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
			Category:     domain.AuditCategoryAuth,
			Action:       domain.AuditActionLogout,
			Result:       domain.AuditResultSuccess,
			ActorType:    actorType,
			ActorID:      actorID,
			ActorName:    actorName,
			TargetType:   "session",
			TargetID:     shortID(actor.SessionFamilyID),
			Summary:      fmt.Sprintf("Signed out and revoked session family %s", shortID(actor.SessionFamilyID)),
			MetadataJSON: MarshalAuditMetadata(map[string]any{"session_kind": actor.SessionKind}),
		})
		return nil
	}
	if raw := strings.TrimSpace(rawRefreshToken); raw != "" {
		logoutNonce, err := randomTokenString(16)
		if err != nil {
			return err
		}
		rotated, reusedFam, err := s.store.RotateAuthSession(ctx, hashSecret(raw), hashSecret("logout-"+logoutNonce), s.now().Add(-time.Second), "", "")
		famID, uid := reusedFam, ""
		if err == nil && rotated.FamilyID != "" {
			famID, uid = rotated.FamilyID, rotated.UserID
		}
		if famID != "" {
			if err := s.store.RevokeAuthSessionFamily(ctx, famID); err != nil {
				return err
			}
			actorType, actorID, actorName := ActorAuditIdentity(actor)
			if actor == nil && uid != "" {
				actorType, actorID = domain.AuditActorUser, uid
				if u, uErr := s.store.GetUserByID(ctx, uid); uErr == nil && u != nil {
					actorName = u.Username
				}
			}
			s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
				Category:   domain.AuditCategoryAuth,
				Action:     domain.AuditActionLogout,
				Result:     domain.AuditResultSuccess,
				ActorType:  actorType,
				ActorID:    actorID,
				ActorName:  actorName,
				TargetType: "session",
				TargetID:   shortID(famID),
				Summary:    fmt.Sprintf("Signed out and revoked session family %s", shortID(famID)),
			})
			return nil
		}
	}
	return nil
}

// AuthenticateRequest resolves the Actor from Authorization: Bearer header (JWT, mrk_ API token, or legacy MERGERAIL_ADMIN_TOKEN).
// When auth is disabled, returns a synthetic local admin actor.
func (s *Service) AuthenticateRequest(c *gin.Context) (*Actor, error) {
	if !s.AuthRequired() {
		a := s.SyntheticLocalAdmin()
		return &a, nil
	}
	authz := strings.TrimSpace(c.GetHeader("Authorization"))
	if !strings.HasPrefix(strings.ToLower(authz), "bearer ") {
		return nil, domain.ErrUnauthorized
	}
	raw := strings.TrimSpace(authz[7:])
	if raw == "" {
		return nil, domain.ErrUnauthorized
	}
	ctx := c.Request.Context()

	// 1. Short-lived Access JWT (reload authoritative role/disabled state and active session family from SQLite).
	if strings.Count(raw, ".") == 2 {
		claims, err := VerifyAccessToken(s.jwtSecret, raw, s.now())
		if err == nil {
			// RFC 8707 audience isolation: MCP-scoped OAuth 2.1 tokens must not access /api/v1/*.
			if strings.TrimSpace(claims.Audience) != "" {
				return nil, domain.ErrUnauthorized
			}
			uid, idErr := claims.UserID()
			if idErr == nil {
				user, uErr := s.store.GetUserByID(ctx, uid)
				if uErr == nil && user != nil && !user.Disabled {
					sessionKind := "web"
					var roleCap string
					var scopes []string
					if claims.SessionID != "" {
						fam, famErr := s.store.GetAuthSessionFamilyStatus(ctx, claims.SessionID)
						if famErr != nil || fam == nil || !fam.Active {
							return nil, domain.ErrUnauthorized
						}
						if fam.UserID != "" && fam.UserID != user.ID {
							return nil, domain.ErrUnauthorized
						}
						if fam.SessionKind == "mcp" {
							return nil, domain.ErrUnauthorized
						}
						sessionKind = fam.SessionKind
						roleCap = fam.RoleCap
						scopes = fam.Scopes
					}
					a := actorFromUserWithCap(*user, "jwt", claims.SessionID, sessionKind, roleCap, scopes)
					return &a, nil
				}
			}
		}
		return nil, domain.ErrUnauthorized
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

// AuthenticateMCPRequest resolves the Actor for Streamable HTTP /mcp requests.
// Accepts audience-bound MCP OAuth 2.1 JWTs (aud == expectedResource, session_kind == "mcp"),
// revocable mrk_... Service API Tokens, or MERGERAIL_ADMIN_TOKEN.
func (s *Service) AuthenticateMCPRequest(c *gin.Context, expectedResource string) (*Actor, error) {
	if !s.AuthRequired() {
		a := s.SyntheticLocalAdmin()
		return &a, nil
	}
	authz := strings.TrimSpace(c.GetHeader("Authorization"))
	if !strings.HasPrefix(strings.ToLower(authz), "bearer ") {
		return nil, domain.ErrUnauthorized
	}
	raw := strings.TrimSpace(authz[7:])
	if raw == "" {
		return nil, domain.ErrUnauthorized
	}
	ctx := c.Request.Context()

	// 1. Audience-bound MCP OAuth 2.1 Access JWT.
	if strings.Count(raw, ".") == 2 {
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
		uid, idErr := claims.UserID()
		if idErr != nil {
			return nil, domain.ErrUnauthorized
		}
		user, uErr := s.store.GetUserByID(ctx, uid)
		if uErr != nil || user == nil || user.Disabled {
			return nil, domain.ErrUnauthorized
		}
		fam, famErr := s.store.GetAuthSessionFamilyStatus(ctx, claims.SessionID)
		if famErr != nil || fam == nil || !fam.Active || fam.SessionKind != "mcp" {
			return nil, domain.ErrUnauthorized
		}
		if fam.UserID != "" && fam.UserID != user.ID {
			return nil, domain.ErrUnauthorized
		}
		a := actorFromUserWithCap(*user, "jwt", claims.SessionID, "mcp", fam.RoleCap, fam.Scopes)
		return &a, nil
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

func (s *Service) authenticateAdminToken(ctx context.Context) (*Actor, error) {
	user, err := s.store.EnsureBreakGlassUser(ctx)
	if err == nil {
		a := actorFromUser(user, "admin_token", "", nil)
		return &a, nil
	}
	a := Actor{
		UserID:       "",
		Username:     "admin-token",
		DisplayName:  "Admin Token",
		Role:         RoleAdmin,
		AuthMethod:   "admin_token",
		Capabilities: CapabilitiesForRole(RoleAdmin),
	}
	return &a, nil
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
	if name == "" || len(name) > 80 {
		return domain.APIToken{}, "", fmt.Errorf("%w: token name must be 1..80 chars", domain.ErrInvalidPolicy)
	}
	if !IsValidRole(string(role)) {
		return domain.APIToken{}, "", fmt.Errorf("%w: invalid token role %q", domain.ErrInvalidPolicy, role)
	}
	// Non-admins cannot mint a token with higher privileges than their own role.
	if roleRank(role) > roleRank(actor.Role) {
		return domain.APIToken{}, "", fmt.Errorf("%w: cannot mint token above your own role", domain.ErrForbidden)
	}
	cleanScopes := make([]string, 0, len(scopes))
	for _, sc := range scopes {
		sc = strings.TrimSpace(sc)
		if sc == "" {
			continue
		}
		if !IsValidCapability(sc) {
			return domain.APIToken{}, "", fmt.Errorf("%w: unknown capability scope %q", domain.ErrInvalidPolicy, sc)
		}
		cleanScopes = append(cleanScopes, sc)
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

func (s *Service) issueDualTokenSession(ctx context.Context, user domain.User, authMethod, userAgent, ip string) (TokenPair, error) {
	now := s.now()
	familyID, err := businessid.New()
	if err != nil {
		return TokenPair{}, err
	}
	rawRefresh, err := randomTokenString(32)
	if err != nil {
		return TokenPair{}, err
	}
	refreshExp := now.Add(s.refreshTokenTTL())
	if _, err := s.store.CreateAuthSession(ctx, domain.AuthSession{
		FamilyID:    familyID,
		UserID:      user.ID,
		TokenHash:   hashSecret(rawRefresh),
		ExpiresAt:   refreshExp,
		UserAgent:   truncateUA(userAgent),
		IP:          ip,
		CreatedAt:   now,
		SessionKind: "web",
	}); err != nil {
		return TokenPair{}, err
	}
	accessTTL := s.accessTokenTTL()
	accessJWT, err := IssueAccessToken(s.jwtSecret, user.ID, user.Username, user.Role, familyID, now, accessTTL)
	if err != nil {
		return TokenPair{}, err
	}
	return TokenPair{
		AccessToken:      accessJWT,
		ExpiresInSec:     int(accessTTL.Seconds()),
		RefreshToken:     rawRefresh,
		RefreshExpiresAt: refreshExp,
		Actor:            actorFromUserWithCap(user, authMethod, familyID, "web", "", nil),
	}, nil
}

func actorFromUser(u domain.User, authMethod, familyID string, scopes []string) Actor {
	role := Role(u.Role)
	if !IsValidRole(u.Role) {
		role = RoleViewer
	}
	caps := ResolveEffectiveCapabilities(role, scopes)
	return Actor{
		UserID:          u.ID,
		Username:        u.Username,
		DisplayName:     u.DisplayName,
		AvatarURL:       u.AvatarURL,
		Role:            role,
		AuthMethod:      authMethod,
		SessionFamilyID: familyID,
		Capabilities:    caps,
	}
}

func roleRank(r Role) int {
	switch r {
	case RoleAdmin:
		return 3
	case RoleOperator:
		return 2
	default:
		return 1
	}
}

func minRole(a, b Role) Role {
	if roleRank(a) <= roleRank(b) {
		return a
	}
	return b
}

func hashSecret(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func randomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}

func randomTokenString(n int) (string, error) {
	b, err := randomBytes(n)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func shortID(v string) string {
	if len(v) > 8 {
		return v[:8]
	}
	return v
}

func truncateUA(ua string) string {
	ua = strings.TrimSpace(ua)
	if len(ua) > 200 {
		return ua[:200]
	}
	return ua
}
