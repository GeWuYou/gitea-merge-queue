package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
)

func rbacToolDefinitions() []toolDefinition {
	return append(roleToolDefinitions(), userCRUDToolDefinitions()...)
}

func roleToolDefinitions() []toolDefinition {
	return []toolDefinition{
		{
			Name:        "mq_list_permissions",
			Description: "List the canonical catalog of all MergeRail RBAC capabilities with domain and destructiveness metadata.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "mq_list_roles",
			Description: "List all built-in and custom RBAC roles, their capability sets, hierarchy ranks, and assigned user counts.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "mq_get_role",
			Description: "Get one RBAC role and its capability assignments by UUIDv7 ID.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"id"},
				"properties": map[string]any{
					"id": map[string]any{"type": "string", "format": "uuid", "description": "Role UUIDv7 identifier"},
				},
			},
		},
		{
			Name:        "mq_create_role",
			Description: "Create a custom RBAC role with an initial set of capabilities (admin only).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"slug", "name"},
				"properties": map[string]any{
					"slug":        map[string]any{"type": "string", "description": "Lowercase role slug (e.g. release-manager)"},
					"name":        map[string]any{"type": "string", "description": "Human-readable role display name"},
					"description": map[string]any{"type": "string", "description": "Optional role description"},
					"rank":        map[string]any{"type": "integer", "minimum": 0, "maximum": 1000, "description": "Hierarchy rank for token/session ceiling checks"},
					"permissions": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Initial capability keys"},
				},
			},
		},
		{
			Name:        "mq_update_role",
			Description: "Update an RBAC role's metadata or custom slug by UUIDv7 ID (admin only; system role slugs are immutable).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"id"},
				"properties": map[string]any{
					"id":          map[string]any{"type": "string", "format": "uuid", "description": "Role UUIDv7 identifier"},
					"slug":        map[string]any{"type": "string", "description": "New slug for custom roles"},
					"name":        map[string]any{"type": "string", "description": "Updated display name"},
					"description": map[string]any{"type": "string", "description": "Updated description"},
					"rank":        map[string]any{"type": "integer", "minimum": 0, "maximum": 1000, "description": "Updated hierarchy rank"},
				},
			},
		},
		{
			Name:        "mq_delete_role",
			Description: "Delete a custom RBAC role by UUIDv7 ID when no users are assigned to it (admin only).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"id"},
				"properties": map[string]any{
					"id": map[string]any{"type": "string", "format": "uuid", "description": "Role UUIDv7 identifier"},
				},
			},
		},
		{
			Name:        "mq_set_role_permissions",
			Description: "Atomically replace all capability assignments for an RBAC role by UUIDv7 ID (admin only; built-in admin always retains users.manage).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"id", "permissions"},
				"properties": map[string]any{
					"id":          map[string]any{"type": "string", "format": "uuid", "description": "Role UUIDv7 identifier"},
					"permissions": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Complete replacement list of capability keys"},
				},
			},
		},
	}
}

func userCRUDToolDefinitions() []toolDefinition {
	return []toolDefinition{
		{
			Name:        "mq_get_user",
			Description: "Fetch a single console user by UUIDv7 ID (admin only).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"id"},
				"properties": map[string]any{
					"id": map[string]any{"type": "string", "format": "uuid", "description": "User UUIDv7 identifier"},
				},
			},
		},
		{
			Name:        "mq_create_user",
			Description: "Pre-provision a console user assigned to a built-in or custom RBAC role (admin only).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"username", "role"},
				"properties": map[string]any{
					"username":     map[string]any{"type": "string", "description": "Unique username"},
					"role":         map[string]any{"type": "string", "description": "Built-in or custom role slug"},
					"display_name": map[string]any{"type": "string", "description": "Optional display name"},
					"email":        map[string]any{"type": "string", "description": "Optional email address"},
					"source":       map[string]any{"type": "string", "enum": []string{"manual", "gitea_oauth", "forgejo_oauth"}},
					"disabled":     map[string]any{"type": "boolean"},
				},
			},
		},
		{
			Name:        "mq_delete_user",
			Description: "Delete a console user by UUIDv7 ID (admin only; prevents self-deletion and deleting the last active administrator).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"id"},
				"properties": map[string]any{
					"id": map[string]any{"type": "string", "format": "uuid", "description": "User UUIDv7 identifier"},
				},
			},
		},
	}
}

func (s *Server) callRBACTool(ctx context.Context, name string, rawArgs json.RawMessage) (any, bool, error) {
	handlers := map[string]toolHandler{
		"mq_list_permissions":     func(ctx context.Context, _ json.RawMessage) (any, error) { return s.client.ListPermissions(ctx) },
		"mq_list_roles":           func(ctx context.Context, _ json.RawMessage) (any, error) { return s.client.ListRoles(ctx) },
		"mq_get_role":             s.callGetRole,
		"mq_create_role":          s.callCreateRole,
		"mq_update_role":          s.callUpdateRole,
		"mq_delete_role":          s.callDeleteRole,
		"mq_set_role_permissions": s.callSetRolePermissions,
		"mq_get_user":             s.callGetUser,
		"mq_create_user":          s.callCreateUser,
		"mq_delete_user":          s.callDeleteUser,
	}
	fn, ok := handlers[name]
	if !ok {
		return nil, false, nil
	}
	res, err := fn(ctx, rawArgs)
	return res, true, err
}

func (s *Server) callGetRole(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	if strings.TrimSpace(a.ID) == "" {
		return nil, fmt.Errorf("id is required")
	}
	return s.client.GetRole(ctx, strings.TrimSpace(a.ID))
}

func (s *Server) callCreateRole(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		Slug        string    `json:"slug"`
		Name        string    `json:"name"`
		Description *string   `json:"description"`
		Rank        *int      `json:"rank"`
		Permissions *[]string `json:"permissions"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	if strings.TrimSpace(a.Slug) == "" || strings.TrimSpace(a.Name) == "" {
		return nil, fmt.Errorf("slug and name are required")
	}
	return s.client.CreateRole(ctx, generated.CreateRoleRequest{
		Slug:        strings.TrimSpace(a.Slug),
		Name:        strings.TrimSpace(a.Name),
		Description: a.Description,
		Rank:        a.Rank,
		Permissions: a.Permissions,
	})
}

func (s *Server) callUpdateRole(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		ID          string  `json:"id"`
		Slug        *string `json:"slug"`
		Name        *string `json:"name"`
		Description *string `json:"description"`
		Rank        *int    `json:"rank"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	if strings.TrimSpace(a.ID) == "" {
		return nil, fmt.Errorf("id is required")
	}
	return s.client.UpdateRole(ctx, strings.TrimSpace(a.ID), generated.UpdateRoleRequest{
		Slug:        a.Slug,
		Name:        a.Name,
		Description: a.Description,
		Rank:        a.Rank,
	})
}

func (s *Server) callDeleteRole(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	if strings.TrimSpace(a.ID) == "" {
		return nil, fmt.Errorf("id is required")
	}
	return s.client.DeleteRole(ctx, strings.TrimSpace(a.ID))
}

func (s *Server) callSetRolePermissions(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		ID          string   `json:"id"`
		Permissions []string `json:"permissions"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	if strings.TrimSpace(a.ID) == "" {
		return nil, fmt.Errorf("id is required")
	}
	perms := a.Permissions
	if perms == nil {
		perms = []string{}
	}
	return s.client.SetRolePermissions(ctx, strings.TrimSpace(a.ID), generated.SetRolePermissionsRequest{
		Permissions: perms,
	})
}

func (s *Server) callGetUser(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	if strings.TrimSpace(a.ID) == "" {
		return nil, fmt.Errorf("id is required")
	}
	return s.client.GetUser(ctx, strings.TrimSpace(a.ID))
}

func (s *Server) callCreateUser(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		Username    string  `json:"username"`
		Role        string  `json:"role"`
		DisplayName *string `json:"display_name"`
		Email       *string `json:"email"`
		Source      *string `json:"source"`
		Disabled    *bool   `json:"disabled"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	if strings.TrimSpace(a.Username) == "" || strings.TrimSpace(a.Role) == "" {
		return nil, fmt.Errorf("username and role are required")
	}
	return s.client.CreateUser(ctx, generated.CreateUserRequest{
		Username:    strings.TrimSpace(a.Username),
		Role:        strings.TrimSpace(a.Role),
		DisplayName: a.DisplayName,
		Email:       a.Email,
		Source:      a.Source,
		Disabled:    a.Disabled,
	})
}

func (s *Server) callDeleteUser(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	if strings.TrimSpace(a.ID) == "" {
		return nil, fmt.Errorf("id is required")
	}
	return s.client.DeleteUser(ctx, strings.TrimSpace(a.ID))
}
