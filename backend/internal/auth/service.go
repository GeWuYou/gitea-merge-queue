package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/store"
)

// Cookie names, paths, and token prefixes used by the authentication layer.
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
	store                      store.Store
	opts                       Options
	jwtSecret                  []byte
	httpClient                 *http.Client
	logger                     *slog.Logger
	settingsMu                 sync.RWMutex
	settings                   SettingsProvider
	loginLimiter               *RateLimiter
	refreshLimiter             *RateLimiter
	cliStartLimiter            *RateLimiter
	cliExchangeLimiter         *RateLimiter
	cliPollLimiter             *RateLimiter
	cliRefreshLimiter          *RateLimiter
	oauthRegisterLimiter       *RateLimiter
	oauthRegisterGlobalLimiter *RateLimiter
	oauthTokenLimiter          *RateLimiter
	adminBearerAuditMu         sync.Mutex
	adminBearerAuditAt         map[string]time.Time
	roleCacheMu                sync.RWMutex
	roleCache                  map[string]roleSnapshot
	passkeys                   *passkeyChallengeStore
	now                        func() time.Time
	trustedOrigins             map[string]bool
}

// NewService initializes the auth service, loading or persisting a random HS256 secret when needed.
func NewService(ctx context.Context, st store.Store, opts Options) (*Service, error) {
	opts = normalizeServiceOptions(opts)
	secretBytes, err := initJWTSigningSecret(ctx, st, opts.JWTSecret)
	if err != nil {
		return nil, err
	}
	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}

	return &Service{
		store:                      st,
		opts:                       opts,
		jwtSecret:                  secretBytes,
		httpClient:                 httpClient,
		logger:                     opts.Logger,
		loginLimiter:               NewRateLimiter(15, time.Minute),
		refreshLimiter:             NewRateLimiter(45, time.Minute),
		cliStartLimiter:            NewRateLimiter(15, time.Minute),
		cliExchangeLimiter:         NewRateLimiter(30, time.Minute),
		cliPollLimiter:             NewRateLimiter(60, time.Minute),
		cliRefreshLimiter:          NewRateLimiter(45, time.Minute),
		oauthRegisterLimiter:       NewRateLimiter(15, time.Minute),
		oauthRegisterGlobalLimiter: NewRateLimiter(30, time.Minute),
		oauthTokenLimiter:          NewRateLimiter(45, time.Minute),
		adminBearerAuditAt:         make(map[string]time.Time),
		passkeys:                   newPasskeyChallengeStore(),
		now:                        func() time.Time { return time.Now().UTC() },
		trustedOrigins:             buildTrustedOrigins(opts.TrustedOrigins, opts.PublicURL),
	}, nil
}

func normalizeServiceOptions(opts Options) Options {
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
	return opts
}

func initJWTSigningSecret(ctx context.Context, st store.Store, configured string) ([]byte, error) {
	if s := strings.TrimSpace(configured); s != "" {
		secretBytes := []byte(s)
		if len(secretBytes) < 32 {
			sum := sha256.Sum256(secretBytes)
			return sum[:], nil
		}
		return secretBytes, nil
	}
	persisted, err := st.GetOrCreateSystemSecret(ctx, "jwt_hs256_secret", func() (string, error) {
		raw, rErr := randomBytes(32)
		if rErr != nil {
			return "", rErr
		}
		return base64.RawURLEncoding.EncodeToString(raw), nil
	})
	if err != nil {
		return nil, fmt.Errorf("init jwt signing secret: %w", err)
	}
	decoded, decErr := base64.RawURLEncoding.DecodeString(persisted)
	if decErr == nil && len(decoded) >= 32 {
		return decoded, nil
	}
	sum := sha256.Sum256([]byte(persisted))
	return sum[:], nil
}

func buildTrustedOrigins(origins []string, publicURL string) map[string]bool {
	trusted := make(map[string]bool)
	for _, o := range origins {
		if norm := normalizeOrigin(o); norm != "" {
			trusted[norm] = true
		}
	}
	if publicURL != "" {
		if norm := normalizeOrigin(publicURL); norm != "" {
			trusted[norm] = true
		}
	}
	return trusted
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

func (s *Service) defaultOAuthRole(ctx context.Context) Role {
	if cfg, ok := s.currentSettings(); ok && s.IsKnownRole(ctx, string(cfg.DefaultOAuthRole)) {
		return Role(domain.NormalizeRoleSlug(string(cfg.DefaultOAuthRole)))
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
		return resolveRelativeForgeURL(trimmed, internalBase, publicBase)
	}
	if internalBase == "" || publicBase == "" || strings.EqualFold(internalBase, publicBase) {
		return trimmed
	}
	if strings.HasPrefix(trimmed, internalBase+"/") || trimmed == internalBase {
		return publicBase + trimmed[len(internalBase):]
	}
	return rewriteParsedForgeURL(trimmed, internalBase, publicBase)
}

func resolveRelativeForgeURL(trimmed, internalBase, publicBase string) string {
	if publicBase != "" {
		return publicBase + trimmed
	}
	if internalBase != "" {
		return internalBase + trimmed
	}
	return trimmed
}

func rewriteParsedForgeURL(trimmed, internalBase, publicBase string) string {
	parsedRaw, errRaw := url.Parse(trimmed)
	parsedInt, errInt := url.Parse(internalBase)
	parsedPub, errPub := url.Parse(publicBase)
	if errRaw != nil || errInt != nil || errPub != nil {
		return trimmed
	}
	if parsedRaw.Host == "" || !strings.EqualFold(parsedRaw.Host, parsedInt.Host) || !strings.EqualFold(parsedRaw.Scheme, parsedInt.Scheme) {
		return trimmed
	}
	parsedRaw.Scheme = parsedPub.Scheme
	parsedRaw.Host = parsedPub.Host
	if pubPath := strings.TrimRight(parsedPub.Path, "/"); pubPath != "" {
		intPath := strings.TrimRight(parsedInt.Path, "/")
		switch {
		case intPath != "" && strings.HasPrefix(parsedRaw.Path, intPath):
			parsedRaw.Path = pubPath + strings.TrimPrefix(parsedRaw.Path, intPath)
		case !strings.HasPrefix(parsedRaw.Path, pubPath+"/") && parsedRaw.Path != pubPath:
			parsedRaw.Path = pubPath + parsedRaw.Path
		}
	}
	return parsedRaw.String()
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
