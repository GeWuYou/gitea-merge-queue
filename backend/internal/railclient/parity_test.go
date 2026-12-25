package railclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
)

const (
	parityUserID    = "0195b4e2-3d9a-7000-8000-000000000101"
	paritySessionID = "0195b4e2-3d9a-7000-8000-000000000102"
	parityPasskeyID = "0195b4e2-3d9a-7000-8000-000000000103"
	parityAuditID   = "0195b4e2-3d9a-7000-8000-000000000104"
	parityEventID   = "0195b4e2-3d9a-7000-8000-000000000105"
)

func newAccessAuditTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/events":
			if r.URL.Query().Get("cursor") != "cur_ev_1" || r.URL.Query().Get("repo") != "acme/app" {
				t.Errorf("unexpected events query: %s", r.URL.RawQuery)
			}
			next := "cur_ev_2"
			_ = json.NewEncoder(w).Encode(generated.AuditEventListResponse{
				Events:     []generated.AuditEvent{{ID: parityEventID, RepoFullName: "acme/app", PrNumber: 7, Kind: "merged", Message: "ok", CreatedAt: time.Now().UTC()}},
				Total:      1,
				NextCursor: &next,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/audit-logs":
			q := r.URL.Query()
			if q.Get("category") != "access" || q.Get("result") != "success" || q.Get("cursor") != "cur_au_1" || q.Get("q") != "role" {
				t.Errorf("unexpected audit query: %s", r.URL.RawQuery)
			}
			_ = json.NewEncoder(w).Encode(generated.SecurityAuditListResponse{
				Items: []generated.SecurityAuditLog{{ID: parityAuditID, Category: generated.SecurityAuditCategoryAccess, Action: "role_updated", Result: generated.SecurityAuditResultSuccess, Summary: "updated"}},
				Total: 1,
				Limit: 20,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/users":
			_ = json.NewEncoder(w).Encode(generated.UserListResponse{
				Users: []generated.UserProfile{{ID: parityUserID, Username: "alice", Role: generated.UserRoleOperator}},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/users/"+parityUserID:
			var req generated.UpdateUserRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			_ = json.NewEncoder(w).Encode(generated.UserProfile{ID: parityUserID, Username: "alice", Role: generated.UserRole(req.Role), Disabled: req.Disabled})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/auth/sessions":
			_ = json.NewEncoder(w).Encode(generated.AuthSessionListResponse{
				Sessions: []generated.AuthSessionView{{FamilyID: paritySessionID, UserID: parityUserID, Username: "alice", IP: "127.0.0.1"}},
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/auth/sessions/"+paritySessionID:
			_ = json.NewEncoder(w).Encode(generated.ActionResult{Ok: true, Message: "session revoked"})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/auth/passkeys/"+parityPasskeyID:
			var req generated.RenamePasskeyRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			_ = json.NewEncoder(w).Encode(generated.PasskeyView{ID: parityPasskeyID, Name: req.Name, Username: "alice"})
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestClientAccessAuditAndEventsCursor(t *testing.T) {
	srv := newAccessAuditTestServer(t)
	defer srv.Close()

	cli := New(srv.URL, "mrk_test", srv.Client())
	ctx := context.Background()

	evRes, err := cli.ListEvents(ctx, "acme/app", "", 0, 10, 0, "cur_ev_1")
	if err != nil || len(evRes.Events) != 1 || evRes.NextCursor == nil || *evRes.NextCursor != "cur_ev_2" {
		t.Fatalf("ListEvents: res=%+v err=%v", evRes, err)
	}

	auRes, err := cli.ListSecurityAuditLogs(ctx, SecurityAuditQuery{
		Category: "access",
		Result:   "success",
		Query:    "role",
		Cursor:   "cur_au_1",
		Limit:    20,
	})
	if err != nil || len(auRes.Items) != 1 || auRes.Items[0].ID != parityAuditID {
		t.Fatalf("ListSecurityAuditLogs: res=%+v err=%v", auRes, err)
	}

	users, err := cli.ListUsers(ctx)
	if err != nil || len(users.Users) != 1 || users.Users[0].ID != parityUserID {
		t.Fatalf("ListUsers: res=%+v err=%v", users, err)
	}
	updUser, err := cli.UpdateUser(ctx, parityUserID, generated.UpdateUserRequest{Role: string(generated.UserRoleAdmin), Disabled: true})
	if err != nil || updUser.Role != generated.UserRoleAdmin || !updUser.Disabled {
		t.Fatalf("UpdateUser: res=%+v err=%v", updUser, err)
	}

	sessions, err := cli.ListAuthSessions(ctx)
	if err != nil || len(sessions.Sessions) != 1 || sessions.Sessions[0].FamilyID != paritySessionID {
		t.Fatalf("ListAuthSessions: res=%+v err=%v", sessions, err)
	}
	revSess, err := cli.RevokeAuthSession(ctx, paritySessionID)
	if err != nil || !revSess.Ok {
		t.Fatalf("RevokeAuthSession: res=%+v err=%v", revSess, err)
	}

	pk, err := cli.RenamePasskey(ctx, parityPasskeyID, "Work YubiKey")
	if err != nil || pk.Name != "Work YubiKey" {
		t.Fatalf("RenamePasskey: res=%+v err=%v", pk, err)
	}
}

func newSystemSettingsTestServer(putAttempts *atomic.Int32) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/system/settings":
			ver := 1
			if putAttempts.Load() > 0 {
				ver = 2
			}
			_ = json.NewEncoder(w).Encode(generated.SystemSettingsResponse{
				Version:   ver,
				ForgeType: "gitea",
				Settings: generated.SystemSettings{
					AccessTokenTTLMin:          15,
					RefreshTokenTTLDays:        14,
					CliRefreshTokenTTLDays:     30,
					DefaultOauthRole:           generated.UserRoleViewer,
					LogLevel:                   generated.SystemLogLevelInfo,
					WebhookRetentionDays:       30,
					AuditRetentionDays:         90,
					SecurityAuditRetentionDays: 180,
					UpdateChannel:              generated.SystemUpdateChannelStable,
					NotifyEvents:               []generated.NotifyEventType{generated.PrEjected},
				},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/system/settings":
			if putAttempts.Add(1) == 1 {
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(generated.ErrorResponse{Code: "version_conflict", Message: "conflict"})
				return
			}
			var req generated.SystemSettingsUpdateRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			_ = json.NewEncoder(w).Encode(generated.SystemSettingsResponse{
				Version: req.ExpectedVersion + 1,
				Settings: generated.SystemSettings{
					LogLevel:      req.Settings.LogLevel,
					UpdateChannel: req.Settings.UpdateChannel,
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/system/settings/probe-forge":
			_ = json.NewEncoder(w).Encode(generated.ForgeProbeResponse{Ok: true, ForgeType: "gitea", LatencyMs: 12})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/system/settings/backup":
			_ = json.NewEncoder(w).Encode(generated.SystemBackupResponse{Filename: "mergerail-backup.db", SizeBytes: 4096})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/system/settings/notify/test":
			_ = json.NewEncoder(w).Encode(generated.NotifyTestResponse{Ok: true, StatusCode: 200, LatencyMs: 30})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/system/update":
			_ = json.NewEncoder(w).Encode(generated.UpdateInfoResponse{CurrentVersion: "v1.0.0", UpdateAvailable: true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/system/update/check":
			tag := "v1.1.0"
			_ = json.NewEncoder(w).Encode(generated.UpdateInfoResponse{CurrentVersion: "v1.0.0", LatestTag: &tag, UpdateAvailable: true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/system/update/apply":
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(generated.UpdateOperationStatus{OperationID: "op-1", State: generated.UpdateOperationStatePulling, TargetVersion: "v1.1.0"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/system/update/status":
			_ = json.NewEncoder(w).Encode(generated.UpdateOperationStatus{OperationID: "op-1", State: generated.UpdateOperationStateSucceeded, Progress: 100})
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestClientSystemSettingsCASAndServerUpdate(t *testing.T) {
	var putAttempts atomic.Int32
	srv := newSystemSettingsTestServer(&putAttempts)
	defer srv.Close()

	cli := New(srv.URL, "mrk_test", srv.Client())
	ctx := context.Background()

	lvl := "debug"
	saved, err := cli.PatchSystemSettings(ctx, SystemSettingsPatch{LogLevel: &lvl})
	if err != nil || saved.Version != 3 || saved.Settings.LogLevel != generated.SystemLogLevelDebug {
		t.Fatalf("PatchSystemSettings CAS retry failed: res=%+v err=%v", saved, err)
	}
	if putAttempts.Load() != 2 {
		t.Fatalf("expected 2 PUT attempts for CAS retry, got %d", putAttempts.Load())
	}

	if probe, err := cli.ProbeForgeConnection(ctx); err != nil || !probe.Ok {
		t.Fatalf("ProbeForgeConnection: %+v err=%v", probe, err)
	}
	if bkp, err := cli.CreateSystemBackup(ctx); err != nil || bkp.Filename != "mergerail-backup.db" {
		t.Fatalf("CreateSystemBackup: %+v err=%v", bkp, err)
	}
	if nt, err := cli.SendTestNotification(ctx); err != nil || !nt.Ok {
		t.Fatalf("SendTestNotification: %+v err=%v", nt, err)
	}
	if info, err := cli.GetSystemUpdate(ctx); err != nil || !info.UpdateAvailable {
		t.Fatalf("GetSystemUpdate: %+v err=%v", info, err)
	}
	if chk, err := cli.CheckSystemUpdate(ctx); err != nil || chk.LatestTag == nil || *chk.LatestTag != "v1.1.0" {
		t.Fatalf("CheckSystemUpdate: %+v err=%v", chk, err)
	}
	target := "v1.1.0"
	if op, err := cli.ApplySystemUpdate(ctx, generated.ApplyUpdateRequest{TargetVersion: &target}); err != nil || op.State != generated.UpdateOperationStatePulling {
		t.Fatalf("ApplySystemUpdate: %+v err=%v", op, err)
	}
	if st, err := cli.GetSystemUpdateStatus(ctx); err != nil || st.State != generated.UpdateOperationStateSucceeded {
		t.Fatalf("GetSystemUpdateStatus: %+v err=%v", st, err)
	}
}
