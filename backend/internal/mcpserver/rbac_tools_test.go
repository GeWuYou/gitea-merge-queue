package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/railclient"
)

const (
	rbacToolRoleID = "0195b4e2-3d9a-7000-8000-000000000501"
	rbacToolUserID = "0195b4e2-3d9a-7000-8000-000000000502"
)

func TestMCPServerRBACToolsEndToEnd(t *testing.T) {
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/permissions":
			_ = json.NewEncoder(w).Encode(generated.PermissionListResponse{
				Permissions: []generated.PermissionDefinition{{Key: "users.manage", Domain: "access", IsDestructive: true}},
			})
		case "GET /api/v1/roles":
			_ = json.NewEncoder(w).Encode(generated.RoleListResponse{
				Roles: []generated.RoleRecord{{ID: rbacToolRoleID, Slug: "tuner", Name: "Policy Tuner", Permissions: []string{"policies.write"}}},
			})
		case "GET /api/v1/roles/" + rbacToolRoleID:
			_ = json.NewEncoder(w).Encode(generated.RoleRecord{ID: rbacToolRoleID, Slug: "tuner", Name: "Policy Tuner"})
		case "POST /api/v1/roles":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(generated.RoleRecord{ID: rbacToolRoleID, Slug: "tuner", Name: "Policy Tuner", Permissions: []string{"policies.write"}})
		case "PATCH /api/v1/roles/" + rbacToolRoleID:
			_ = json.NewEncoder(w).Encode(generated.RoleRecord{ID: rbacToolRoleID, Slug: "tuner", Name: "Senior Tuner"})
		case "PUT /api/v1/roles/" + rbacToolRoleID + "/permissions":
			_ = json.NewEncoder(w).Encode(generated.RoleRecord{ID: rbacToolRoleID, Slug: "tuner", Permissions: []string{"dashboard.read", "queues.operate"}})
		case "DELETE /api/v1/roles/" + rbacToolRoleID:
			_ = json.NewEncoder(w).Encode(generated.ActionResult{Ok: true, Message: "role deleted"})
		case "GET /api/v1/users/" + rbacToolUserID:
			_ = json.NewEncoder(w).Encode(generated.UserProfile{ID: rbacToolUserID, Username: "carol", Role: "tuner"})
		case "POST /api/v1/users":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(generated.UserProfile{ID: rbacToolUserID, Username: "carol", Role: "tuner"})
		case "DELETE /api/v1/users/" + rbacToolUserID:
			_ = json.NewEncoder(w).Encode(generated.ActionResult{Ok: true, Message: "user deleted"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer apiSrv.Close()

	srv := New(railclient.New(apiSrv.URL, "mrk_test", apiSrv.Client()), "v1.0.0-test")
	calls := []struct {
		name string
		args string
		want string
	}{
		{"mq_list_permissions", `{}`, `"users.manage"`},
		{"mq_list_roles", `{}`, `"tuner"`},
		{"mq_get_role", `{"id":"` + rbacToolRoleID + `"}`, `"Policy Tuner"`},
		{"mq_create_role", `{"slug":"tuner","name":"Policy Tuner","permissions":["policies.write"]}`, `"policies.write"`},
		{"mq_update_role", `{"id":"` + rbacToolRoleID + `","name":"Senior Tuner"}`, `"Senior Tuner"`},
		{"mq_set_role_permissions", `{"id":"` + rbacToolRoleID + `","permissions":["dashboard.read","queues.operate"]}`, `"queues.operate"`},
		{"mq_delete_role", `{"id":"` + rbacToolRoleID + `"}`, `"role deleted"`},
		{"mq_get_user", `{"id":"` + rbacToolUserID + `"}`, `"carol"`},
		{"mq_create_user", `{"username":"carol","role":"tuner"}`, `"carol"`},
		{"mq_delete_user", `{"id":"` + rbacToolUserID + `"}`, `"user deleted"`},
	}

	for _, tc := range calls {
		t.Run(tc.name, func(t *testing.T) {
			req := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + tc.name + `","arguments":` + tc.args + `}}`
			respBytes, isNotif, _, _, parseErr := srv.HandleMessage(context.Background(), []byte(req))
			if isNotif || parseErr {
				t.Fatalf("unexpected flags: isNotif=%v parseErr=%v", isNotif, parseErr)
			}
			var decoded struct {
				Result toolCallResult `json:"result"`
			}
			if err := json.Unmarshal(respBytes, &decoded); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if decoded.Result.IsError || len(decoded.Result.Content) == 0 || !strings.Contains(decoded.Result.Content[0].Text, tc.want) {
				t.Fatalf("tool %s failed: got=%+v want substr %q", tc.name, decoded.Result, tc.want)
			}
		})
	}
}
