// Package mcphttp serves remote MCP Streamable HTTP (/mcp) and OAuth 2.1 endpoints.
package mcphttp

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/mcpserver"
	"github.com/gin-gonic/gin"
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
	actor, ok := h.authorizeMCPPost(c)
	if !ok {
		return
	}
	body, ok := readMCPBody(c)
	if !ok {
		return
	}

	now := h.now()
	activeSession, hasActiveSession, ok := h.resolveExistingSession(c, actor, body, now)
	if !ok {
		return
	}

	// Long-running wait tools (e.g. mq_wait_pr up to 300s) can exceed http.Server.WriteTimeout (60s).
	if isLongRunningMCPToolCall(body) {
		rc := http.NewResponseController(c.Writer)
		_ = rc.SetWriteDeadline(time.Now().Add(330 * time.Second))
	}

	// Unwrap *gin.Context to immutable http.Request.Context and attach the verified Actor.
	reqCtx := auth.WithActor(c.Request.Context(), actor)
	respJSON, isNotification, method, negotiatedVersion, parseErr := h.mcpSrv.HandleMessage(reqCtx, body)

	c.Header("Cache-Control", "no-store")
	if parseErr {
		c.Data(http.StatusBadRequest, "application/json; charset=utf-8", respJSON)
		return
	}
	if !h.applyMCPSessionHeaders(c, actor, method, negotiatedVersion, activeSession, hasActiveSession, now) {
		return
	}
	writeMCPPostResponse(c, respJSON, isNotification)
}

func (h *Handler) authorizeMCPPost(c *gin.Context) (*auth.Actor, bool) {
	if !h.applyOriginGuard(c) {
		return nil, false
	}
	actor, ok := h.authenticateMCP(c)
	if !ok {
		return nil, false
	}
	if !validateProtocolVersionHeader(c) {
		return nil, false
	}
	return actor, true
}

func readMCPBody(c *gin.Context) ([]byte, bool) {
	body, err := readLimitedBody(c.Request.Body, maxMCPBodyBytes)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errBodyTooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		c.JSON(status, gin.H{"error": "invalid_request", "message": err.Error()})
		return nil, false
	}
	return body, true
}

func (h *Handler) resolveExistingSession(c *gin.Context, actor *auth.Actor, body []byte, now time.Time) (mcpSession, bool, bool) {
	incomingSID := strings.TrimSpace(c.GetHeader("Mcp-Session-Id"))
	if incomingSID == "" || peekJSONRPCMethod(body) == "initialize" {
		return mcpSession{}, false, true
	}
	sess, valid := h.sessions.validateAndTouch(incomingSID, actor, now)
	if !valid {
		c.JSON(http.StatusNotFound, gin.H{"error": "session_not_found", "message": "unknown or expired MCP session"})
		return mcpSession{}, false, false
	}
	return sess, true, true
}

func (h *Handler) applyMCPSessionHeaders(
	c *gin.Context,
	actor *auth.Actor,
	method, negotiatedVersion string,
	activeSession mcpSession,
	hasActiveSession bool,
	now time.Time,
) bool {
	if method == "initialize" {
		newSID, sErr := h.sessions.createSession(actor, negotiatedVersion, now)
		if sErr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"code": "internal_error", "message": "failed to initialize MCP session"})
			return false
		}
		c.Header("Mcp-Session-Id", newSID)
		if negotiatedVersion != "" {
			c.Header("MCP-Protocol-Version", negotiatedVersion)
		}
		return true
	}
	if hasActiveSession {
		c.Header("Mcp-Session-Id", activeSession.id)
		if activeSession.protocolVersion != "" {
			c.Header("MCP-Protocol-Version", activeSession.protocolVersion)
		}
	}
	return true
}

func writeMCPPostResponse(c *gin.Context, respJSON []byte, isNotification bool) {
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

func isLongRunningMCPToolCall(raw []byte) bool {
	var envelope struct {
		Method string `json:"method"`
		Params struct {
			Name string `json:"name"`
		} `json:"params"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return false
	}
	return envelope.Method == "tools/call" && envelope.Params.Name == "mq_wait_pr"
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
