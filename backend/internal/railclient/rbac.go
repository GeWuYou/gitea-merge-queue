package railclient

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
)

// ListPermissions returns the canonical RBAC capability catalog.
func (c *Client) ListPermissions(ctx context.Context) (generated.PermissionListResponse, error) {
	var out generated.PermissionListResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/permissions", nil, &out)
	return out, err
}

// ListRoles returns all RBAC roles with their permissions and assigned user counts.
func (c *Client) ListRoles(ctx context.Context) (generated.RoleListResponse, error) {
	var out generated.RoleListResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/roles", nil, &out)
	return out, err
}

// GetRole fetches one RBAC role by UUIDv7 ID.
func (c *Client) GetRole(ctx context.Context, id string) (generated.RoleRecord, error) {
	var out generated.RoleRecord
	p := fmt.Sprintf("/api/v1/roles/%s", url.PathEscape(strings.TrimSpace(id)))
	err := c.doJSON(ctx, http.MethodGet, p, nil, &out)
	return out, err
}

// CreateRole creates a custom RBAC role with initial capabilities.
func (c *Client) CreateRole(ctx context.Context, req generated.CreateRoleRequest) (generated.RoleRecord, error) {
	var out generated.RoleRecord
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/roles", req, &out)
	return out, err
}

// UpdateRole updates metadata or slug on an existing RBAC role.
func (c *Client) UpdateRole(ctx context.Context, id string, req generated.UpdateRoleRequest) (generated.RoleRecord, error) {
	var out generated.RoleRecord
	p := fmt.Sprintf("/api/v1/roles/%s", url.PathEscape(strings.TrimSpace(id)))
	err := c.doJSON(ctx, http.MethodPatch, p, req, &out)
	return out, err
}

// DeleteRole deletes a custom RBAC role with no assigned users.
func (c *Client) DeleteRole(ctx context.Context, id string) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/roles/%s", url.PathEscape(strings.TrimSpace(id)))
	err := c.doJSON(ctx, http.MethodDelete, p, nil, &out)
	return out, err
}

// SetRolePermissions atomically replaces all capabilities assigned to a role.
func (c *Client) SetRolePermissions(ctx context.Context, id string, req generated.SetRolePermissionsRequest) (generated.RoleRecord, error) {
	var out generated.RoleRecord
	p := fmt.Sprintf("/api/v1/roles/%s/permissions", url.PathEscape(strings.TrimSpace(id)))
	err := c.doJSON(ctx, http.MethodPut, p, req, &out)
	return out, err
}

// GetUser fetches one console user by UUIDv7 ID.
func (c *Client) GetUser(ctx context.Context, id string) (generated.UserProfile, error) {
	var out generated.UserProfile
	p := fmt.Sprintf("/api/v1/users/%s", url.PathEscape(strings.TrimSpace(id)))
	err := c.doJSON(ctx, http.MethodGet, p, nil, &out)
	return out, err
}

// CreateUser pre-provisions a console user assigned to a built-in or custom role.
func (c *Client) CreateUser(ctx context.Context, req generated.CreateUserRequest) (generated.UserProfile, error) {
	var out generated.UserProfile
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/users", req, &out)
	return out, err
}

// DeleteUser removes a console user by UUIDv7 ID.
func (c *Client) DeleteUser(ctx context.Context, id string) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/users/%s", url.PathEscape(strings.TrimSpace(id)))
	err := c.doJSON(ctx, http.MethodDelete, p, nil, &out)
	return out, err
}
