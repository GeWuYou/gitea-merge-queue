package router

import (
	"errors"
	"net/http"
	"strings"

	"github.com/GeWuYou/gitea-merge-queue/internal/api/generated"
	"github.com/GeWuYou/gitea-merge-queue/internal/domain"
	"github.com/GeWuYou/gitea-merge-queue/internal/handler"
	"github.com/GeWuYou/gitea-merge-queue/internal/httpresponse"
	"github.com/GeWuYou/gitea-merge-queue/internal/requestid"
	"github.com/GeWuYou/gitea-merge-queue/internal/webhook"
	"github.com/gin-gonic/gin"
)

// Options configures router middleware, metrics endpoint, and optional embedded SPA hosting.
type Options struct {
	WebEnabled     bool
	WebHandler     http.Handler
	MetricsEnabled bool
	MetricsHandler gin.HandlerFunc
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
	engine.Use(
		requestid.Middleware(),
		errorWriter.RequestLog(),
		errorWriter.Recovery(),
	)

	// Raw-body Gitea webhook receiver (outside OpenAPI JSON binding so HMAC sees exact bytes).
	if webhookHandler != nil {
		engine.POST("/webhook", webhookHandler.Handle)
	}

	// Optional Prometheus / OpenMetrics text endpoint (protected by admin token when auth is enabled).
	if opts.MetricsEnabled && opts.MetricsHandler != nil {
		engine.GET("/metrics", func(c *gin.Context) {
			if !apiServer.RequestAuthenticated(c) {
				errorWriter.WriteError(c, http.StatusUnauthorized, "unauthorized", "admin authentication required")
				return
			}
			opts.MetricsHandler(c)
		})
	}

	// Admin auth middleware protects /api/v1/* except health/ready/auth endpoints.
	engine.Use(adminAuthMiddleware(apiServer, errorWriter))

	strict := generated.NewStrictHandlerWithOptions(
		apiServer,
		nil,
		generated.StrictGinServerOptions{
			RequestErrorHandlerFunc: func(c *gin.Context, err error) {
				errorWriter.WriteError(c, http.StatusBadRequest, "bad_request", err.Error())
			},
			HandlerErrorFunc: func(c *gin.Context, err error) {
				switch {
				case errors.Is(err, domain.ErrInvalidPolicy):
					errorWriter.WriteError(c, http.StatusBadRequest, "invalid_policy", err.Error())
				case errors.Is(err, domain.ErrNotFound):
					errorWriter.WriteError(c, http.StatusNotFound, "not_found", err.Error())
				case errors.Is(err, domain.ErrVersionConflict):
					errorWriter.WriteError(c, http.StatusConflict, "version_conflict", err.Error())
				case errors.Is(err, domain.ErrAlreadyQueued):
					errorWriter.WriteError(c, http.StatusConflict, "already_queued", err.Error())
				case errors.Is(err, domain.ErrPRNotOpen):
					errorWriter.WriteError(c, http.StatusConflict, "pr_not_open", err.Error())
				case errors.Is(err, domain.ErrUnauthorized):
					errorWriter.WriteError(c, http.StatusUnauthorized, "unauthorized", err.Error())
				default:
					errorWriter.InternalError(c, err)
				}
			},
			ResponseErrorHandlerFunc: func(c *gin.Context, err error) {
				errorWriter.InternalError(c, err)
			},
		},
	)
	generated.RegisterHandlers(engine, strict)

	engine.NoRoute(func(c *gin.Context) {
		p := c.Request.URL.Path
		if strings.HasPrefix(p, "/api/") || p == "/webhook" || p == "/metrics" {
			errorWriter.WriteError(c, http.StatusNotFound, "not_found", "route not found")
			return
		}
		if opts.WebEnabled && opts.WebHandler != nil {
			opts.WebHandler.ServeHTTP(c.Writer, c.Request)
			return
		}
		errorWriter.WriteError(c, http.StatusNotFound, "not_found", "not found")
	})

	return engine
}

func adminAuthMiddleware(apiServer *handler.Server, errorWriter *httpresponse.Writer) gin.HandlerFunc {
	return func(c *gin.Context) {
		p := c.Request.URL.Path
		if !strings.HasPrefix(p, "/api/v1/") {
			c.Next()
			return
		}
		switch p {
		case "/api/v1/health", "/api/v1/ready", "/api/v1/auth/login", "/api/v1/auth/logout", "/api/v1/auth/me":
			c.Next()
			return
		}
		if !apiServer.RequestAuthenticated(c) {
			errorWriter.WriteError(c, http.StatusUnauthorized, "unauthorized", "admin authentication required")
			return
		}
		c.Next()
	}
}
