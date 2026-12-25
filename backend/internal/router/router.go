// Package router wires MergeRail HTTP routes, authentication middleware, and error handlers.
package router

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/diagnostics"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/handler"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
	"github.com/GeWuYou/mergerail/internal/requestid"
	"github.com/GeWuYou/mergerail/internal/webhook"
	"github.com/gin-gonic/gin"
)

// Options configures router middleware, metrics endpoint, remote MCP handler, and optional embedded SPA hosting.
type Options struct {
	WebEnabled     bool
	WebHandler     http.Handler
	MetricsEnabled bool
	MetricsHandler gin.HandlerFunc
	MCPHandler     interface{ RegisterRoutes(*gin.Engine) }
	TrustedProxies []string
}

// New builds the Gin HTTP engine following Aruhaia's explicit middleware & strict-handler chain.
func New(
	apiServer *handler.Server,
	webhookHandler *webhook.Handler,
	errorWriter *httpresponse.Writer,
	opts Options,
) *gin.Engine {
	engine := gin.New()
	engine.ContextWithFallback = true
	if err := engine.SetTrustedProxies(opts.TrustedProxies); err != nil {
		_ = engine.SetTrustedProxies(nil)
	}
	engine.Use(
		requestid.MiddlewareWithErrorHandler(func(c *gin.Context, err error) {
			diagnostics.Log(c.Request.Context(), "request_id_generate", err)
			errorWriter.WriteError(c, http.StatusInternalServerError, "internal_error", "internal server error")
		}),
		securityHeadersMiddleware(),
		errorWriter.RequestLog(),
		errorWriter.Recovery(),
	)

	// Raw-body Gitea webhook receiver (outside OpenAPI JSON binding so HMAC sees exact bytes).
	if webhookHandler != nil {
		engine.POST("/webhook", func(c *gin.Context) {
			httpresponse.SetOperation(c, "HandleWebhook")
			webhookHandler.Handle(c)
		})
	}

	// Optional Prometheus / OpenMetrics text endpoint (requires metrics.read capability when auth is enabled).
	if opts.MetricsEnabled && opts.MetricsHandler != nil {
		engine.GET("/metrics", metricsEndpointHandler(apiServer, errorWriter, opts.MetricsHandler))
	}

	// Browser redirect OAuth2 endpoints for Forge Authorization Code + PKCE flow (Gitea / Forgejo).
	if authSvc := apiServer.AuthService(); authSvc != nil {
		engine.GET("/api/v1/auth/oauth/forge/start", authSvc.StartForgeOAuth)
		engine.GET("/api/v1/auth/oauth/forge/callback", authSvc.HandleForgeCallback)
	}

	// Streamable HTTP /mcp + OAuth 2.1 Discovery & Authorization Server endpoints (own auth & origin checks).
	if opts.MCPHandler != nil {
		opts.MCPHandler.RegisterRoutes(engine)
	}

	// Auth middleware protects /api/v1/* except health/ready/auth lifecycle endpoints.
	engine.Use(adminAuthMiddleware(apiServer, errorWriter))

	// Authenticated Server-Sent Events invalidation stream (outside oapi-codegen JSON wrappers).
	streamHandler := apiServer.HandleStream(errorWriter)
	engine.GET("/api/v1/stream", func(c *gin.Context) {
		httpresponse.SetOperation(c, "StreamEvents")
		streamHandler(c)
	})

	strict := generated.NewStrictHandlerWithOptions(
		apiServer,
		[]generated.StrictMiddlewareFunc{operationDiagnosticMiddleware},
		strictServerOptions(errorWriter),
	)
	generated.RegisterHandlers(engine, strict)

	engine.NoRoute(noRouteHandler(errorWriter, opts))

	return engine
}

const defaultContentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: https: http:; font-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; object-src 'none'; base-uri 'self'"

func securityHeadersMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.Writer.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Content-Security-Policy", defaultContentSecurityPolicy)
		if auth.IsRequestHTTPS(c.Request) {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		c.Next()
	}
}

func metricsEndpointHandler(apiServer *handler.Server, errorWriter *httpresponse.Writer, next gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		httpresponse.SetOperation(c, "GetMetrics")
		actor, err := apiServer.AuthenticateGin(c)
		if err != nil {
			c.Header("WWW-Authenticate", "Bearer")
			errorWriter.WriteError(c, http.StatusUnauthorized, "unauthorized", "authentication required")
			return
		}
		if err := auth.Authorize(actor, auth.CapMetricsRead); err != nil {
			errorWriter.WriteError(c, http.StatusForbidden, "forbidden", "metrics.read capability required")
			return
		}
		next(c)
	}
}

func strictServerOptions(errorWriter *httpresponse.Writer) generated.StrictGinServerOptions {
	return generated.StrictGinServerOptions{
		RequestErrorHandlerFunc: func(c *gin.Context, err error) {
			httpresponse.RecordRejection(c, "bad_request", err)
			details := requestErrorDetails(err)
			errorWriter.WriteErrorWithDetails(c, http.StatusBadRequest, "bad_request", "invalid request parameters or body", httpresponse.MessageKeyForCode("bad_request"), details)
		},
		HandlerErrorFunc: func(c *gin.Context, err error) {
			writeDomainError(c, errorWriter, err)
		},
		ResponseErrorHandlerFunc: func(c *gin.Context, err error) {
			if c.Writer.Written() {
				httpresponse.RecordResponseWriteFailure(c, err)
				c.Abort()
				return
			}
			errorWriter.InternalError(c, err)
		},
	}
}

func writeDomainError(c *gin.Context, errorWriter *httpresponse.Writer, err error) {
	switch {
	case errors.Is(err, domain.ErrInvalidPolicy):
		httpresponse.RecordRejection(c, "invalid_policy", err)
		errorWriter.WriteError(c, http.StatusBadRequest, "invalid_policy", "invalid policy or request configuration")
	case errors.Is(err, domain.ErrNotFound):
		httpresponse.RecordRejection(c, "not_found", err)
		errorWriter.WriteError(c, http.StatusNotFound, "not_found", "requested resource was not found")
	case errors.Is(err, domain.ErrRoleNotFound):
		httpresponse.RecordRejection(c, "role_not_found", err)
		errorWriter.WriteError(c, http.StatusNotFound, "role_not_found", "requested role was not found")
	case errors.Is(err, domain.ErrUserNotFound):
		httpresponse.RecordRejection(c, "user_not_found", err)
		errorWriter.WriteError(c, http.StatusNotFound, "user_not_found", "requested user was not found")
	case errors.Is(err, domain.ErrVersionConflict):
		httpresponse.RecordRejection(c, "version_conflict", err)
		errorWriter.WriteError(c, http.StatusConflict, "version_conflict", "resource was modified concurrently; refresh and retry")
	case errors.Is(err, domain.ErrAlreadyQueued):
		httpresponse.RecordRejection(c, "already_queued", err)
		errorWriter.WriteError(c, http.StatusConflict, "already_queued", "pull request is already in the merge queue")
	case errors.Is(err, domain.ErrPRNotOpen):
		httpresponse.RecordRejection(c, "pr_not_open", err)
		errorWriter.WriteError(c, http.StatusConflict, "pr_not_open", "pull request is not open")
	case errors.Is(err, domain.ErrRoleInUse):
		httpresponse.RecordRejection(c, "role_in_use", err)
		errorWriter.WriteError(c, http.StatusConflict, "role_in_use", "role is still assigned to one or more users")
	case errors.Is(err, domain.ErrRoleAlreadyExists):
		httpresponse.RecordRejection(c, "role_already_exists", err)
		errorWriter.WriteError(c, http.StatusConflict, "role_already_exists", "a role with this slug already exists")
	case errors.Is(err, domain.ErrUserAlreadyExists):
		httpresponse.RecordRejection(c, "user_already_exists", err)
		errorWriter.WriteError(c, http.StatusConflict, "user_already_exists", "a user with this username already exists")
	case errors.Is(err, domain.ErrSelfDelete):
		httpresponse.RecordRejection(c, "self_delete_forbidden", err)
		errorWriter.WriteError(c, http.StatusConflict, "self_delete_forbidden", "cannot delete your own account")
	case errors.Is(err, domain.ErrAdminLockout):
		httpresponse.RecordRejection(c, "admin_lockout", err)
		errorWriter.WriteError(c, http.StatusConflict, "admin_lockout", "built-in admin role must retain users.manage capability")
	case errors.Is(err, domain.ErrUnauthorized):
		httpresponse.RecordRejection(c, "unauthorized", err)
		c.Header("WWW-Authenticate", "Bearer")
		errorWriter.WriteError(c, http.StatusUnauthorized, "unauthorized", "authentication required")
	case errors.Is(err, domain.ErrSystemRoleProtected):
		httpresponse.RecordRejection(c, "system_role_protected", err)
		errorWriter.WriteError(c, http.StatusForbidden, "system_role_protected", "system role cannot be deleted or have its slug changed")
	case errors.Is(err, domain.ErrForbidden):
		httpresponse.RecordRejection(c, "forbidden", err)
		errorWriter.WriteError(c, http.StatusForbidden, "forbidden", "insufficient permissions for this operation")
	case errors.Is(err, domain.ErrLastAdmin):
		httpresponse.RecordRejection(c, "last_admin", err)
		errorWriter.WriteError(c, http.StatusConflict, "last_admin", "cannot disable, demote, or delete the last active administrator")
	default:
		errorWriter.InternalError(c, err)
	}
}

func noRouteHandler(errorWriter *httpresponse.Writer, opts Options) gin.HandlerFunc {
	return func(c *gin.Context) {
		p := c.Request.URL.Path
		if strings.HasPrefix(p, "/api/") || p == "/webhook" || p == "/metrics" ||
			p == "/mcp" || strings.HasPrefix(p, "/mcp/") ||
			strings.HasPrefix(p, "/oauth/") || strings.HasPrefix(p, "/.well-known/") {
			errorWriter.WriteError(c, http.StatusNotFound, "not_found", "route not found")
			return
		}
		if opts.WebEnabled && opts.WebHandler != nil {
			opts.WebHandler.ServeHTTP(c.Writer, c.Request)
			return
		}
		errorWriter.WriteError(c, http.StatusNotFound, "not_found", "not found")
	}
}

func operationDiagnosticMiddleware(next generated.StrictHandlerFunc, operationID string) generated.StrictHandlerFunc {
	return func(c *gin.Context, request any) (any, error) {
		httpresponse.SetOperation(c, operationID)
		response, err := next(c, request)
		httpresponse.RecordResponseCode(c, response)
		return response, err
	}
}

func requestErrorDetails(err error) []httpresponse.ErrorDetail {
	if err == nil {
		return nil
	}
	location := "body"
	path := ""
	code := "invalid_parameter"
	var typeErr *json.UnmarshalTypeError
	var syntaxErr *json.SyntaxError
	switch {
	case errors.As(err, &typeErr):
		path = typeErr.Field
		code = "invalid_type"
	case errors.As(err, &syntaxErr):
		code = "invalid_json"
	}
	return []httpresponse.ErrorDetail{{
		Location:   location,
		Path:       path,
		Code:       code,
		Message:    "invalid request parameters or body",
		MessageKey: httpresponse.MessageKeyForCode("bad_request"),
	}}
}

func adminAuthMiddleware(apiServer *handler.Server, errorWriter *httpresponse.Writer) gin.HandlerFunc {
	return func(c *gin.Context) {
		p := c.Request.URL.Path
		if !strings.HasPrefix(p, "/api/v1/") {
			c.Next()
			return
		}
		switch p {
		case "/api/v1/health", "/api/v1/ready",
			"/api/v1/auth/login", "/api/v1/auth/refresh", "/api/v1/auth/logout", "/api/v1/auth/me",
			"/api/v1/auth/oauth/forge/start", "/api/v1/auth/oauth/forge/callback",
			"/api/v1/auth/passkeys/login/begin", "/api/v1/auth/passkeys/login/finish",
			"/api/v1/auth/cli/start", "/api/v1/auth/cli/exchange",
			"/api/v1/auth/cli/poll", "/api/v1/auth/cli/refresh":
			c.Next()
			return
		}
		actor, err := apiServer.AuthenticateGin(c)
		if err != nil {
			c.Header("WWW-Authenticate", "Bearer")
			errorWriter.WriteError(c, http.StatusUnauthorized, "unauthorized", "authentication required")
			return
		}
		auth.SetGinActor(c, actor)
		c.Next()
	}
}
