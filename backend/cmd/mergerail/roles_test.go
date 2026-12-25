package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
)

const (
	cliRBACRoleID = "0195b4e2-3d9a-7000-8000-000000000401"
	cliRBACUserID = "0195b4e2-3d9a-7000-8000-000000000402"
)

func TestCLIRBACCommandsAndCompletions(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/permissions":
			_ = json.NewEncoder(w).Encode(generated.PermissionListResponse{
				Permissions: []generated.PermissionDefinition{{Key: "dashboard.read", Domain: "dashboard", Description: "View dashboard"}},
			})
		case "GET /api/v1/roles":
			_ = json.NewEncoder(w).Encode(generated.RoleListResponse{
				Roles: []generated.RoleRecord{{ID: cliRBACRoleID, Slug: "tuner", Name: "Policy Tuner", Rank: 25, Permissions: []string{"policies.write"}, CreatedAt: now, UpdatedAt: now}},
			})
		case "GET /api/v1/roles/" + cliRBACRoleID:
			_ = json.NewEncoder(w).Encode(generated.RoleRecord{ID: cliRBACRoleID, Slug: "tuner", Name: "Policy Tuner", Rank: 25, Permissions: []string{"policies.write"}, CreatedAt: now, UpdatedAt: now})
		case "POST /api/v1/roles":
			var req generated.CreateRoleRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(generated.RoleRecord{ID: cliRBACRoleID, Slug: req.Slug, Name: req.Name, Rank: 25, Permissions: []string{"policies.write"}, CreatedAt: now, UpdatedAt: now})
		case "PATCH /api/v1/roles/" + cliRBACRoleID:
			var req generated.UpdateRoleRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			name := "Policy Tuner"
			if req.Name != nil {
				name = *req.Name
			}
			_ = json.NewEncoder(w).Encode(generated.RoleRecord{ID: cliRBACRoleID, Slug: "tuner", Name: name, Rank: 25, Permissions: []string{"policies.write"}, CreatedAt: now, UpdatedAt: now})
		case "PUT /api/v1/roles/" + cliRBACRoleID + "/permissions":
			var req generated.SetRolePermissionsRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			_ = json.NewEncoder(w).Encode(generated.RoleRecord{ID: cliRBACRoleID, Slug: "tuner", Name: "Policy Tuner", Rank: 25, Permissions: req.Permissions, CreatedAt: now, UpdatedAt: now})
		case "DELETE /api/v1/roles/" + cliRBACRoleID:
			_ = json.NewEncoder(w).Encode(generated.ActionResult{Ok: true, Message: "role deleted"})
		case "GET /api/v1/users/" + cliRBACUserID:
			_ = json.NewEncoder(w).Encode(generated.UserProfile{ID: cliRBACUserID, Username: "carol", Role: "tuner", Source: "manual", CreatedAt: now})
		case "POST /api/v1/users":
			var req generated.CreateUserRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(generated.UserProfile{ID: cliRBACUserID, Username: req.Username, Role: generated.UserRole(req.Role), Source: "manual", CreatedAt: now})
		case "DELETE /api/v1/users/" + cliRBACUserID:
			_ = json.NewEncoder(w).Encode(generated.ActionResult{Ok: true, Message: "user deleted"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	base := []string{"--url", srv.URL, "--token", "mrk_test"}
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"permissions list", []string{"permissions", "list"}, "dashboard.read"},
		{"roles list", []string{"roles", "list"}, "tuner"},
		{"roles get", []string{"roles", "get", cliRBACRoleID, "--json"}, `"slug": "tuner"`},
		{"roles create", []string{"roles", "create", "--slug", "tuner", "--name", "Policy Tuner", "--permissions", "policies.write", "--json"}, `"slug": "tuner"`},
		{"roles update", []string{"roles", "update", cliRBACRoleID, "--name", "Senior Tuner", "--json"}, `"Senior Tuner"`},
		{"roles set-permissions", []string{"roles", "set-permissions", cliRBACRoleID, "--permissions", "dashboard.read,queues.operate", "--json"}, `"queues.operate"`},
		{"roles delete", []string{"roles", "delete", cliRBACRoleID, "--json"}, `"role deleted"`},
		{"users get", []string{"users", "get", cliRBACUserID}, "carol"},
		{"users create", []string{"users", "create", "--username", "carol", "--role", "tuner", "--json"}, `"username": "carol"`},
		{"users delete", []string{"users", "delete", cliRBACUserID, "--json"}, `"user deleted"`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			argv := append(append([]string(nil), base...), tc.args...)
			if err := run(context.Background(), argv, &stdout, &stderr); err != nil {
				t.Fatalf("run(%v) failed: %v\nstderr=%s", tc.args, err, stderr.String())
			}
			if !strings.Contains(stdout.String(), tc.want) {
				t.Fatalf("run(%v) stdout=%q missing %q", tc.args, stdout.String(), tc.want)
			}
		})
	}

	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		var stdout, stderr bytes.Buffer
		if err := run(context.Background(), []string{"completion", shell}, &stdout, &stderr); err != nil {
			t.Fatalf("completion %s failed: %v", shell, err)
		}
		for _, wantCmd := range []string{"roles", "permissions"} {
			if !strings.Contains(stdout.String(), wantCmd) {
				t.Fatalf("completion %s missing %q", shell, wantCmd)
			}
		}
	}
}
