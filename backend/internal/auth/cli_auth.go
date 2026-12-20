package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/google/uuid"
)

const (
	CLIAuthRequestTTL        = 5 * time.Minute
	CLIAuthCodeTTL           = 60 * time.Second
	CLIAuthPollIntervalSec   = 3
	DefaultCLIRefreshDays    = 30
	MinCLIRefreshDays        = 1
	MaxCLIRefreshDays        = 365
	userCodeAlphabet         = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789" // 32 unambiguous chars (no 0/O/1/I)
)

// CLIAuthStartInput captures validated client parameters for starting a CLI/MCP browser authorization.
type CLIAuthStartInput struct {
	ClientName          string
	Mode                string // "loopback" | "device" (defaults to "loopback" when loopback_uri is set, else "device")
	LoopbackURI         string
	CodeChallenge       string
	CodeChallengeMethod string // "" or "S256"
	RequestedPreset     string
	RequestedIP         string
}

// CLIAuthStartResult is returned when a CLI/MCP authorization request is created.
type CLIAuthStartResult struct {
	RequestID       string
	UserCode        string
	DeviceCode      string
	AuthorizeURL    string
	ExpiresInSec    int
	PollIntervalSec int
}

// CLIAuthApproveResult is returned when a signed-in human approves a CLI/MCP authorization request.
type CLIAuthApproveResult struct {
	Mode        string
	CallbackURL string
}

// CLIAuthDenyResult is returned when a signed-in human denies a CLI/MCP authorization request.
type CLIAuthDenyResult struct {
	CallbackURL string
}

// CLIAuthPollResult represents a single device-mode poll outcome.
type CLIAuthPollResult struct {
	Status          string // "approved" | "authorization_pending" | "slow_down" | "access_denied" | "expired_token"
	PollIntervalSec int
	Token           *TokenPair
}

// ValidateLoopbackURI strictly validates an RFC 8252 loopback redirect URI for CLI OAuth2:
// ONLY scheme "http", host "127.0.0.1" or "::1", port 1024..65535, exact path "/callback",
// and empty userinfo, query, and fragment.
func ValidateLoopbackURI(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("%w: loopback_uri is required for loopback mode", domain.ErrInvalidPolicy)
	}
	if strings.ContainsAny(trimmed, " \t\r\n?#") {
		return "", fmt.Errorf("%w: loopback_uri must not contain whitespace, query, or fragment", domain.ErrInvalidPolicy)
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("%w: malformed loopback_uri", domain.ErrInvalidPolicy)
	}
	if u.Scheme != "http" {
		return "", fmt.Errorf("%w: loopback_uri scheme must be http", domain.ErrInvalidPolicy)
	}
	if u.Opaque != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%w: loopback_uri must not include userinfo, query, or fragment", domain.ErrInvalidPolicy)
	}
	if u.Path != "/callback" || u.RawPath != "" {
		return "", fmt.Errorf("%w: loopback_uri path must be /callback", domain.ErrInvalidPolicy)
	}
	host, portStr, err := net.SplitHostPort(u.Host)
	if err != nil {
		return "", fmt.Errorf("%w: loopback_uri must include an explicit port", domain.ErrInvalidPolicy)
	}
	if host != "127.0.0.1" && host != "::1" {
		return "", fmt.Errorf("%w: loopback_uri host must be 127.0.0.1 or ::1", domain.ErrInvalidPolicy)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || strconv.Itoa(port) != portStr || port < 1024 || port > 65535 {
		return "", fmt.Errorf("%w: loopback_uri port must be between 1024 and 65535", domain.ErrInvalidPolicy)
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(port)) + "/callback", nil
}

// ComputePKCES256Challenge computes the RFC 7636 S256 code challenge for verifier.
func ComputePKCES256Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// VerifyPKCES256 verifies a PKCE S256 code_verifier against a stored code_challenge in constant time.
func VerifyPKCES256(verifier, challenge string) bool {
	if len(verifier) < 43 || len(verifier) > 128 || len(challenge) < 43 || len(challenge) > 128 {
		return false
	}
	computed := ComputePKCES256Challenge(verifier)
	return subtle.ConstantTimeCompare([]byte(computed), []byte(challenge)) == 1
}

func isValidPKCEChallenge(challenge string) bool {
	if len(challenge) < 43 || len(challenge) > 128 {
		return false
	}
	for i := 0; i < len(challenge); i++ {
		c := challenge[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return true
}

// GenerateUserCode generates an unambiguous 8-character human verification code formatted as XXXX-XXXX.
func GenerateUserCode() (string, error) {
	raw, err := randomBytes(8)
	if err != nil {
		return "", err
	}
	buf := make([]byte, 9)
	for i := range 4 {
		buf[i] = userCodeAlphabet[raw[i]&31]
	}
	buf[4] = '-'
	for i := range 4 {
		buf[5+i] = userCodeAlphabet[raw[4+i]&31]
	}
	return string(buf), nil
}

func validateRequestedPreset(preset string) (string, error) {
	p := strings.ToLower(strings.TrimSpace(preset))
	switch p {
	case "", "analyst", "operator", "tuner", "custom":
		return p, nil
	default:
		return "", fmt.Errorf("%w: unsupported requested_preset %q", domain.ErrInvalidPolicy, preset)
	}
}

// AllowCLIStartRate checks per-IP sliding-window rate limit for CLI auth initiation.
func (s *Service) AllowCLIStartRate(ip string) (bool, int) {
	return s.cliStartLimiter.Allow(ip, s.now())
}

// AllowCLIExchangeRate checks per-IP sliding-window rate limit for CLI auth code exchange.
func (s *Service) AllowCLIExchangeRate(ip string) (bool, int) {
	return s.cliExchangeLimiter.Allow(ip, s.now())
}

// AllowCLIPollRate checks per-IP sliding-window rate limit for CLI device polling.
func (s *Service) AllowCLIPollRate(ip string) (bool, int) {
	return s.cliPollLimiter.Allow(ip, s.now())
}

// AllowCLIRefreshRate checks per-IP sliding-window rate limit for CLI token refresh.
func (s *Service) AllowCLIRefreshRate(ip string) (bool, int) {
	return s.cliRefreshLimiter.Allow(ip, s.now())
}

// StartCLIAuth creates a pending CLI/MCP authorization request bound to a PKCE S256 challenge.
func (s *Service) StartCLIAuth(ctx context.Context, in CLIAuthStartInput, r *http.Request) (CLIAuthStartResult, error) {
	clientName := strings.TrimSpace(in.ClientName)
	if clientName == "" || len(clientName) > 80 {
		return CLIAuthStartResult{}, fmt.Errorf("%w: client_name must be 1..80 characters", domain.ErrInvalidPolicy)
	}
	method := strings.TrimSpace(in.CodeChallengeMethod)
	if method != "" && method != "S256" {
		return CLIAuthStartResult{}, fmt.Errorf("%w: code_challenge_method must be S256", domain.ErrInvalidPolicy)
	}
	challenge := strings.TrimSpace(in.CodeChallenge)
	if !isValidPKCEChallenge(challenge) {
		return CLIAuthStartResult{}, fmt.Errorf("%w: invalid PKCE S256 code_challenge", domain.ErrInvalidPolicy)
	}
	preset, err := validateRequestedPreset(in.RequestedPreset)
	if err != nil {
		return CLIAuthStartResult{}, err
	}

	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	if mode == "" {
		if strings.TrimSpace(in.LoopbackURI) != "" {
			mode = "loopback"
		} else {
			mode = "device"
		}
	}
	var canonicalLoopback string
	switch mode {
	case "loopback":
		canonicalLoopback, err = ValidateLoopbackURI(in.LoopbackURI)
		if err != nil {
			return CLIAuthStartResult{}, err
		}
	case "device":
		if strings.TrimSpace(in.LoopbackURI) != "" {
			return CLIAuthStartResult{}, fmt.Errorf("%w: loopback_uri must be empty in device mode", domain.ErrInvalidPolicy)
		}
	default:
		return CLIAuthStartResult{}, fmt.Errorf("%w: unsupported mode %q", domain.ErrInvalidPolicy, in.Mode)
	}

	reqID := uuid.NewString()
	deviceCode, err := randomTokenString(32)
	if err != nil {
		return CLIAuthStartResult{}, err
	}
	userCode, err := GenerateUserCode()
	if err != nil {
		return CLIAuthStartResult{}, err
	}
	now := s.now()
	expiresAt := now.Add(CLIAuthRequestTTL)

	created, err := s.store.CreateCLIAuthRequest(ctx, domain.CLIAuthRequest{
		ID:              reqID,
		UserCode:        userCode,
		DeviceCodeHash:  hashSecret(deviceCode),
		CodeChallenge:   challenge,
		LoopbackURI:     canonicalLoopback,
		ClientName:      clientName,
		RequestedIP:     strings.TrimSpace(in.RequestedIP),
		RequestedPreset: preset,
		Status:          domain.CLIAuthStatusPending,
		ExpiresAt:       expiresAt,
		CreatedAt:       now,
	})
	if err != nil {
		return CLIAuthStartResult{}, err
	}

	respDeviceCode := ""
	if mode == "device" {
		respDeviceCode = deviceCode
	}
	return CLIAuthStartResult{
		RequestID:       created.ID,
		UserCode:        created.UserCode,
		DeviceCode:      respDeviceCode,
		AuthorizeURL:    s.cliAuthorizeURL(r, created.ID),
		ExpiresInSec:    int(CLIAuthRequestTTL.Seconds()),
		PollIntervalSec: CLIAuthPollIntervalSec,
	}, nil
}

func (s *Service) cliAuthorizeURL(r *http.Request, requestID string) string {
	path := "/cli/authorize/" + url.PathEscape(requestID)
	if s.opts.PublicURL != "" {
		return s.opts.PublicURL + path
	}
	if r != nil && r.Host != "" {
		scheme := "http"
		if IsRequestHTTPS(r) {
			scheme = "https"
		}
		return scheme + "://" + r.Host + path
	}
	return path
}

// GetCLIAuthRequest retrieves a CLI authorization request for browser consent display.
func (s *Service) GetCLIAuthRequest(ctx context.Context, id string) (*domain.CLIAuthRequest, error) {
	req, err := s.store.GetCLIAuthRequestByID(ctx, strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}
	if req == nil {
		return nil, fmt.Errorf("%w: cli auth request", domain.ErrNotFound)
	}
	if req.Status == domain.CLIAuthStatusPending && s.now().After(req.ExpiresAt) {
		req.Status = domain.CLIAuthStatusExpired
	}
	return req, nil
}

func requireInteractiveConsentActor(actor Actor) error {
	if actor.AuthMethod == "api_token" || actor.SessionKind == "cli" || actor.SessionKind == "mcp" {
		return fmt.Errorf("%w: CLI authorization requests may only be approved or denied from an interactive browser session", domain.ErrForbidden)
	}
	return nil
}

// ApproveCLIAuthRequest approves a pending CLI authorization request with strict anti-privilege-escalation checks.
func (s *Service) ApproveCLIAuthRequest(
	ctx context.Context,
	id string,
	actor Actor,
	role Role,
	scopes []string,
	expiresInDays int,
) (CLIAuthApproveResult, error) {
	if err := requireInteractiveConsentActor(actor); err != nil {
		return CLIAuthApproveResult{}, err
	}
	if !IsValidRole(string(role)) {
		return CLIAuthApproveResult{}, fmt.Errorf("%w: invalid role %q", domain.ErrInvalidPolicy, role)
	}
	// Anti-privilege-escalation: never approve above the approving actor's own role.
	if roleRank(role) > roleRank(actor.Role) {
		return CLIAuthApproveResult{}, fmt.Errorf("%w: cannot approve CLI session above your own role", domain.ErrForbidden)
	}

	cleanScopes := make([]string, 0, len(scopes))
	seen := make(map[string]bool, len(scopes))
	for _, raw := range scopes {
		sc := strings.TrimSpace(raw)
		if sc == "" || seen[sc] {
			continue
		}
		if !IsValidCapability(sc) {
			return CLIAuthApproveResult{}, fmt.Errorf("%w: unknown capability scope %q", domain.ErrInvalidPolicy, sc)
		}
		seen[sc] = true
		cleanScopes = append(cleanScopes, sc)
	}

	// Verify the approving actor actually holds every effective capability being granted.
	effectiveGranted := ResolveEffectiveCapabilities(role, cleanScopes)
	for _, capNeeded := range effectiveGranted {
		if err := Authorize(&actor, capNeeded); err != nil {
			return CLIAuthApproveResult{}, fmt.Errorf("%w: cannot grant capability %s that you do not hold", domain.ErrForbidden, capNeeded)
		}
	}

	if expiresInDays <= 0 {
		expiresInDays = s.cliRefreshTokenDays()
	} else if expiresInDays < MinCLIRefreshDays {
		expiresInDays = MinCLIRefreshDays
	} else if expiresInDays > MaxCLIRefreshDays {
		expiresInDays = MaxCLIRefreshDays
	}

	existing, err := s.store.GetCLIAuthRequestByID(ctx, strings.TrimSpace(id))
	if err != nil {
		return CLIAuthApproveResult{}, err
	}
	if existing == nil {
		return CLIAuthApproveResult{}, fmt.Errorf("%w: cli auth request", domain.ErrNotFound)
	}
	now := s.now()
	if existing.Status != domain.CLIAuthStatusPending {
		return CLIAuthApproveResult{}, fmt.Errorf("%w: authorization request is already %s", domain.ErrVersionConflict, existing.Status)
	}
	if now.After(existing.ExpiresAt) {
		return CLIAuthApproveResult{}, fmt.Errorf("%w: authorization request expired", domain.ErrVersionConflict)
	}

	userID := actor.UserID
	if userID <= 0 {
		u, uErr := s.store.EnsureBreakGlassUser(ctx)
		if uErr != nil {
			return CLIAuthApproveResult{}, uErr
		}
		userID = u.ID
	}

	var authCode, authCodeHash string
	authCodeExpiresAt := now.Add(CLIAuthCodeTTL)
	if existing.Mode() == "loopback" || existing.Mode() == "oauth_redirect" {
		authCode, err = randomTokenString(32)
		if err != nil {
			return CLIAuthApproveResult{}, err
		}
		authCodeHash = hashSecret(authCode)
	}

	updated, err := s.store.ApproveCLIAuthRequest(
		ctx, existing.ID, userID, string(role), cleanScopes, expiresInDays,
		authCodeHash, authCodeExpiresAt,
	)
	if err != nil {
		return CLIAuthApproveResult{}, err
	}

	mode := updated.Mode()
	var callbackURL string
	switch mode {
	case "loopback":
		q := url.Values{}
		q.Set("code", authCode)
		q.Set("state", updated.ID)
		callbackURL = updated.LoopbackURI + "?" + q.Encode()
	case "oauth_redirect":
		callbackURL = appendOAuthCallbackParams(updated.LoopbackURI, map[string]string{
			"code":  authCode,
			"state": updated.OAuthState,
		})
	}

	scopeSummary := "all role capabilities"
	if len(cleanScopes) > 0 {
		scopeSummary = strings.Join(cleanScopes, ",")
	}
	actorType, actorID, actorName := ActorAuditIdentity(&actor)
	if mode == "oauth_redirect" {
		s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
			Category:   domain.AuditCategoryAuth,
			Action:     domain.AuditActionMCPApproved,
			Result:     domain.AuditResultSuccess,
			ActorType:  actorType,
			ActorID:    actorID,
			ActorName:  actorName,
			TargetType: "mcp_oauth",
			TargetID:   shortID(updated.ID),
			Summary:    fmt.Sprintf("Approved MCP OAuth session for %q (role=%s, ttl=%dd, scopes=%s)", updated.ClientName, role, expiresInDays, scopeSummary),
			MetadataJSON: MarshalAuditMetadata(map[string]any{
				"client_name": updated.ClientName,
				"client_id":   updated.OAuthClientID,
				"mode":        mode,
				"role":        string(role),
				"ttl_days":    expiresInDays,
				"scopes":      cleanScopes,
			}),
		})
	} else {
		s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
			Category:   domain.AuditCategoryAuth,
			Action:     domain.AuditActionCLIApproved,
			Result:     domain.AuditResultSuccess,
			ActorType:  actorType,
			ActorID:    actorID,
			ActorName:  actorName,
			TargetType: "cli_auth",
			TargetID:   shortID(updated.ID),
			Summary:    fmt.Sprintf("Approved CLI session for %q (mode=%s, role=%s, ttl=%dd, scopes=%s)", updated.ClientName, mode, role, expiresInDays, scopeSummary),
			MetadataJSON: MarshalAuditMetadata(map[string]any{
				"client_name": updated.ClientName,
				"mode":        mode,
				"role":        string(role),
				"ttl_days":    expiresInDays,
				"scopes":      cleanScopes,
			}),
		})
	}

	return CLIAuthApproveResult{
		Mode:        mode,
		CallbackURL: callbackURL,
	}, nil
}

// DenyCLIAuthRequest rejects a pending CLI authorization request.
func (s *Service) DenyCLIAuthRequest(ctx context.Context, id string, actor Actor) error {
	_, err := s.DenyCLIAuthRequestWithResult(ctx, id, actor)
	return err
}

// DenyCLIAuthRequestWithResult rejects a pending CLI/MCP authorization request and returns any OAuth error callback URL.
func (s *Service) DenyCLIAuthRequestWithResult(ctx context.Context, id string, actor Actor) (CLIAuthDenyResult, error) {
	if err := requireInteractiveConsentActor(actor); err != nil {
		return CLIAuthDenyResult{}, err
	}
	existing, err := s.store.GetCLIAuthRequestByID(ctx, strings.TrimSpace(id))
	if err != nil {
		return CLIAuthDenyResult{}, err
	}
	if existing == nil {
		return CLIAuthDenyResult{}, fmt.Errorf("%w: cli auth request", domain.ErrNotFound)
	}
	if existing.Status == domain.CLIAuthStatusPending && s.now().After(existing.ExpiresAt) {
		return CLIAuthDenyResult{}, fmt.Errorf("%w: authorization request expired", domain.ErrVersionConflict)
	}
	if err := s.store.DenyCLIAuthRequest(ctx, existing.ID); err != nil {
		return CLIAuthDenyResult{}, err
	}
	actorType, actorID, actorName := ActorAuditIdentity(&actor)
	if existing.Mode() == "oauth_redirect" {
		s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
			Category:     domain.AuditCategoryAuth,
			Action:       domain.AuditActionMCPDenied,
			Result:       domain.AuditResultDenied,
			ActorType:    actorType,
			ActorID:      actorID,
			ActorName:    actorName,
			TargetType:   "mcp_oauth",
			TargetID:     shortID(existing.ID),
			Summary:      fmt.Sprintf("Denied MCP OAuth authorization request %s for %q", shortID(existing.ID), existing.ClientName),
			MetadataJSON: MarshalAuditMetadata(map[string]any{"client_name": existing.ClientName, "client_id": existing.OAuthClientID}),
		})
	} else {
		s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
			Category:     domain.AuditCategoryAuth,
			Action:       domain.AuditActionCLIDenied,
			Result:       domain.AuditResultDenied,
			ActorType:    actorType,
			ActorID:      actorID,
			ActorName:    actorName,
			TargetType:   "cli_auth",
			TargetID:     shortID(existing.ID),
			Summary:      fmt.Sprintf("Denied CLI authorization request %s for %q", shortID(existing.ID), existing.ClientName),
			MetadataJSON: MarshalAuditMetadata(map[string]any{"client_name": existing.ClientName, "mode": existing.Mode()}),
		})
	}
	var res CLIAuthDenyResult
	if existing.Mode() == "oauth_redirect" && strings.TrimSpace(existing.LoopbackURI) != "" {
		res.CallbackURL = appendOAuthCallbackParams(existing.LoopbackURI, map[string]string{
			"error": "access_denied",
			"state": existing.OAuthState,
		})
	}
	return res, nil
}

// ExchangeCLIAuthCode exchanges a one-time loopback authorization code and PKCE verifier for a CLI dual-token session.
func (s *Service) ExchangeCLIAuthCode(ctx context.Context, code, codeVerifier, userAgent, ip string) (TokenPair, error) {
	code = strings.TrimSpace(code)
	codeVerifier = strings.TrimSpace(codeVerifier)
	if code == "" || codeVerifier == "" {
		return TokenPair{}, domain.ErrUnauthorized
	}
	req, err := s.store.GetCLIAuthRequestByAuthCodeHash(ctx, hashSecret(code))
	if err != nil {
		return TokenPair{}, err
	}
	if req == nil || req.Mode() != "loopback" || req.Status != domain.CLIAuthStatusApproved {
		return TokenPair{}, domain.ErrUnauthorized
	}
	now := s.now()
	if req.AuthCodeExpiresAt.IsZero() || now.After(req.AuthCodeExpiresAt) {
		return TokenPair{}, domain.ErrUnauthorized
	}
	if !VerifyPKCES256(codeVerifier, req.CodeChallenge) {
		return TokenPair{}, domain.ErrUnauthorized
	}
	consumed, err := s.store.ConsumeCLIAuthRequest(ctx, req.ID)
	if err != nil {
		return TokenPair{}, domain.ErrUnauthorized
	}
	return s.issueCLISessionFromRequest(ctx, consumed, userAgent, ip)
}

// PollCLIAuth checks the status of a device-mode authorization request and issues tokens once approved.
func (s *Service) PollCLIAuth(ctx context.Context, deviceCode, codeVerifier, userAgent, ip string) (CLIAuthPollResult, error) {
	deviceCode = strings.TrimSpace(deviceCode)
	codeVerifier = strings.TrimSpace(codeVerifier)
	if deviceCode == "" || codeVerifier == "" {
		return CLIAuthPollResult{}, domain.ErrUnauthorized
	}
	req, err := s.store.GetCLIAuthRequestByDeviceHash(ctx, hashSecret(deviceCode))
	if err != nil {
		return CLIAuthPollResult{}, err
	}
	if req == nil || req.Mode() != "device" {
		return CLIAuthPollResult{}, domain.ErrUnauthorized
	}
	if !VerifyPKCES256(codeVerifier, req.CodeChallenge) {
		return CLIAuthPollResult{}, domain.ErrUnauthorized
	}

	now := s.now()
	switch req.Status {
	case domain.CLIAuthStatusDenied:
		return CLIAuthPollResult{Status: "access_denied"}, nil
	case domain.CLIAuthStatusExpired, domain.CLIAuthStatusConsumed:
		return CLIAuthPollResult{Status: "expired_token"}, nil
	case domain.CLIAuthStatusPending:
		if now.After(req.ExpiresAt) {
			return CLIAuthPollResult{Status: "expired_token"}, nil
		}
		return CLIAuthPollResult{
			Status:          "authorization_pending",
			PollIntervalSec: CLIAuthPollIntervalSec,
		}, nil
	case domain.CLIAuthStatusApproved:
		deadline := req.ExpiresAt
		if !req.AuthCodeExpiresAt.IsZero() && req.AuthCodeExpiresAt.After(deadline) {
			deadline = req.AuthCodeExpiresAt
		}
		if now.After(deadline) {
			return CLIAuthPollResult{Status: "expired_token"}, nil
		}
		consumed, cErr := s.store.ConsumeCLIAuthRequest(ctx, req.ID)
		if cErr != nil {
			return CLIAuthPollResult{Status: "expired_token"}, nil //nolint:nilerr // OAuth device poll reports already-consumed/expired request via status payload
		}
		pair, issErr := s.issueCLISessionFromRequest(ctx, consumed, userAgent, ip)
		if issErr != nil {
			return CLIAuthPollResult{}, issErr
		}
		return CLIAuthPollResult{
			Status: "approved",
			Token:  &pair,
		}, nil
	default:
		return CLIAuthPollResult{Status: "expired_token"}, nil
	}
}

// RefreshCLI rotates a CLI refresh token atomically, strictly rejecting non-CLI (web) refresh tokens.
func (s *Service) RefreshCLI(ctx context.Context, rawRefreshToken, userAgent, ip string) (TokenPair, error) {
	rawRefreshToken = strings.TrimSpace(rawRefreshToken)
	if rawRefreshToken == "" {
		return TokenPair{}, domain.ErrUnauthorized
	}
	oldHash := hashSecret(rawRefreshToken)

	// Enforce strict web-vs-CLI session isolation BEFORE mutating/rotating the row.
	existing, err := s.store.FindAuthSessionByTokenHash(ctx, oldHash)
	if err != nil {
		return TokenPair{}, err
	}
	if existing == nil || existing.SessionKind != "cli" {
		return TokenPair{}, domain.ErrUnauthorized
	}

	newRaw, err := randomTokenString(32)
	if err != nil {
		return TokenPair{}, err
	}
	newHash := hashSecret(newRaw)
	now := s.now()
	// Preserve the approved refresh expiry bound (never extend beyond the granted lifetime).
	newExp := existing.ExpiresAt
	if newExp.IsZero() {
		newExp = now.Add(time.Duration(s.cliRefreshTokenDays()) * 24 * time.Hour)
	}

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
				Summary:      fmt.Sprintf("Revoked CLI session family %s after refresh token replay from %s", shortID(reusedFamilyID), ip),
				MetadataJSON: MarshalAuditMetadata(map[string]any{"session_kind": "cli", "family_prefix": shortID(reusedFamilyID)}),
			})
		}
		return TokenPair{}, err
	}
	if rotated.SessionKind != "cli" {
		_ = s.store.RevokeAuthSessionFamily(ctx, rotated.FamilyID)
		return TokenPair{}, domain.ErrUnauthorized
	}

	user, err := s.store.GetUserByID(ctx, rotated.UserID)
	if err != nil || user == nil || user.Disabled {
		_ = s.store.RevokeAuthSessionFamily(ctx, rotated.FamilyID)
		return TokenPair{}, domain.ErrUnauthorized
	}

	effRole := resolveEffectiveSessionRole(*user, rotated.RoleCap)
	accessTTL := s.accessTokenTTL()
	accessJWT, err := IssueAccessToken(s.jwtSecret, user.ID, user.Username, string(effRole), rotated.FamilyID, now, accessTTL)
	if err != nil {
		return TokenPair{}, err
	}
	return TokenPair{
		AccessToken:      accessJWT,
		ExpiresInSec:     int(accessTTL.Seconds()),
		RefreshToken:     newRaw,
		RefreshExpiresAt: rotated.ExpiresAt,
		Actor:            actorFromUserWithCap(*user, "jwt", rotated.FamilyID, "cli", rotated.RoleCap, rotated.Scopes),
	}, nil
}

func (s *Service) issueCLISessionFromRequest(ctx context.Context, req domain.CLIAuthRequest, userAgent, ip string) (TokenPair, error) {
	user, err := s.store.GetUserByID(ctx, req.ApprovedUserID)
	if err != nil {
		return TokenPair{}, err
	}
	if user == nil || user.Disabled {
		return TokenPair{}, domain.ErrUnauthorized
	}

	now := s.now()
	days := req.ApprovedExpiresDays
	if days < MinCLIRefreshDays {
		days = s.cliRefreshTokenDays()
	} else if days > MaxCLIRefreshDays {
		days = MaxCLIRefreshDays
	}
	refreshExp := now.Add(time.Duration(days) * 24 * time.Hour)
	familyID := uuid.NewString()
	rawRefresh, err := randomTokenString(32)
	if err != nil {
		return TokenPair{}, err
	}

	ua := truncateUA(userAgent)
	if ua == "" {
		ua = truncateUA(req.ClientName)
	}
	if ip == "" {
		ip = req.RequestedIP
	}

	if _, err := s.store.CreateAuthSession(ctx, domain.AuthSession{
		FamilyID:    familyID,
		UserID:      user.ID,
		TokenHash:   hashSecret(rawRefresh),
		ExpiresAt:   refreshExp,
		UserAgent:   ua,
		IP:          ip,
		CreatedAt:   now,
		SessionKind: "cli",
		ClientName:  req.ClientName,
		RoleCap:     req.ApprovedRole,
		Scopes:      req.ApprovedScopes,
	}); err != nil {
		return TokenPair{}, err
	}

	effRole := resolveEffectiveSessionRole(*user, req.ApprovedRole)
	accessTTL := s.accessTokenTTL()
	accessJWT, err := IssueAccessToken(s.jwtSecret, user.ID, user.Username, string(effRole), familyID, now, accessTTL)
	if err != nil {
		return TokenPair{}, err
	}

	s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
		Category:   domain.AuditCategoryAuth,
		Action:     domain.AuditActionCLIExchanged,
		Result:     domain.AuditResultSuccess,
		ActorType:  domain.AuditActorCLI,
		ActorID:    strconv.FormatInt(user.ID, 10),
		ActorName:  user.Username,
		TargetType: "session",
		TargetID:   shortID(familyID),
		IPAddress:  ip,
		Summary:    fmt.Sprintf("Issued CLI session %s for %q (mode=%s, role=%s, ip=%s)", shortID(familyID), req.ClientName, req.Mode(), effRole, ip),
		MetadataJSON: MarshalAuditMetadata(map[string]any{
			"client_name": req.ClientName,
			"mode":        req.Mode(),
			"role":        string(effRole),
			"ttl_days":    days,
		}),
	})

	return TokenPair{
		AccessToken:      accessJWT,
		ExpiresInSec:     int(accessTTL.Seconds()),
		RefreshToken:     rawRefresh,
		RefreshExpiresAt: refreshExp,
		Actor:            actorFromUserWithCap(*user, "jwt", familyID, "cli", req.ApprovedRole, req.ApprovedScopes),
	}, nil
}

func resolveEffectiveSessionRole(u domain.User, roleCap string) Role {
	effRole := Role(u.Role)
	if !IsValidRole(u.Role) {
		effRole = RoleViewer
	}
	if roleCap != "" && IsValidRole(roleCap) {
		effRole = minRole(Role(roleCap), effRole)
	}
	return effRole
}

func actorFromUserWithCap(u domain.User, authMethod, familyID, sessionKind, roleCap string, scopes []string) Actor {
	effRole := resolveEffectiveSessionRole(u, roleCap)
	caps := ResolveEffectiveCapabilities(effRole, scopes)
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
	}
}
