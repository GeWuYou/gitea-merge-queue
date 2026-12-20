package mcphttp

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/mcpserver"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const (
	maxMCPBodyBytes      = 2 << 20 // 2 MiB
	maxOAuthBodyBytes    = 64 << 10
	mcpSessionIdleTTL    = 2 * time.Hour
	mcpSessionMaxEntries = 1024
)

// Handler serves MCP Streamable HTTP (/mcp) and OAuth 2.1 discovery/registration/authorization/token endpoints.
type Handler struct {
	mcpSrv   *mcpserver.Server
	authSvc  *auth.Service
	logger   *slog.Logger
	sessions *sessionStore
	now      func() time.Time
}

// NewHandler constructs an HTTP transport handler for remote MCP and OAuth 2.1.
func NewHandler(srv *mcpserver.Server, authSvc *auth.Service, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &Handler{
		mcpSrv:   srv,
		authSvc:  authSvc,
		logger:   logger,
		sessions: newSessionStore(mcpSessionIdleTTL, mcpSessionMaxEntries),
		now:      func() time.Time { return time.Now().UTC() },
	}
}

// RegisterRoutes attaches OAuth 2.1 discovery, DCR, authorize, token, and Streamable HTTP /mcp routes.
func (h *Handler) RegisterRoutes(engine *gin.Engine) {
	if engine == nil {
		return
	}
	engine.GET("/.well-known/oauth-protected-resource", h.handleProtectedResourceMetadata)
	engine.GET("/.well-known/oauth-protected-resource/mcp", h.handleProtectedResourceMetadata)
	engine.GET("/.well-known/oauth-authorization-server", h.handleAuthorizationServerMetadata)

	engine.POST("/oauth/register", h.handleOAuthRegister)
	engine.GET("/oauth/authorize", h.handleOAuthAuthorize)
	engine.POST("/oauth/token", h.handleOAuthToken)

	engine.POST("/mcp", h.handleMCPPost)
	engine.GET("/mcp", h.handleMCPGet)
	engine.DELETE("/mcp", h.handleMCPDelete)
	engine.OPTIONS("/mcp", h.handleMCPOptions)
}

func (h *Handler) handleProtectedResourceMetadata(c *gin.Context) {
	base := h.authSvc.PublicBaseURL(c.Request)
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{
		"resource":                 h.authSvc.CanonicalMCPResourceURL(c.Request),
		"authorization_servers":    []string{base},
		"bearer_methods_supported": []string{"header"},
		"scopes_supported":         auth.MCPOAuthScopes(),
	})
}

func (h *Handler) handleAuthorizationServerMetadata(c *gin.Context) {
	base := h.authSvc.PublicBaseURL(c.Request)
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{
		"issuer":                                base,
		"authorization_endpoint":                base + "/oauth/authorize",
		"token_endpoint":                        base + "/oauth/token",
		"registration_endpoint":                 base + "/oauth/register",
		"response_types_supported":              []string{"code"},
		"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":      []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"none"},
		"scopes_supported":                      auth.MCPOAuthScopes(),
	})
}

func (h *Handler) handleOAuthRegister(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if ok, retry := h.authSvc.AllowOAuthRegisterRate(c.ClientIP()); !ok {
		c.Header("Retry-After", auth.FormatRetryAfter(retry))
		c.JSON(http.StatusTooManyRequests, auth.OAuthError{
			Code:        "invalid_client_metadata",
			Description: "too many client registration attempts; try again later",
		})
		return
	}

	raw, err := readLimitedBody(c.Request.Body, maxOAuthBodyBytes)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errBodyTooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		c.JSON(status, auth.OAuthError{
			Code:        "invalid_client_metadata",
			Description: err.Error(),
		})
		return
	}

	var req auth.OAuthClientRegistrationRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		c.JSON(http.StatusBadRequest, auth.OAuthError{
			Code:        "invalid_client_metadata",
			Description: "invalid JSON registration payload",
		})
		return
	}

	client, err := h.authSvc.RegisterOAuthClient(c.Request.Context(), req)
	if err != nil {
		if errors.Is(err, domain.ErrInvalidPolicy) {
			c.JSON(http.StatusBadRequest, auth.OAuthError{
				Code:        "invalid_client_metadata",
				Description: err.Error(),
			})
			return
		}
		h.logger.Error("mcp oauth client registration failed", "error", err)
		c.JSON(http.StatusInternalServerError, auth.OAuthError{
			Code:        "server_error",
			Description: "failed to register oauth client",
		})
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"client_id":                  client.ClientID,
		"client_name":                client.ClientName,
		"redirect_uris":              client.RedirectURIs,
		"token_endpoint_auth_method": client.TokenEndpointAuthMethod,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"client_id_issued_at":        client.CreatedAt.Unix(),
	})
}

func (h *Handler) handleOAuthAuthorize(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	params := auth.MCPOAuthAuthorizeParams{
		ClientID:            c.Query("client_id"),
		RedirectURI:         c.Query("redirect_uri"),
		ResponseType:        c.Query("response_type"),
		Scope:               c.Query("scope"),
		State:               c.Query("state"),
		CodeChallenge:       c.Query("code_challenge"),
		CodeChallengeMethod: c.Query("code_challenge_method"),
		Resource:            c.Query("resource"),
		RequestedIP:         c.ClientIP(),
	}

	authorizeURL, oauthErr, validatedRedirectURI, err := h.authSvc.StartMCPOAuthAuthorize(c.Request.Context(), params, c.Request)
	if validatedRedirectURI == "" {
		// Unverified client_id or redirect_uri: NEVER redirect! Render a direct HTTP 400 error response.
		desc := "invalid authorization request"
		code := "invalid_request"
		if oauthErr != nil {
			code = oauthErr.Code
			desc = oauthErr.Description
		} else if err != nil {
			desc = err.Error()
		}
		if strings.Contains(strings.ToLower(c.GetHeader("Accept")), "application/json") {
			c.JSON(http.StatusBadRequest, auth.OAuthError{Code: code, Description: desc})
			return
		}
		c.Data(http.StatusBadRequest, "text/html; charset=utf-8", []byte(renderOAuthErrorHTML(code, desc)))
		return
	}

	if oauthErr != nil {
		c.Redirect(http.StatusFound, auth.AppendOAuthErrorParams(validatedRedirectURI, *oauthErr, params.State))
		return
	}
	if err != nil {
		h.logger.Error("mcp oauth authorize failed", "error", err)
		c.JSON(http.StatusInternalServerError, auth.OAuthError{
			Code:        "server_error",
			Description: "failed to initiate authorization",
		})
		return
	}

	c.Redirect(http.StatusFound, authorizeURL)
}

func (h *Handler) handleOAuthToken(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")

	if ok, retry := h.authSvc.AllowOAuthTokenRate(c.ClientIP()); !ok {
		c.Header("Retry-After", auth.FormatRetryAfter(retry))
		c.JSON(http.StatusTooManyRequests, auth.OAuthError{
			Code:        "temporarily_unavailable",
			Description: "too many token requests; try again later",
		})
		return
	}

	form, err := parseOAuthTokenParams(c.Request)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errBodyTooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		c.JSON(status, auth.OAuthError{
			Code:        "invalid_request",
			Description: err.Error(),
		})
		return
	}

	reqCtx := c.Request.Context()
	ua := c.Request.UserAgent()
	ip := c.ClientIP()

	switch strings.TrimSpace(form.GrantType) {
	case "authorization_code":
		pair, oauthErr, err := h.authSvc.ExchangeMCPOAuthCode(
			reqCtx,
			form.ClientID,
			form.Code,
			form.CodeVerifier,
			form.RedirectURI,
			form.Resource,
			ua,
			ip,
		)
		if oauthErr != nil {
			c.JSON(http.StatusBadRequest, oauthErr)
			return
		}
		if err != nil {
			h.logger.Error("mcp oauth code exchange failed", "error", err)
			c.JSON(http.StatusInternalServerError, auth.OAuthError{Code: "server_error", Description: "token exchange failed"})
			return
		}
		writeOAuthTokenResponse(c, pair)

	case "refresh_token":
		canonical := h.authSvc.CanonicalMCPResourceURL(c.Request)
		if res := strings.TrimSpace(form.Resource); res != "" &&
			auth.NormalizeResourceURI(res) != auth.NormalizeResourceURI(canonical) {
			c.JSON(http.StatusBadRequest, auth.OAuthError{
				Code:        "invalid_target",
				Description: "resource parameter does not match this MCP resource server",
			})
			return
		}
		pair, oauthErr, err := h.authSvc.RefreshMCPOAuthToken(reqCtx, form.RefreshToken, canonical, ua, ip)
		if oauthErr != nil {
			c.JSON(http.StatusBadRequest, oauthErr)
			return
		}
		if err != nil {
			h.logger.Error("mcp oauth token refresh failed", "error", err)
			c.JSON(http.StatusInternalServerError, auth.OAuthError{Code: "server_error", Description: "token refresh failed"})
			return
		}
		writeOAuthTokenResponse(c, pair)

	default:
		c.JSON(http.StatusBadRequest, auth.OAuthError{
			Code:        "unsupported_grant_type",
			Description: "supported grant_type values are authorization_code and refresh_token",
		})
	}
}

func (h *Handler) handleMCPOptions(c *gin.Context) {
	origin := strings.TrimSpace(c.GetHeader("Origin"))
	if origin != "" {
		if !h.authSvc.CheckTrustedOrigin(c.Request) {
			c.JSON(http.StatusForbidden, gin.H{"error": "forbidden", "message": "untrusted Origin header"})
			return
		}
		c.Header("Access-Control-Allow-Origin", origin)
		c.Header("Vary", "Origin")
		c.Header("Access-Control-Allow-Methods", "POST, GET, DELETE, OPTIONS")
		c.Header("Access-Control-Allow-Headers", "Authorization, Content-Type, Accept, MCP-Protocol-Version, Mcp-Session-Id")
		c.Header("Access-Control-Expose-Headers", "Mcp-Session-Id, MCP-Protocol-Version, WWW-Authenticate")
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) handleMCPGet(c *gin.Context) {
	if !h.applyOriginGuard(c) {
		return
	}
	if _, ok := h.authenticateMCP(c); !ok {
		return
	}
	c.Header("Allow", "POST, DELETE, OPTIONS")
	c.JSON(http.StatusMethodNotAllowed, gin.H{
		"error":   "method_not_allowed",
		"message": "GET /mcp SSE streaming is not enabled; send JSON-RPC requests via POST /mcp",
	})
}

func (h *Handler) handleMCPDelete(c *gin.Context) {
	if !h.applyOriginGuard(c) {
		return
	}
	actor, ok := h.authenticateMCP(c)
	if !ok {
		return
	}
	if !validateProtocolVersionHeader(c) {
		return
	}
	sid := strings.TrimSpace(c.GetHeader("Mcp-Session-Id"))
	if sid == "" || !h.sessions.deleteSession(sid, actor, h.now()) {
		c.JSON(http.StatusNotFound, gin.H{"error": "session_not_found", "message": "unknown or expired MCP session"})
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) handleMCPPost(c *gin.Context) {
	if !h.applyOriginGuard(c) {
		return
	}
	actor, ok := h.authenticateMCP(c)
	if !ok {
		return
	}
	if !validateProtocolVersionHeader(c) {
		return
	}

	body, err := readLimitedBody(c.Request.Body, maxMCPBodyBytes)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errBodyTooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		c.JSON(status, gin.H{"error": "invalid_request", "message": err.Error()})
		return
	}

	now := h.now()
	incomingSID := strings.TrimSpace(c.GetHeader("Mcp-Session-Id"))
	methodHint := peekJSONRPCMethod(body)

	var activeSession mcpSession
	hasActiveSession := false
	if incomingSID != "" && methodHint != "initialize" {
		sess, valid := h.sessions.validateAndTouch(incomingSID, actor, now)
		if !valid {
			c.JSON(http.StatusNotFound, gin.H{"error": "session_not_found", "message": "unknown or expired MCP session"})
			return
		}
		activeSession = sess
		hasActiveSession = true
	}

	// Unwrap *gin.Context to immutable http.Request.Context and attach the verified Actor.
	reqCtx := auth.WithActor(c.Request.Context(), actor)
	respJSON, isNotification, method, negotiatedVersion, parseErr := h.mcpSrv.HandleMessage(reqCtx, body)

	c.Header("Cache-Control", "no-store")
	if parseErr {
		c.Data(http.StatusBadRequest, "application/json; charset=utf-8", respJSON)
		return
	}

	if method == "initialize" {
		newSID := h.sessions.createSession(actor, negotiatedVersion, now)
		c.Header("Mcp-Session-Id", newSID)
		if negotiatedVersion != "" {
			c.Header("MCP-Protocol-Version", negotiatedVersion)
		}
	} else if hasActiveSession {
		c.Header("Mcp-Session-Id", activeSession.id)
		if activeSession.protocolVersion != "" {
			c.Header("MCP-Protocol-Version", activeSession.protocolVersion)
		}
	}

	if isNotification {
		c.Status(http.StatusAccepted)
		return
	}

	if prefersSSE(c.GetHeader("Accept")) {
		c.Header("Content-Type", "text/event-stream; charset=utf-8")
		c.Status(http.StatusOK)
		_, _ = c.Writer.Write([]byte("event: message\ndata: "))
		_, _ = c.Writer.Write(respJSON)
		_, _ = c.Writer.Write([]byte("\n\n"))
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", respJSON)
}

func (h *Handler) applyOriginGuard(c *gin.Context) bool {
	origin := strings.TrimSpace(c.GetHeader("Origin"))
	if origin == "" {
		return true
	}
	if !h.authSvc.CheckTrustedOrigin(c.Request) {
		c.JSON(http.StatusForbidden, gin.H{"error": "forbidden", "message": "untrusted Origin header"})
		return false
	}
	c.Header("Access-Control-Allow-Origin", origin)
	c.Header("Vary", "Origin")
	c.Header("Access-Control-Expose-Headers", "Mcp-Session-Id, MCP-Protocol-Version, WWW-Authenticate")
	return true
}

func (h *Handler) authenticateMCP(c *gin.Context) (*auth.Actor, bool) {
	canonical := h.authSvc.CanonicalMCPResourceURL(c.Request)
	actor, err := h.authSvc.AuthenticateMCPRequest(c, canonical)
	if err != nil {
		metaURL := h.authSvc.PublicBaseURL(c.Request) + "/.well-known/oauth-protected-resource/mcp"
		c.Header("WWW-Authenticate", fmt.Sprintf(`Bearer resource_metadata="%s"`, metaURL))
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "message": "authentication required"})
		return nil, false
	}
	return actor, true
}

func validateProtocolVersionHeader(c *gin.Context) bool {
	pv := strings.TrimSpace(c.GetHeader("MCP-Protocol-Version"))
	if pv == "" {
		return true
	}
	if !mcpserver.IsSupportedProtocolVersion(pv) {
		c.JSON(http.StatusBadRequest, gin.H{
			"error":   "invalid_protocol_version",
			"message": fmt.Sprintf("unsupported MCP-Protocol-Version %q", pv),
		})
		return false
	}
	return true
}

func writeOAuthTokenResponse(c *gin.Context, pair auth.TokenPair) {
	c.JSON(http.StatusOK, gin.H{
		"access_token":  pair.AccessToken,
		"token_type":    "Bearer",
		"expires_in":    pair.ExpiresInSec,
		"refresh_token": pair.RefreshToken,
		"scope":         strings.Join(auth.CapabilityStrings(pair.Actor.Capabilities), " "),
	})
}

type oauthTokenParams struct {
	GrantType    string `json:"grant_type"`
	ClientID     string `json:"client_id"`
	Code         string `json:"code"`
	CodeVerifier string `json:"code_verifier"`
	RedirectURI  string `json:"redirect_uri"`
	RefreshToken string `json:"refresh_token"`
	Resource     string `json:"resource"`
}

func parseOAuthTokenParams(r *http.Request) (oauthTokenParams, error) {
	raw, err := readLimitedBody(r.Body, maxOAuthBodyBytes)
	if err != nil {
		return oauthTokenParams{}, err
	}
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if strings.HasPrefix(ct, "application/json") {
		var p oauthTokenParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return oauthTokenParams{}, errors.New("invalid JSON token request body")
		}
		return p, nil
	}
	// Default: RFC 6749 application/x-www-form-urlencoded.
	vals, err := url.ParseQuery(string(raw))
	if err != nil {
		return oauthTokenParams{}, errors.New("invalid form-encoded token request body")
	}
	return oauthTokenParams{
		GrantType:    vals.Get("grant_type"),
		ClientID:     vals.Get("client_id"),
		Code:         vals.Get("code"),
		CodeVerifier: vals.Get("code_verifier"),
		RedirectURI:  vals.Get("redirect_uri"),
		RefreshToken: vals.Get("refresh_token"),
		Resource:     vals.Get("resource"),
	}, nil
}

var errBodyTooLarge = errors.New("request body exceeds maximum allowed size")

func readLimitedBody(body io.ReadCloser, maxBytes int64) ([]byte, error) {
	if body == nil {
		return nil, nil
	}
	raw, err := io.ReadAll(io.LimitReader(body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maxBytes {
		return nil, errBodyTooLarge
	}
	return raw, nil
}

func peekJSONRPCMethod(raw []byte) string {
	var envelope struct {
		Method string `json:"method"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return ""
	}
	return envelope.Method
}

func prefersSSE(accept string) bool {
	if strings.TrimSpace(accept) == "" {
		return false
	}
	hasSSE := false
	hasJSON := false
	hasWildcard := false
	for _, part := range strings.Split(accept, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		media := part
		params := ""
		if idx := strings.Index(part, ";"); idx >= 0 {
			media = strings.TrimSpace(part[:idx])
			params = strings.ToLower(part[idx+1:])
		}
		if strings.Contains(params, "q=0") && !strings.Contains(params, "q=0.") {
			continue
		}
		switch strings.ToLower(media) {
		case "text/event-stream":
			hasSSE = true
		case "application/json":
			hasJSON = true
		case "*/*", "application/*":
			hasWildcard = true
		}
	}
	return hasSSE && !hasJSON && !hasWildcard
}

func renderOAuthErrorHTML(code, description string) string {
	return fmt.Sprintf(
		`<!doctype html><html lang="en"><head><meta charset="utf-8"><title>OAuth Error</title></head><body><h1>Authorization Error (%s)</h1><p>%s</p></body></html>`,
		html.EscapeString(code),
		html.EscapeString(description),
	)
}

type mcpSession struct {
	id              string
	userID          int64
	familyID        string
	protocolVersion string
	lastSeen        time.Time
}

type sessionStore struct {
	mu       sync.Mutex
	ttl      time.Duration
	maxItems int
	items    map[string]mcpSession
}

func newSessionStore(ttl time.Duration, maxItems int) *sessionStore {
	return &sessionStore{
		ttl:      ttl,
		maxItems: maxItems,
		items:    make(map[string]mcpSession),
	}
}

func (s *sessionStore) createSession(actor *auth.Actor, protoVer string, now time.Time) string {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.pruneLocked(now)
	if len(s.items) >= s.maxItems {
		var oldestID string
		var oldestTime time.Time
		for id, sess := range s.items {
			if oldestID == "" || sess.lastSeen.Before(oldestTime) {
				oldestID = id
				oldestTime = sess.lastSeen
			}
		}
		if oldestID != "" {
			delete(s.items, oldestID)
		}
	}

	id := uuid.NewString()
	s.items[id] = mcpSession{
		id:              id,
		userID:          actor.UserID,
		familyID:        actor.SessionFamilyID,
		protocolVersion: protoVer,
		lastSeen:        now,
	}
	return id
}

func (s *sessionStore) validateAndTouch(id string, actor *auth.Actor, now time.Time) (mcpSession, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, ok := s.items[id]
	if !ok {
		return mcpSession{}, false
	}
	if now.Sub(sess.lastSeen) > s.ttl {
		delete(s.items, id)
		return mcpSession{}, false
	}
	if sess.userID != actor.UserID || sess.familyID != actor.SessionFamilyID {
		return mcpSession{}, false
	}
	sess.lastSeen = now
	s.items[id] = sess
	return sess, true
}

func (s *sessionStore) deleteSession(id string, actor *auth.Actor, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, ok := s.items[id]
	if !ok {
		return false
	}
	if now.Sub(sess.lastSeen) > s.ttl {
		delete(s.items, id)
		return false
	}
	if sess.userID != actor.UserID || sess.familyID != actor.SessionFamilyID {
		return false
	}
	delete(s.items, id)
	return true
}

func (s *sessionStore) pruneLocked(now time.Time) {
	for id, sess := range s.items {
		if now.Sub(sess.lastSeen) > s.ttl {
			delete(s.items, id)
		}
	}
}
