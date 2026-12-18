package requestid

import (
	"strings"

	"github.com/GeWuYou/gitea-merge-queue/internal/diagnostics"
	"github.com/gin-gonic/gin"
)

const (
	HeaderName = "X-Request-Id"
	ContextKey = "request_id"
)

// Middleware attaches a canonical lowercase UUIDv7 request ID to each request.
func Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := strings.TrimSpace(c.GetHeader(HeaderName))
		if id == "" || len(id) > 64 {
			id = diagnostics.NewID()
		}
		c.Set(ContextKey, id)
		c.Request = c.Request.WithContext(diagnostics.WithRequestID(c.Request.Context(), id))
		c.Header(HeaderName, id)
		c.Next()
	}
}

// FromContext extracts the request ID from a Gin context.
func FromContext(c *gin.Context) string {
	if c == nil {
		return ""
	}
	if v, ok := c.Get(ContextKey); ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return diagnostics.RequestID(c.Request.Context())
}
