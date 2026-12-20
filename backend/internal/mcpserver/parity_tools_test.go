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

func TestMCPServerParityToolsEndToEnd(t *testing.T) {
	const (
		userID    = "0195b4e2-3d9a-7000-8000-000000000201"
		sessionID = "0195b4e2-3d9a-7000-8000-000000000202"
		tokenID   = "0195b4e2-3d9a-7000-8000-000000000203"
		passkeyID = "0195b4e2-3d9a-7000-8000-000000000204"
		auditID   = "0195b4e2-3d9a-7000-8000-000000000205"
	)

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/events" && r.URL.Query().Get("cursor") == "ev_cur":
			_ = json.NewEncoder(w).Encode(generated.AuditEventListResponse{Events: []generated.AuditEvent{}, Total: 3})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/audit-logs" && r.URL.Query().Get("cursor") == "au_cur":
			_ = json.NewEncoder(w).Encode(generated.SecurityAuditListResponse{Items: []generated.SecurityAuditLog{{ID: auditID, Action: "login"}}, Total: 1, Limit: 10})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/policies/pools":
			_ = json.NewEncoder(w).Encode(generated.RunnerPoolListResponse{Pools: []generated.RunnerPool{{Name: "gpu", MaxActive: 2, Enabled: true}}})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/policies/pools/gpu":
			var p generated.RunnerPool
			_ = json.NewDecoder(r.Body).Decode(&p)
			_ = json.NewEncoder(w).Encode(p)
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/policies/pools/gpu":
			_ = json.NewEncoder(w).Encode(generated.ActionResult{Ok: true, Message: "pool deleted"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/queues/reconcile-all":
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(generated.ActionResult{Ok: true, Message: "reconciling all"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/users":
			_ = json.NewEncoder(w).Encode(generated.UserListResponse{Users: []generated.UserProfile{{ID: userID, Username: "bob", Role: generated.UserRoleViewer}}})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/users/"+userID:
			_ = json.NewEncoder(w).Encode(generated.UserProfile{ID: userID, Username: "bob", Role: generated.UserRoleOperator})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/auth/sessions":
			_ = json.NewEncoder(w).Encode(generated.AuthSessionListResponse{Sessions: []generated.AuthSessionView{{FamilyID: sessionID, Username: "bob"}}})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/auth/sessions/"+sessionID:
			_ = json.NewEncoder(w).Encode(generated.ActionResult{Ok: true, Message: "session revoked"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/auth/tokens":
			_ = json.NewEncoder(w).Encode(generated.APITokenListResponse{Tokens: []generated.APITokenView{{ID: tokenID, Name: "ci"}}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/tokens":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(generated.CreateAPITokenResponse{Token: generated.APITokenView{ID: tokenID, Name: "agent"}, PlainToken: "mrk_secret_once"})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/auth/tokens/"+tokenID:
			_ = json.NewEncoder(w).Encode(generated.ActionResult{Ok: true, Message: "token revoked"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/auth/passkeys":
			_ = json.NewEncoder(w).Encode(generated.PasskeyListResponse{Passkeys: []generated.PasskeyView{{ID: passkeyID, Name: "Mac"}}})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/auth/passkeys/"+passkeyID:
			_ = json.NewEncoder(w).Encode(generated.PasskeyView{ID: passkeyID, Name: "YubiKey"})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/auth/passkeys/"+passkeyID:
			_ = json.NewEncoder(w).Encode(generated.ActionResult{Ok: true, Message: "passkey deleted"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/system/settings":
			_ = json.NewEncoder(w).Encode(generated.SystemSettingsResponse{Version: 4, ForgeType: "gitea", Settings: generated.SystemSettings{LogLevel: generated.SystemLogLevelInfo}})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/system/settings":
			var req generated.SystemSettingsUpdateRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			_ = json.NewEncoder(w).Encode(generated.SystemSettingsResponse{Version: 5, Settings: generated.SystemSettings{LogLevel: req.Settings.LogLevel}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/system/settings/probe-forge":
			_ = json.NewEncoder(w).Encode(generated.ForgeProbeResponse{Ok: true, ForgeType: "gitea", LatencyMs: 5})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/system/settings/backup":
			_ = json.NewEncoder(w).Encode(generated.SystemBackupResponse{Filename: "bkp.db", SizeBytes: 1024})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/system/settings/notify/test":
			_ = json.NewEncoder(w).Encode(generated.NotifyTestResponse{Ok: true, StatusCode: 200})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/system/update":
			_ = json.NewEncoder(w).Encode(generated.UpdateInfoResponse{CurrentVersion: "v1.0.0"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/system/update/check":
			tag := "v1.2.0"
			_ = json.NewEncoder(w).Encode(generated.UpdateInfoResponse{CurrentVersion: "v1.0.0", LatestTag: &tag})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/system/update/apply":
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(generated.UpdateOperationStatus{OperationID: "op-9", State: generated.Pulling})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/system/update/status":
			_ = json.NewEncoder(w).Encode(generated.UpdateOperationStatus{OperationID: "op-9", State: generated.Succeeded})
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
		{"mq_list_events", `{"cursor":"ev_cur","limit":10}`, `"total": 3`},
		{"mq_list_audit_logs", `{"cursor":"au_cur","limit":10}`, auditID},
		{"mq_list_pools", `{}`, `"gpu"`},
		{"mq_upsert_pool", `{"name":"gpu","max_active":3,"repo_patterns":["acme/*"]}`, `"max_active": 3`},
		{"mq_delete_pool", `{"name":"gpu"}`, `"pool deleted"`},
		{"mq_reconcile_all", `{}`, `"reconciling all"`},
		{"mq_list_users", `{}`, userID},
		{"mq_update_user", `{"id":"` + userID + `","role":"operator","disabled":false}`, `"operator"`},
		{"mq_list_sessions", `{}`, sessionID},
		{"mq_revoke_session", `{"family_id":"` + sessionID + `"}`, `"session revoked"`},
		{"mq_list_tokens", `{}`, tokenID},
		{"mq_create_token", `{"name":"agent","role":"operator","expires_in_days":30}`, `"mrk_secret_once"`},
		{"mq_revoke_token", `{"id":"` + tokenID + `"}`, `"token revoked"`},
		{"mq_list_passkeys", `{}`, passkeyID},
		{"mq_rename_passkey", `{"id":"` + passkeyID + `","name":"YubiKey"}`, `"YubiKey"`},
		{"mq_delete_passkey", `{"id":"` + passkeyID + `"}`, `"passkey deleted"`},
		{"mq_get_settings", `{}`, `"version": 4`},
		{"mq_update_settings", `{"log_level":"warn"}`, `"warn"`},
		{"mq_probe_forge", `{}`, `"latency_ms": 5`},
		{"mq_backup_database", `{}`, `"bkp.db"`},
		{"mq_test_notify", `{}`, `"status_code": 200`},
		{"mq_get_server_update", `{}`, `"v1.0.0"`},
		{"mq_check_server_update", `{}`, `"v1.2.0"`},
		{"mq_apply_server_update", `{"target_version":"v1.2.0"}`, `"pulling"`},
		{"mq_get_server_update_status", `{}`, `"succeeded"`},
	}

	for _, tc := range calls {
		t.Run(tc.name, func(t *testing.T) {
			req := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + tc.name + `","arguments":` + tc.args + `}}`
			respBytes, isNotif, _, _, parseErr := srv.HandleMessage(context.Background(), []byte(req))
			if isNotif || parseErr {
				t.Fatalf("HandleMessage unexpected flags: isNotif=%v parseErr=%v", isNotif, parseErr)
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
