// Package auth implements authentication, RBAC capabilities, OAuth2/PKCE, passkeys, and session security.
package auth

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/GeWuYou/mergerail/internal/diagnostics"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/requestid"
	"github.com/gin-gonic/gin"
)

type clientIPContextKey struct{}

// WithClientIP attaches a client IP address to a standard context for audit logging.
func WithClientIP(ctx context.Context, ip string) context.Context {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return ctx
	}
	return context.WithValue(ctx, clientIPContextKey{}, ip)
}

// RequestAuditMeta extracts the canonical request ID and client IP from a Gin or standard context.
func RequestAuditMeta(ctx context.Context) (reqID string, ip string) {
	if ctx == nil {
		return "", ""
	}
	if gc, ok := ctx.(*gin.Context); ok && gc != nil {
		reqID = requestid.FromContext(gc)
		ip = strings.TrimSpace(gc.ClientIP())
		if reqID == "" && gc.Request != nil {
			reqID = diagnostics.RequestID(gc.Request.Context())
		}
		if ip == "" && gc.Request != nil {
			if v, ok := gc.Request.Context().Value(clientIPContextKey{}).(string); ok {
				ip = strings.TrimSpace(v)
			}
		}
		return reqID, ip
	}
	reqID = diagnostics.RequestID(ctx)
	if v, ok := ctx.Value(clientIPContextKey{}).(string); ok {
		ip = strings.TrimSpace(v)
	}
	return reqID, ip
}

// ActorAuditIdentity maps an authenticated Actor to structured security audit actor fields.
func ActorAuditIdentity(actor *Actor) (domain.SecurityAuditActorType, string, string) {
	if actor == nil {
		return domain.AuditActorSystem, "", ""
	}
	actorID := strings.TrimSpace(actor.UserID)
	switch {
	case actor.AuthMethod == "api_token":
		return domain.AuditActorAPIToken, actorID, actor.Username
	case actor.SessionKind == "cli":
		return domain.AuditActorCLI, actorID, actor.Username
	case actor.SessionKind == "mcp":
		return domain.AuditActorMCP, actorID, actor.Username
	default:
		return domain.AuditActorUser, actorID, actor.Username
	}
}

// MarshalAuditMetadata serializes non-sensitive structured metadata for security audit logs.
func MarshalAuditMetadata(meta map[string]any) string {
	if len(meta) == 0 {
		return "{}"
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		return "{}"
	}
	return string(raw)
}

func (s *Service) recordSecurityAudit(ctx context.Context, entry domain.SecurityAuditLog) {
	if s == nil || s.store == nil {
		return
	}
	reqID, ip := RequestAuditMeta(ctx)
	if entry.RequestID == "" {
		entry.RequestID = reqID
	}
	if entry.IPAddress == "" {
		entry.IPAddress = ip
	}
	if entry.MetadataJSON == "" {
		entry.MetadataJSON = "{}"
	}
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = s.now()
	}
	_ = s.store.AppendSecurityAudit(ctx, entry)
}
