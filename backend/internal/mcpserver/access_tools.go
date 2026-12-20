package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/railclient"
)

func accessToolDefinitions() []toolDefinition {
	return []toolDefinition{
		{
			Name:        "mq_list_audit_logs",
			Description: "List append-only security and administrative audit logs with optional filtering and keyset cursor pagination (admin only).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"category": map[string]any{"type": "string", "enum": []string{"auth", "access", "policy", "repo", "system"}},
					"action":   map[string]any{"type": "string"},
					"result":   map[string]any{"type": "string", "enum": []string{"success", "denied", "failed"}},
					"actor":    map[string]any{"type": "string"},
					"q":        map[string]any{"type": "string", "description": "Substring search across summary/target/metadata"},
					"since":    map[string]any{"type": "string", "format": "date-time"},
					"until":    map[string]any{"type": "string", "format": "date-time"},
					"cursor":   map[string]any{"type": "string", "description": "Opaque keyset pagination cursor from next_cursor"},
					"limit":    map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
					"offset":   map[string]any{"type": "integer", "minimum": 0},
				},
			},
		},
		{
			Name:        "mq_list_users",
			Description: "List console users, their UUIDv7 IDs, assigned roles, and disabled status (admin only).",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "mq_update_user",
			Description: "Update a console user's role or disabled status by UUIDv7 ID (admin only; prevents demoting/disabling the last active admin).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"id", "role"},
				"properties": map[string]any{
					"id":       map[string]any{"type": "string", "format": "uuid", "description": "User UUIDv7 identifier"},
					"role":     map[string]any{"type": "string", "enum": []string{"viewer", "operator", "admin"}},
					"disabled": map[string]any{"type": "boolean"},
				},
			},
		},
		{
			Name:        "mq_list_sessions",
			Description: "List active web, CLI, and MCP refresh token sessions (all sessions for admin, own sessions otherwise).",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "mq_revoke_session",
			Description: "Immediately revoke a refresh token session family by its UUIDv7 family_id.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"family_id"},
				"properties": map[string]any{
					"family_id": map[string]any{"type": "string", "format": "uuid", "description": "Session family UUIDv7 identifier"},
				},
			},
		},
		{
			Name:        "mq_list_tokens",
			Description: "List service API tokens (all tokens for admin, own tokens otherwise).",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "mq_create_token",
			Description: "Create a revocable service API token (plaintext secret returned once).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"name", "role"},
				"properties": map[string]any{
					"name":            map[string]any{"type": "string", "description": "Human-readable token name"},
					"role":            map[string]any{"type": "string", "enum": []string{"viewer", "operator", "admin"}},
					"scopes":          map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional capability scopes"},
					"expires_in_days": map[string]any{"type": "integer", "minimum": 0, "description": "Expiration in days (omit or 0 for non-expiring)"},
				},
			},
		},
		{
			Name:        "mq_revoke_token",
			Description: "Revoke a service API token by its UUIDv7 ID.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"id"},
				"properties": map[string]any{
					"id": map[string]any{"type": "string", "format": "uuid", "description": "API token UUIDv7 identifier"},
				},
			},
		},
		{
			Name:        "mq_list_passkeys",
			Description: "List registered WebAuthn passkeys (all passkeys for admin, own passkeys otherwise).",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "mq_rename_passkey",
			Description: "Rename a registered WebAuthn passkey by its UUIDv7 ID.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"id", "name"},
				"properties": map[string]any{
					"id":   map[string]any{"type": "string", "format": "uuid", "description": "Passkey UUIDv7 identifier"},
					"name": map[string]any{"type": "string", "description": "New passkey display name (1..80 chars)"},
				},
			},
		},
		{
			Name:        "mq_delete_passkey",
			Description: "Delete/revoke a registered WebAuthn passkey by its UUIDv7 ID.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"id"},
				"properties": map[string]any{
					"id": map[string]any{"type": "string", "format": "uuid", "description": "Passkey UUIDv7 identifier"},
				},
			},
		},
	}
}

func (s *Server) callAccessTool(ctx context.Context, name string, rawArgs json.RawMessage) (any, bool, error) {
	switch name {
	case "mq_list_audit_logs":
		var a struct {
			Category string `json:"category"`
			Action   string `json:"action"`
			Result   string `json:"result"`
			Actor    string `json:"actor"`
			Q        string `json:"q"`
			Since    string `json:"since"`
			Until    string `json:"until"`
			Cursor   string `json:"cursor"`
			Limit    int    `json:"limit"`
			Offset   int    `json:"offset"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return nil, true, err
		}
		res, err := s.client.ListSecurityAuditLogs(ctx, railclient.SecurityAuditQuery{
			Category: a.Category,
			Action:   a.Action,
			Result:   a.Result,
			Actor:    a.Actor,
			Query:    a.Q,
			Since:    a.Since,
			Until:    a.Until,
			Cursor:   a.Cursor,
			Limit:    a.Limit,
			Offset:   a.Offset,
		})
		return res, true, err
	case "mq_list_users":
		res, err := s.client.ListUsers(ctx)
		return res, true, err
	case "mq_update_user":
		var a struct {
			ID       string `json:"id"`
			Role     string `json:"role"`
			Disabled bool   `json:"disabled"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return nil, true, err
		}
		if strings.TrimSpace(a.ID) == "" || strings.TrimSpace(a.Role) == "" {
			return nil, true, fmt.Errorf("id and role are required")
		}
		res, err := s.client.UpdateUser(ctx, strings.TrimSpace(a.ID), generated.UpdateUserRequest{
			Role:     generated.UserRole(strings.TrimSpace(a.Role)),
			Disabled: a.Disabled,
		})
		return res, true, err
	case "mq_list_sessions":
		res, err := s.client.ListAuthSessions(ctx)
		return res, true, err
	case "mq_revoke_session":
		var a struct {
			FamilyID string `json:"family_id"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return nil, true, err
		}
		if strings.TrimSpace(a.FamilyID) == "" {
			return nil, true, fmt.Errorf("family_id is required")
		}
		res, err := s.client.RevokeAuthSession(ctx, strings.TrimSpace(a.FamilyID))
		return res, true, err
	case "mq_list_tokens":
		res, err := s.client.ListAPITokens(ctx)
		return res, true, err
	case "mq_create_token":
		var a struct {
			Name          string    `json:"name"`
			Role          string    `json:"role"`
			Scopes        *[]string `json:"scopes"`
			ExpiresInDays *int      `json:"expires_in_days"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return nil, true, err
		}
		if strings.TrimSpace(a.Name) == "" || strings.TrimSpace(a.Role) == "" {
			return nil, true, fmt.Errorf("name and role are required")
		}
		req := generated.CreateAPITokenRequest{
			Name:   strings.TrimSpace(a.Name),
			Role:   generated.UserRole(strings.TrimSpace(a.Role)),
			Scopes: a.Scopes,
		}
		if a.ExpiresInDays != nil && *a.ExpiresInDays > 0 {
			v := *a.ExpiresInDays
			req.ExpiresInDays = &v
		}
		res, err := s.client.CreateAPIToken(ctx, req)
		return res, true, err
	case "mq_revoke_token":
		var a struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return nil, true, err
		}
		if strings.TrimSpace(a.ID) == "" {
			return nil, true, fmt.Errorf("id is required")
		}
		res, err := s.client.RevokeAPIToken(ctx, strings.TrimSpace(a.ID))
		return res, true, err
	case "mq_list_passkeys":
		res, err := s.client.ListPasskeys(ctx)
		return res, true, err
	case "mq_rename_passkey":
		var a struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return nil, true, err
		}
		if strings.TrimSpace(a.ID) == "" || strings.TrimSpace(a.Name) == "" {
			return nil, true, fmt.Errorf("id and name are required")
		}
		res, err := s.client.RenamePasskey(ctx, strings.TrimSpace(a.ID), strings.TrimSpace(a.Name))
		return res, true, err
	case "mq_delete_passkey":
		var a struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return nil, true, err
		}
		if strings.TrimSpace(a.ID) == "" {
			return nil, true, fmt.Errorf("id is required")
		}
		res, err := s.client.DeletePasskey(ctx, strings.TrimSpace(a.ID))
		return res, true, err
	default:
		return nil, false, nil
	}
}
