package railclient

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
)

// SecurityAuditQuery describes query parameters for GET /api/v1/audit-logs.
type SecurityAuditQuery struct {
	Category string
	Action   string
	Result   string
	Actor    string
	Query    string
	Since    string
	Until    string
	Cursor   string
	Limit    int
	Offset   int
}

// ListEvents lists queue audit events filtered by optional repository, kind, PR, and pagination cursor.
func (c *Client) ListEvents(ctx context.Context, repo, kind string, pr, limit, offset int, cursor string) (generated.AuditEventListResponse, error) {
	q := url.Values{}
	if strings.TrimSpace(repo) != "" {
		q.Set("repo", strings.TrimSpace(repo))
	}
	if strings.TrimSpace(kind) != "" {
		q.Set("kind", strings.TrimSpace(kind))
	}
	if pr > 0 {
		q.Set("pr", strconv.Itoa(pr))
	}
	if strings.TrimSpace(cursor) != "" {
		q.Set("cursor", strings.TrimSpace(cursor))
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if offset > 0 {
		q.Set("offset", strconv.Itoa(offset))
	}
	var out generated.AuditEventListResponse
	err := c.doJSON(ctx, http.MethodGet, withQuery("/api/v1/events", q), nil, &out)
	return out, err
}

// ListSecurityAuditLogs queries security audit logs with optional filters and pagination cursor.
func (c *Client) ListSecurityAuditLogs(ctx context.Context, query SecurityAuditQuery) (generated.SecurityAuditListResponse, error) {
	q := url.Values{}
	if v := strings.TrimSpace(query.Category); v != "" {
		q.Set("category", v)
	}
	if v := strings.TrimSpace(query.Action); v != "" {
		q.Set("action", v)
	}
	if v := strings.TrimSpace(query.Result); v != "" {
		q.Set("result", v)
	}
	if v := strings.TrimSpace(query.Actor); v != "" {
		q.Set("actor", v)
	}
	if v := strings.TrimSpace(query.Query); v != "" {
		q.Set("q", v)
	}
	if v := strings.TrimSpace(query.Since); v != "" {
		q.Set("since", v)
	}
	if v := strings.TrimSpace(query.Until); v != "" {
		q.Set("until", v)
	}
	if v := strings.TrimSpace(query.Cursor); v != "" {
		q.Set("cursor", v)
	}
	if query.Limit > 0 {
		q.Set("limit", strconv.Itoa(query.Limit))
	}
	if query.Offset > 0 {
		q.Set("offset", strconv.Itoa(query.Offset))
	}
	var out generated.SecurityAuditListResponse
	err := c.doJSON(ctx, http.MethodGet, withQuery("/api/v1/audit-logs", q), nil, &out)
	return out, err
}

// ListUsers returns all registered MergeRail users.
func (c *Client) ListUsers(ctx context.Context) (generated.UserListResponse, error) {
	var out generated.UserListResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/users", nil, &out)
	return out, err
}

// UpdateUser updates role or disabled status for a user by ID.
func (c *Client) UpdateUser(ctx context.Context, id string, req generated.UpdateUserRequest) (generated.UserProfile, error) {
	var out generated.UserProfile
	p := fmt.Sprintf("/api/v1/users/%s", url.PathEscape(strings.TrimSpace(id)))
	err := c.doJSON(ctx, http.MethodPatch, p, req, &out)
	return out, err
}

// ListAuthSessions lists active authentication session families.
func (c *Client) ListAuthSessions(ctx context.Context) (generated.AuthSessionListResponse, error) {
	var out generated.AuthSessionListResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/auth/sessions", nil, &out)
	return out, err
}

// RevokeAuthSession revokes an authentication session family by ID.
func (c *Client) RevokeAuthSession(ctx context.Context, familyID string) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/auth/sessions/%s", url.PathEscape(strings.TrimSpace(familyID)))
	err := c.doJSON(ctx, http.MethodDelete, p, nil, &out)
	return out, err
}

// ListAPITokens lists issued service API tokens.
func (c *Client) ListAPITokens(ctx context.Context) (generated.APITokenListResponse, error) {
	var out generated.APITokenListResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/auth/tokens", nil, &out)
	return out, err
}

// CreateAPIToken creates a new scoped service API token.
func (c *Client) CreateAPIToken(ctx context.Context, req generated.CreateAPITokenRequest) (generated.CreateAPITokenResponse, error) {
	var out generated.CreateAPITokenResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/auth/tokens", req, &out)
	return out, err
}

// RevokeAPIToken revokes a service API token by ID.
func (c *Client) RevokeAPIToken(ctx context.Context, id string) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/auth/tokens/%s", url.PathEscape(strings.TrimSpace(id)))
	err := c.doJSON(ctx, http.MethodDelete, p, nil, &out)
	return out, err
}

// ListPasskeys lists registered WebAuthn passkeys.
func (c *Client) ListPasskeys(ctx context.Context) (generated.PasskeyListResponse, error) {
	var out generated.PasskeyListResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/auth/passkeys", nil, &out)
	return out, err
}

// RenamePasskey updates the display name of a registered passkey.
func (c *Client) RenamePasskey(ctx context.Context, id, name string) (generated.PasskeyView, error) {
	var out generated.PasskeyView
	p := fmt.Sprintf("/api/v1/auth/passkeys/%s", url.PathEscape(strings.TrimSpace(id)))
	err := c.doJSON(ctx, http.MethodPatch, p, generated.RenamePasskeyRequest{Name: strings.TrimSpace(name)}, &out)
	return out, err
}

// DeletePasskey removes a registered passkey by ID.
func (c *Client) DeletePasskey(ctx context.Context, id string) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/auth/passkeys/%s", url.PathEscape(strings.TrimSpace(id)))
	err := c.doJSON(ctx, http.MethodDelete, p, nil, &out)
	return out, err
}
