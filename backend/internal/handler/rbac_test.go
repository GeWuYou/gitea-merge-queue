package handler_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
)

func TestRBACThreeTableCRUDAndLiveAuthEnforcement(t *testing.T) {
	ctx, st, authSvc, r := newAccessSecurityTestEnv(t)

	adminPair, err := authSvc.LoginWithAdminToken(ctx, "admin-secret", "TestBrowser", "127.0.0.1")
	if err != nil {
		t.Fatalf("LoginWithAdminToken: %v", err)
	}
	adminJWT := adminPair.AccessToken

	assertPermissionAndRoleCatalogHTTP(t, r, adminJWT)

	assertHTTPStatus(t, r, http.MethodPost, "/api/v1/roles", adminJWT, map[string]any{
		"slug": "bad-cap-role", "name": "Bad", "permissions": []string{"nonexistent.cap"},
	}, http.StatusBadRequest)

	tunerRole := mustCreateCustomRoleHTTP(t, r, adminJWT, map[string]any{
		"slug":        "tuner",
		"name":        "Policy Tuner",
		"description": "Manages merge policies only",
		"rank":        25,
		"permissions": []string{"dashboard.read", "policies.read", "policies.write"},
	})
	assertHTTPStatus(t, r, http.MethodPost, "/api/v1/roles", adminJWT, map[string]any{
		"slug": "tuner", "name": "Dup Tuner",
	}, http.StatusConflict)
	assertHTTPStatus(t, r, http.MethodGet, "/api/v1/roles/"+tunerRole.ID, adminJWT, nil, http.StatusOK)
	assertHTTPStatus(t, r, http.MethodPatch, "/api/v1/roles/"+tunerRole.ID, adminJWT, map[string]any{
		"description": "Updated tuner description",
	}, http.StatusOK)

	carol := mustCreateUserHTTP(t, r, adminJWT, tunerRole.ID)
	assertCustomRoleLiveAuthHTTP(ctx, t, authSvc, r, adminJWT, tunerRole.ID, carol)
	assertRBACGuardsAndCleanupHTTP(t, r, adminJWT, adminPair.Actor.UserID, tunerRole.ID, carol.ID)
	assertRBACSecurityAudits(ctx, t, st)
}

func assertPermissionAndRoleCatalogHTTP(t *testing.T, r http.Handler, bearer string) {
	t.Helper()
	var permResp generated.PermissionListResponse
	decodeAuthJSON(t, r, http.MethodGet, "/api/v1/permissions", bearer, nil, http.StatusOK, &permResp)
	if len(permResp.Permissions) != 11 {
		t.Fatalf("expected 11 permissions, got %d", len(permResp.Permissions))
	}
	var rolesResp generated.RoleListResponse
	decodeAuthJSON(t, r, http.MethodGet, "/api/v1/roles", bearer, nil, http.StatusOK, &rolesResp)
	if len(rolesResp.Roles) != 3 {
		t.Fatalf("expected 3 roles, got %d", len(rolesResp.Roles))
	}
}

func mustCreateCustomRoleHTTP(t *testing.T, r http.Handler, bearer string, body map[string]any) generated.RoleRecord {
	t.Helper()
	var created generated.RoleRecord
	decodeAuthJSON(t, r, http.MethodPost, "/api/v1/roles", bearer, body, http.StatusCreated, &created)
	if created.Slug != "tuner" || created.IsSystem || len(created.Permissions) != 3 {
		t.Fatalf("unexpected tuner role: %+v", created)
	}
	return created
}

func mustCreateUserHTTP(t *testing.T, r http.Handler, bearer, roleID string) generated.UserProfile {
	t.Helper()
	var carol generated.UserProfile
	decodeAuthJSON(t, r, http.MethodPost, "/api/v1/users", bearer, map[string]any{
		"username":     "carol",
		"display_name": "Carol Tuner",
		"email":        "carol@example.com",
		"role":         "tuner",
	}, http.StatusCreated, &carol)
	if string(carol.Role) != "tuner" || carol.RoleID == nil || *carol.RoleID != roleID {
		t.Fatalf("unexpected carol profile: %+v", carol)
	}
	assertHTTPStatus(t, r, http.MethodGet, "/api/v1/users/"+carol.ID, bearer, nil, http.StatusOK)
	return carol
}

func assertCustomRoleLiveAuthHTTP(
	ctx context.Context,
	t *testing.T,
	authSvc *auth.Service,
	r http.Handler,
	adminJWT, tunerRoleID string,
	carol generated.UserProfile,
) {
	t.Helper()
	carolActor := auth.Actor{
		UserID: carol.ID, Username: carol.Username, Role: auth.Role("tuner"),
		AuthMethod: "jwt", SessionKind: "web",
		Capabilities: authSvc.RoleCapabilities(ctx, auth.Role("tuner")),
	}
	_, carolToken, err := authSvc.CreateServiceAPIToken(ctx, carolActor, "carol-tuner-tok", auth.Role("tuner"), nil, 7)
	if err != nil {
		t.Fatalf("CreateServiceAPIToken for custom role: %v", err)
	}
	assertHTTPStatus(t, r, http.MethodGet, "/api/v1/policies/global", carolToken, nil, http.StatusOK)
	assertHTTPStatus(t, r, http.MethodGet, "/api/v1/permissions", carolToken, nil, http.StatusOK)
	assertHTTPStatus(t, r, http.MethodGet, "/api/v1/users", carolToken, nil, http.StatusForbidden)
	assertHTTPStatus(t, r, http.MethodPost, "/api/v1/queues/reconcile-all", carolToken, nil, http.StatusForbidden)

	// Grant queues.operate dynamically and confirm live cache invalidation takes effect immediately.
	assertHTTPStatus(t, r, http.MethodPut, "/api/v1/roles/"+tunerRoleID+"/permissions", adminJWT, map[string]any{
		"permissions": []string{"dashboard.read", "policies.read", "queues.operate"},
	}, http.StatusOK)
	assertHTTPStatus(t, r, http.MethodPost, "/api/v1/queues/reconcile-all", carolToken, nil, http.StatusAccepted)
}

func assertRBACGuardsAndCleanupHTTP(t *testing.T, r http.Handler, adminJWT, adminUserID, tunerRoleID, carolUserID string) {
	t.Helper()
	assertHTTPStatus(t, r, http.MethodDelete, "/api/v1/roles/"+domain.SystemRoleAdminID, adminJWT, nil, http.StatusForbidden)
	assertHTTPStatus(t, r, http.MethodPatch, "/api/v1/roles/"+domain.SystemRoleViewerID, adminJWT, map[string]any{"slug": "new-viewer"}, http.StatusForbidden)
	assertHTTPStatus(t, r, http.MethodPut, "/api/v1/roles/"+domain.SystemRoleAdminID+"/permissions", adminJWT, map[string]any{
		"permissions": []string{"dashboard.read"},
	}, http.StatusConflict)
	assertHTTPStatus(t, r, http.MethodDelete, "/api/v1/roles/"+tunerRoleID, adminJWT, nil, http.StatusConflict)
	assertHTTPStatus(t, r, http.MethodDelete, "/api/v1/users/"+adminUserID, adminJWT, nil, http.StatusConflict)

	assertHTTPStatus(t, r, http.MethodDelete, "/api/v1/users/"+carolUserID, adminJWT, nil, http.StatusOK)
	assertHTTPStatus(t, r, http.MethodDelete, "/api/v1/roles/"+tunerRoleID, adminJWT, nil, http.StatusOK)
}

func assertRBACSecurityAudits(ctx context.Context, t *testing.T, st *sqlite.Store) {
	t.Helper()
	audits, _, err := st.ListSecurityAudits(ctx, domain.SecurityAuditFilter{Category: string(domain.AuditCategoryAccess), Limit: 50})
	if err != nil {
		t.Fatalf("ListSecurityAudits: %v", err)
	}
	seen := make(map[domain.SecurityAuditAction]bool, len(audits))
	for _, a := range audits {
		seen[a.Action] = true
	}
	for _, want := range []domain.SecurityAuditAction{
		domain.AuditActionRoleCreated,
		domain.AuditActionRoleModified,
		domain.AuditActionRolePermissionsUpdated,
		domain.AuditActionRoleDeleted,
		domain.AuditActionUserCreated,
		domain.AuditActionUserDeleted,
	} {
		if !seen[want] {
			t.Fatalf("expected security audit action %q in %v", want, seen)
		}
	}
}

func decodeAuthJSON(t *testing.T, r http.Handler, method, target, bearer string, body any, wantStatus int, out any) {
	t.Helper()
	rec := doAuthJSON(t, r, method, target, bearer, body)
	if rec.Code != wantStatus {
		t.Fatalf("%s %s = %d, want %d body=%s", method, target, rec.Code, wantStatus, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
		t.Fatalf("decode %s %s: %v", method, target, err)
	}
}
