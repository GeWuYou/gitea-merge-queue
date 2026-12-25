package auth

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/GeWuYou/mergerail/internal/businessid"
	"github.com/GeWuYou/mergerail/internal/domain"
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
	u.Host = normalizeResourceHost(u.Scheme, u.Host)
	if u.Path != "/" {
		u.Path = strings.TrimRight(u.Path, "/")
	}
	return u.String()
}

func normalizeResourceHost(scheme, rawHost string) string {
	host, port, err := net.SplitHostPort(rawHost)
	if err != nil {
		return strings.ToLower(rawHost)
	}
	host = strings.ToLower(host)
	isDefaultPort := (scheme == "http" && port == "80") || (scheme == "https" && port == "443")
	if !isDefaultPort {
		return net.JoinHostPort(host, port)
	}
	if strings.Contains(host, ":") {
		return "[" + host + "]"
	}
	return host
}

// AllowOAuthRegisterRate checks per-IP and global sliding-window rate limits for RFC 7591 client registration.
func (s *Service) AllowOAuthRegisterRate(ip string) (bool, int) {
	now := s.now()
	if ok, retry := s.oauthRegisterLimiter.Allow(ip, now); !ok {
		return false, retry
	}
	if ok, retry := s.oauthRegisterGlobalLimiter.Allow("global", now); !ok {
		return false, retry
	}
	return true, 0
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
		Category:      domain.AuditCategoryAuth,
		Action:        domain.AuditActionMCPClientRegistered,
		Result:        domain.AuditResultSuccess,
		ActorType:     domain.AuditActorMCP,
		TargetType:    "oauth_client",
		TargetID:      created.ClientID,
		Summary:       fmt.Sprintf("Registered MCP OAuth client %q (%s)", created.ClientName, created.ClientID),
		SummaryKey:    "audit_summary.mcp_client_registered",
		SummaryParams: map[string]string{"client": created.ClientName, "client_id": created.ClientID},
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

	reqID, err := businessid.New()
	if err != nil {
		return "", nil, validatedRedirectURI, err
	}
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
