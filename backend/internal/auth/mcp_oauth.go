package auth

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/google/uuid"
)

const (
	mcpOAuthClientIDPrefix = "mr_mcp_"
	mcpOAuthMaxRedirectURI = 8
	mcpOAuthMaxClientsKeep = 500
	mcpOAuthPruneAge       = 90 * 24 * time.Hour
)

// OAuthError represents an RFC 6749 / OAuth 2.1 structured error payload.
type OAuthError struct {
	Code        string `json:"error"`
	Description string `json:"error_description,omitempty"`
}

func (e *OAuthError) Error() string {
	if e == nil {
		return ""
	}
	if e.Description != "" {
		return e.Code + ": " + e.Description
	}
	return e.Code
}

// OAuthClientRegistrationRequest captures RFC 7591 dynamic client registration input.
type OAuthClientRegistrationRequest struct {
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method,omitempty"`
	GrantTypes              []string `json:"grant_types,omitempty"`
	ResponseTypes           []string `json:"response_types,omitempty"`
}

// MCPOAuthAuthorizeParams captures GET /oauth/authorize query parameters.
type MCPOAuthAuthorizeParams struct {
	ClientID            string
	RedirectURI         string
	ResponseType        string
	Scope               string
	State               string
	CodeChallenge       string
	CodeChallengeMethod string
	Resource            string
	RequestedIP         string
}

// MCPOAuthScopes returns the supported OAuth 2.1 scopes advertised for remote MCP access.
func MCPOAuthScopes() []string {
	return []string{
		string(CapDashboardRead),
		string(CapQueuesRead),
		string(CapQueuesOperate),
		string(CapReposRead),
		string(CapReposWrite),
		string(CapPoliciesRead),
		string(CapPoliciesWrite),
		string(CapEventsRead),
	}
}

// PublicBaseURL returns the canonical external base URL without trailing slash.
func (s *Service) PublicBaseURL(r *http.Request) string {
	if s != nil && strings.TrimSpace(s.opts.PublicURL) != "" {
		return strings.TrimRight(strings.TrimSpace(s.opts.PublicURL), "/")
	}
	if r != nil && strings.TrimSpace(r.Host) != "" {
		scheme := "http"
		if IsRequestHTTPS(r) {
			scheme = "https"
		}
		return strings.TrimRight(scheme+"://"+strings.TrimSpace(r.Host), "/")
	}
	return ""
}

// CanonicalMCPResourceURL returns the canonical RFC 8707 resource URI for this server's /mcp endpoint.
func (s *Service) CanonicalMCPResourceURL(r *http.Request) string {
	base := s.PublicBaseURL(r)
	if base == "" {
		return "/mcp"
	}
	return base + "/mcp"
}

// NormalizeResourceURI normalizes an RFC 8707 resource indicator for comparison:
// lowercases scheme and host, removes default :80/:443 ports, and trims trailing '/' on non-root paths.
func NormalizeResourceURI(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if host, port, splitErr := net.SplitHostPort(u.Host); splitErr == nil {
		host = strings.ToLower(host)
		if (u.Scheme == "http" && port == "80") || (u.Scheme == "https" && port == "443") {
			if strings.Contains(host, ":") {
				u.Host = "[" + host + "]"
			} else {
				u.Host = host
			}
		} else {
			u.Host = net.JoinHostPort(host, port)
		}
	} else {
		u.Host = strings.ToLower(u.Host)
	}
	if u.Path != "/" {
		u.Path = strings.TrimRight(u.Path, "/")
	}
	return u.String()
}

// ValidateOAuthRedirectURI validates an OAuth 2.1 redirect_uri for remote MCP clients.
// Permits RFC 8252 loopback HTTP (127.0.0.1, localhost, [::1] with explicit port),
// HTTPS with non-empty host, or allowlisted IDE/agent custom schemes.
func ValidateOAuthRedirectURI(raw string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("%w: redirect_uri must not be empty", domain.ErrInvalidPolicy)
	}
	if strings.ContainsAny(raw, " \t\r\n") {
		return "", fmt.Errorf("%w: redirect_uri must not contain whitespace", domain.ErrInvalidPolicy)
	}
	if strings.Contains(raw, "#") {
		return "", fmt.Errorf("%w: redirect_uri must not contain a fragment", domain.ErrInvalidPolicy)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("%w: malformed redirect_uri", domain.ErrInvalidPolicy)
	}
	if u.User != nil || u.Fragment != "" {
		return "", fmt.Errorf("%w: redirect_uri must not contain userinfo or fragment", domain.ErrInvalidPolicy)
	}

	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "http":
		if u.Opaque != "" {
			return "", fmt.Errorf("%w: invalid http redirect_uri", domain.ErrInvalidPolicy)
		}
		host, portStr, splitErr := net.SplitHostPort(u.Host)
		if splitErr != nil {
			return "", fmt.Errorf("%w: loopback http redirect_uri must include an explicit port", domain.ErrInvalidPolicy)
		}
		hostLower := strings.ToLower(host)
		if hostLower != "127.0.0.1" && hostLower != "localhost" && hostLower != "::1" {
			return "", fmt.Errorf("%w: http redirect_uri is only allowed for loopback hosts (127.0.0.1, localhost, ::1)", domain.ErrInvalidPolicy)
		}
		port, pErr := strconv.Atoi(portStr)
		if pErr != nil || strconv.Itoa(port) != portStr || port < 1 || port > 65535 {
			return "", fmt.Errorf("%w: loopback redirect_uri port must be 1..65535", domain.ErrInvalidPolicy)
		}
		return raw, nil

	case "https":
		if u.Opaque != "" {
			return "", fmt.Errorf("%w: invalid https redirect_uri", domain.ErrInvalidPolicy)
		}
		hostname := u.Hostname()
		if hostname == "" {
			return "", fmt.Errorf("%w: https redirect_uri must include a non-empty host", domain.ErrInvalidPolicy)
		}
		if portStr := u.Port(); portStr != "" {
			port, pErr := strconv.Atoi(portStr)
			if pErr != nil || strconv.Itoa(port) != portStr || port < 1 || port > 65535 {
				return "", fmt.Errorf("%w: https redirect_uri port must be 1..65535", domain.ErrInvalidPolicy)
			}
		}
		return raw, nil

	case "cursor", "vscode", "vscode-insiders", "windsurf", "antigravity", "claude":
		if u.Host == "" && strings.TrimLeft(u.Path, "/") == "" && strings.TrimSpace(u.Opaque) == "" {
			return "", fmt.Errorf("%w: custom-scheme redirect_uri must include a host or path", domain.ErrInvalidPolicy)
		}
		return raw, nil

	default:
		return "", fmt.Errorf("%w: unsupported redirect_uri scheme %q", domain.ErrInvalidPolicy, u.Scheme)
	}
}

// AllowOAuthRegisterRate checks per-IP sliding-window rate limit for RFC 7591 client registration.
func (s *Service) AllowOAuthRegisterRate(ip string) (bool, int) {
	return s.oauthRegisterLimiter.Allow(ip, s.now())
}

// AllowOAuthTokenRate checks per-IP sliding-window rate limit for OAuth 2.1 token exchange/refresh.
func (s *Service) AllowOAuthTokenRate(ip string) (bool, int) {
	return s.oauthTokenLimiter.Allow(ip, s.now())
}

// RegisterOAuthClient validates and persists an RFC 7591 public PKCE client for remote MCP access.
func (s *Service) RegisterOAuthClient(ctx context.Context, req OAuthClientRegistrationRequest) (domain.OAuthClient, error) {
	if len(req.RedirectURIs) < 1 || len(req.RedirectURIs) > mcpOAuthMaxRedirectURI {
		return domain.OAuthClient{}, fmt.Errorf("%w: redirect_uris must contain 1..%d entries", domain.ErrInvalidPolicy, mcpOAuthMaxRedirectURI)
	}
	seen := make(map[string]bool, len(req.RedirectURIs))
	validatedURIs := make([]string, 0, len(req.RedirectURIs))
	for _, rawURI := range req.RedirectURIs {
		validated, err := ValidateOAuthRedirectURI(rawURI)
		if err != nil {
			return domain.OAuthClient{}, err
		}
		if !seen[validated] {
			seen[validated] = true
			validatedURIs = append(validatedURIs, validated)
		}
	}

	authMethod := strings.TrimSpace(req.TokenEndpointAuthMethod)
	if authMethod == "" {
		authMethod = "none"
	}
	if authMethod != "none" {
		return domain.OAuthClient{}, fmt.Errorf("%w: only public PKCE clients (token_endpoint_auth_method=none) are supported", domain.ErrInvalidPolicy)
	}

	clientName := truncateRunes(strings.TrimSpace(req.ClientName), 80)
	if clientName == "" {
		clientName = "MCP Client"
	}

	randID, err := randomTokenString(18) // 18 bytes -> exact 24 base64url chars
	if err != nil {
		return domain.OAuthClient{}, err
	}
	now := s.now()
	created, err := s.store.CreateOAuthClient(ctx, domain.OAuthClient{
		ClientID:                mcpOAuthClientIDPrefix + randID,
		ClientName:              clientName,
		RedirectURIs:            validatedURIs,
		TokenEndpointAuthMethod: authMethod,
		CreatedAt:               now,
		LastUsedAt:              now,
	})
	if err != nil {
		return domain.OAuthClient{}, err
	}
	_ = s.store.PruneOAuthClients(ctx, now.Add(-mcpOAuthPruneAge), mcpOAuthMaxClientsKeep)
	s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
		Category:   domain.AuditCategoryAuth,
		Action:     domain.AuditActionMCPClientRegistered,
		Result:     domain.AuditResultSuccess,
		ActorType:  domain.AuditActorMCP,
		TargetType: "oauth_client",
		TargetID:   created.ClientID,
		Summary:    fmt.Sprintf("Registered MCP OAuth client %q (%s)", created.ClientName, created.ClientID),
		MetadataJSON: MarshalAuditMetadata(map[string]any{
			"client_name":        created.ClientName,
			"redirect_uri_count": len(created.RedirectURIs),
		}),
	})
	return created, nil
}

// StartMCPOAuthAuthorize validates an OAuth 2.1 authorization request and creates a pending browser consent row.
// When client_id or redirect_uri is invalid/unregistered, validatedRedirectURI is returned empty so callers
// render an HTTP 400 error page and NEVER redirect to an unverified URI.
func (s *Service) StartMCPOAuthAuthorize(
	ctx context.Context,
	params MCPOAuthAuthorizeParams,
	r *http.Request,
) (authorizePageURL string, oauthErr *OAuthError, validatedRedirectURI string, err error) {
	clientID := strings.TrimSpace(params.ClientID)
	if clientID == "" {
		return "", &OAuthError{Code: "invalid_request", Description: "client_id is required"}, "", domain.ErrInvalidPolicy
	}
	client, err := s.store.GetOAuthClientByID(ctx, clientID)
	if err != nil {
		return "", nil, "", err
	}
	if client == nil {
		return "", &OAuthError{Code: "invalid_client", Description: "unknown or unregistered client_id"}, "", domain.ErrInvalidPolicy
	}

	redirectURI := params.RedirectURI
	if redirectURI == "" {
		return "", &OAuthError{Code: "invalid_request", Description: "redirect_uri is required"}, "", domain.ErrInvalidPolicy
	}
	matchedRedirect := false
	for _, allowed := range client.RedirectURIs {
		if allowed == redirectURI {
			matchedRedirect = true
			break
		}
	}
	if !matchedRedirect {
		return "", &OAuthError{Code: "invalid_request", Description: "redirect_uri does not match registered client redirect_uris"}, "", domain.ErrInvalidPolicy
	}
	if _, vErr := ValidateOAuthRedirectURI(redirectURI); vErr != nil {
		return "", &OAuthError{Code: "invalid_request", Description: vErr.Error()}, "", domain.ErrInvalidPolicy
	}
	validatedRedirectURI = redirectURI

	// From this point on, redirect_uri is verified; validation failures return OAuthError with validatedRedirectURI.
	if strings.TrimSpace(params.ResponseType) != "code" {
		return "", &OAuthError{Code: "unsupported_response_type", Description: "only response_type=code is supported"}, validatedRedirectURI, nil
	}
	if strings.TrimSpace(params.CodeChallengeMethod) != "S256" {
		return "", &OAuthError{Code: "invalid_request", Description: "code_challenge_method must be S256"}, validatedRedirectURI, nil
	}
	challenge := strings.TrimSpace(params.CodeChallenge)
	if !isValidPKCEChallenge(challenge) {
		return "", &OAuthError{Code: "invalid_request", Description: "invalid PKCE S256 code_challenge"}, validatedRedirectURI, nil
	}

	canonicalResource := s.CanonicalMCPResourceURL(r)
	requestedResource := strings.TrimSpace(params.Resource)
	if requestedResource != "" {
		if NormalizeResourceURI(requestedResource) != NormalizeResourceURI(canonicalResource) {
			return "", &OAuthError{Code: "invalid_target", Description: "resource parameter does not match this MCP resource server"}, validatedRedirectURI, nil
		}
	}

	reqID := uuid.NewString()
	deviceCode, err := randomTokenString(32)
	if err != nil {
		return "", nil, validatedRedirectURI, err
	}
	userCode, err := GenerateUserCode()
	if err != nil {
		return "", nil, validatedRedirectURI, err
	}
	now := s.now()
	created, err := s.store.CreateCLIAuthRequest(ctx, domain.CLIAuthRequest{
		ID:              reqID,
		UserCode:        userCode,
		DeviceCodeHash:  hashSecret(deviceCode),
		CodeChallenge:   challenge,
		LoopbackURI:     validatedRedirectURI,
		FlowKind:        "mcp_oauth",
		OAuthClientID:   client.ClientID,
		OAuthState:      params.State,
		OAuthResource:   canonicalResource,
		ClientName:      client.ClientName,
		RequestedIP:     strings.TrimSpace(params.RequestedIP),
		RequestedPreset: derivePresetFromOAuthScope(params.Scope),
		Status:          domain.CLIAuthStatusPending,
		ExpiresAt:       now.Add(CLIAuthRequestTTL),
		CreatedAt:       now,
	})
	if err != nil {
		return "", nil, validatedRedirectURI, err
	}
	_ = s.store.TouchOAuthClient(ctx, client.ClientID, now)
	return s.cliAuthorizeURL(r, created.ID), nil, validatedRedirectURI, nil
}

// ExchangeMCPOAuthCode exchanges a one-time OAuth 2.1 authorization code + PKCE verifier
// for an audience-bound MCP Access JWT and rotating opaque Refresh Token.
func (s *Service) ExchangeMCPOAuthCode(
	ctx context.Context,
	clientID, code, codeVerifier, redirectURI, resource, userAgent, ip string,
) (TokenPair, *OAuthError, error) {
	clientID = strings.TrimSpace(clientID)
	code = strings.TrimSpace(code)
	codeVerifier = strings.TrimSpace(codeVerifier)
	redirectURI = strings.TrimSpace(redirectURI)
	resource = strings.TrimSpace(resource)
	if clientID == "" || code == "" || codeVerifier == "" || redirectURI == "" {
		return TokenPair{}, &OAuthError{
			Code:        "invalid_request",
			Description: "client_id, code, code_verifier, and redirect_uri are required",
		}, nil
	}

	req, err := s.store.GetCLIAuthRequestByAuthCodeHash(ctx, hashSecret(code))
	if err != nil {
		return TokenPair{}, nil, err
	}
	if req == nil || req.Mode() != "oauth_redirect" || req.Status != domain.CLIAuthStatusApproved {
		return TokenPair{}, &OAuthError{Code: "invalid_grant", Description: "invalid, expired, or already-used authorization code"}, nil
	}
	now := s.now()
	if req.AuthCodeExpiresAt.IsZero() || now.After(req.AuthCodeExpiresAt) {
		return TokenPair{}, &OAuthError{Code: "invalid_grant", Description: "authorization code expired"}, nil
	}
	if req.OAuthClientID != clientID || req.LoopbackURI != redirectURI {
		return TokenPair{}, &OAuthError{Code: "invalid_grant", Description: "client_id or redirect_uri mismatch"}, nil
	}
	if resource != "" && NormalizeResourceURI(resource) != NormalizeResourceURI(req.OAuthResource) {
		return TokenPair{}, &OAuthError{Code: "invalid_target", Description: "resource parameter does not match authorized resource"}, nil
	}
	if !VerifyPKCES256(codeVerifier, req.CodeChallenge) {
		return TokenPair{}, &OAuthError{Code: "invalid_grant", Description: "invalid PKCE code_verifier"}, nil
	}

	consumed, err := s.store.ConsumeCLIAuthRequest(ctx, req.ID)
	if err != nil {
		return TokenPair{}, &OAuthError{Code: "invalid_grant", Description: "authorization code already consumed"}, nil
	}

	user, err := s.store.GetUserByID(ctx, consumed.ApprovedUserID)
	if err != nil {
		return TokenPair{}, nil, err
	}
	if user == nil || user.Disabled {
		return TokenPair{}, &OAuthError{Code: "invalid_grant", Description: "user account disabled or unavailable"}, nil
	}

	days := consumed.ApprovedExpiresDays
	if days < MinCLIRefreshDays {
		days = s.cliRefreshTokenDays()
	} else if days > MaxCLIRefreshDays {
		days = MaxCLIRefreshDays
	}
	refreshExp := now.Add(time.Duration(days) * 24 * time.Hour)
	familyID := uuid.NewString()
	rawRefresh, err := randomTokenString(32)
	if err != nil {
		return TokenPair{}, nil, err
	}

	ua := truncateUA(userAgent)
	if ua == "" {
		ua = truncateUA(consumed.ClientName)
	}
	if ip == "" {
		ip = consumed.RequestedIP
	}

	if _, err := s.store.CreateAuthSession(ctx, domain.AuthSession{
		FamilyID:    familyID,
		UserID:      user.ID,
		TokenHash:   hashSecret(rawRefresh),
		ExpiresAt:   refreshExp,
		UserAgent:   ua,
		IP:          ip,
		CreatedAt:   now,
		SessionKind: "mcp",
		ClientName:  consumed.ClientName,
		RoleCap:     consumed.ApprovedRole,
		Scopes:      consumed.ApprovedScopes,
	}); err != nil {
		return TokenPair{}, nil, err
	}

	effRole := resolveEffectiveSessionRole(*user, consumed.ApprovedRole)
	accessTTL := s.accessTokenTTL()
	accessJWT, err := IssueAccessTokenWithAudience(
		s.jwtSecret, user.ID, user.Username, string(effRole), familyID, consumed.OAuthResource, now, accessTTL,
	)
	if err != nil {
		return TokenPair{}, nil, err
	}

	_ = s.store.TouchOAuthClient(ctx, consumed.OAuthClientID, now)
	s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
		Category:   domain.AuditCategoryAuth,
		Action:     domain.AuditActionMCPExchanged,
		Result:     domain.AuditResultSuccess,
		ActorType:  domain.AuditActorMCP,
		ActorID:    strconv.FormatInt(user.ID, 10),
		ActorName:  user.Username,
		TargetType: "session",
		TargetID:   shortID(familyID),
		IPAddress:  ip,
		Summary:    fmt.Sprintf("Issued MCP OAuth session %s for %q (role=%s, resource=%s, ip=%s)", shortID(familyID), consumed.ClientName, effRole, consumed.OAuthResource, ip),
		MetadataJSON: MarshalAuditMetadata(map[string]any{
			"client_name": consumed.ClientName,
			"client_id":   consumed.OAuthClientID,
			"role":        string(effRole),
			"resource":    consumed.OAuthResource,
		}),
	})

	return TokenPair{
		AccessToken:      accessJWT,
		ExpiresInSec:     int(accessTTL.Seconds()),
		RefreshToken:     rawRefresh,
		RefreshExpiresAt: refreshExp,
		Actor:            actorFromUserWithCap(*user, "jwt", familyID, "mcp", consumed.ApprovedRole, consumed.ApprovedScopes),
	}, nil, nil
}

// RefreshMCPOAuthToken rotates an MCP OAuth 2.1 refresh token atomically and issues a fresh audience-bound Access JWT.
// Strictly rejects web and CLI refresh tokens without consuming them.
func (s *Service) RefreshMCPOAuthToken(
	ctx context.Context,
	refreshToken, resource, userAgent, ip string,
) (TokenPair, *OAuthError, error) {
	refreshToken = strings.TrimSpace(refreshToken)
	resource = strings.TrimSpace(resource)
	if refreshToken == "" {
		return TokenPair{}, &OAuthError{Code: "invalid_request", Description: "refresh_token is required"}, nil
	}
	if NormalizeResourceURI(resource) == "" {
		return TokenPair{}, &OAuthError{Code: "invalid_target", Description: "valid resource URI is required"}, nil
	}

	oldHash := hashSecret(refreshToken)
	// Strictly isolate MCP sessions BEFORE mutating/rotating the row.
	existing, err := s.store.FindAuthSessionByTokenHash(ctx, oldHash)
	if err != nil {
		return TokenPair{}, nil, err
	}
	if existing == nil || existing.SessionKind != "mcp" {
		return TokenPair{}, &OAuthError{Code: "invalid_grant", Description: "invalid, expired, or revoked refresh_token"}, nil
	}

	newRaw, err := randomTokenString(32)
	if err != nil {
		return TokenPair{}, nil, err
	}
	newHash := hashSecret(newRaw)
	now := s.now()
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
				Summary:      fmt.Sprintf("Revoked MCP session family %s after refresh token replay from %s", shortID(reusedFamilyID), ip),
				MetadataJSON: MarshalAuditMetadata(map[string]any{"session_kind": "mcp", "family_prefix": shortID(reusedFamilyID)}),
			})
			return TokenPair{}, &OAuthError{Code: "invalid_grant", Description: "refresh token reuse detected; session family revoked"}, nil
		}
		if errors.Is(err, domain.ErrUnauthorized) {
			return TokenPair{}, &OAuthError{Code: "invalid_grant", Description: "invalid, expired, or revoked refresh_token"}, nil
		}
		return TokenPair{}, nil, err
	}
	if rotated.SessionKind != "mcp" {
		_ = s.store.RevokeAuthSessionFamily(ctx, rotated.FamilyID)
		return TokenPair{}, &OAuthError{Code: "invalid_grant", Description: "invalid session kind"}, nil
	}

	user, err := s.store.GetUserByID(ctx, rotated.UserID)
	if err != nil || user == nil || user.Disabled {
		_ = s.store.RevokeAuthSessionFamily(ctx, rotated.FamilyID)
		return TokenPair{}, &OAuthError{Code: "invalid_grant", Description: "user account disabled or unavailable"}, nil
	}

	effRole := resolveEffectiveSessionRole(*user, rotated.RoleCap)
	accessTTL := s.accessTokenTTL()
	accessJWT, err := IssueAccessTokenWithAudience(
		s.jwtSecret, user.ID, user.Username, string(effRole), rotated.FamilyID, resource, now, accessTTL,
	)
	if err != nil {
		return TokenPair{}, nil, err
	}

	return TokenPair{
		AccessToken:      accessJWT,
		ExpiresInSec:     int(accessTTL.Seconds()),
		RefreshToken:     newRaw,
		RefreshExpiresAt: rotated.ExpiresAt,
		Actor:            actorFromUserWithCap(*user, "jwt", rotated.FamilyID, "mcp", rotated.RoleCap, rotated.Scopes),
	}, nil, nil
}

// AppendOAuthErrorParams appends OAuth error query parameters to a validated redirect_uri, preserving existing query parameters.
func AppendOAuthErrorParams(redirectURI string, oauthErr OAuthError, state string) string {
	params := map[string]string{
		"error": oauthErr.Code,
	}
	if oauthErr.Description != "" {
		params["error_description"] = oauthErr.Description
	}
	if state != "" {
		params["state"] = state
	}
	return appendOAuthCallbackParams(redirectURI, params)
}

func appendOAuthCallbackParams(baseURI string, params map[string]string) string {
	u, err := url.Parse(baseURI)
	if err != nil {
		return baseURI
	}
	q := u.Query()
	for k, v := range params {
		if v == "" {
			continue
		}
		q.Set(k, v)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func derivePresetFromOAuthScope(scope string) string {
	hasWrite := false
	for _, tok := range strings.Fields(scope) {
		switch tok {
		case string(CapPoliciesWrite):
			return "tuner"
		case string(CapQueuesOperate), string(CapReposWrite):
			hasWrite = true
		}
	}
	if hasWrite {
		return "operator"
	}
	return "analyst"
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	var b strings.Builder
	count := 0
	for _, r := range s {
		if count >= maxRunes {
			break
		}
		b.WriteRune(r)
		count++
	}
	return strings.TrimSpace(b.String())
}
