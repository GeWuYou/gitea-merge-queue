// Package requestid adapts the shared diagnostic identifier to HTTP requests.
package requestid

import (
	"context"
	"net/http"

	"github.com/GeWuYou/mergerail/internal/diagnosticid"
	"github.com/gin-gonic/gin"
)

const (
	// HeaderName is the public correlation header generated for every HTTP request.
	HeaderName = "X-Request-ID"
	// ContextKey is the Gin context key holding the server-generated request ID.
	ContextKey = "request_id"
)

// Middleware generates a fresh canonical lowercase UUIDv7 for every request.
// Inbound X-Request-ID / X-Request-Id headers are always ignored to enforce the trust boundary.
func Middleware() gin.HandlerFunc {
	return middleware(diagnosticid.New, defaultFailureHandler)
}

// MiddlewareWithErrorHandler lets HTTP assembly supply its canonical safe failure response
// when UUIDv7 generation fails, without coupling requestid to response envelopes.
func MiddlewareWithErrorHandler(failure func(*gin.Context, error)) gin.HandlerFunc {
	if failure == nil {
		failure = defaultFailureHandler
	}
	return middleware(diagnosticid.New, failure)
}

func defaultFailureHandler(c *gin.Context, _ error) {
	c.AbortWithStatusJSON(http.StatusInternalServerError, map[string]string{
		"code":    "internal_error",
		"message": "internal server error",
	})
}

func middleware(generate func() (string, error), failure func(*gin.Context, error)) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := generate()
		if err != nil {
			failure(c, err)
			c.Abort()
			return
		}
		c.Set(ContextKey, id)
		c.Request = c.Request.WithContext(diagnosticid.WithContext(c.Request.Context(), id))
		c.Header(HeaderName, id)
		c.Next()
	}
}

// FromContext extracts the server-generated request ID from a Gin or standard context.
func FromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	c, ok := ctx.(*gin.Context)
	if !ok {
		return diagnosticid.FromContext(ctx)
	}
	return fromGinContext(c)
}

func fromGinContext(c *gin.Context) string {
	if c == nil {
		return ""
	}
	if v, ok := c.Get(ContextKey); ok {
		if s, ok := v.(string); ok && s != "" {
			return s
		}
	}
	if c.Request == nil {
		return ""
	}
	return diagnosticid.FromContext(c.Request.Context())
}
