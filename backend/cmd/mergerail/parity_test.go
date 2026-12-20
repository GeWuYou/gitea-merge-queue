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

func TestCLIParityCommandsJSONAndHuman(t *testing.T) {
	const (
		userID    = "0195b4e2-3d9a-7000-8000-000000000301"
		sessionID = "0195b4e2-3d9a-7000-8000-000000000302"
		passkeyID = "0195b4e2-3d9a-7000-8000-000000000303"
		auditID   = "0195b4e2-3d9a-7000-8000-000000000304"
		eventID   = "0195b4e2-3d9a-7000-8000-000000000305"
	)

	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	nextCur := "cur_next_1"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/events":
			if r.URL.Query().Get("cursor") != "cur_0" {
				t.Errorf("events missing cursor=cur_0, got %s", r.URL.RawQuery)
			}
			_ = json.NewEncoder(w).Encode(generated.AuditEventListResponse{
				Events:     []generated.AuditEvent{{ID: eventID, RepoFullName: "acme/app", PrNumber: 12, Kind: "merged", Message: "merged ok", CreatedAt: now}},
				Total:      2,
				NextCursor: &nextCur,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/audit-logs":
			if r.URL.Query().Get("category") != "access" || r.URL.Query().Get("cursor") != "au_0" {
				t.Errorf("audit missing expected params: %s", r.URL.RawQuery)
			}
			_ = json.NewEncoder(w).Encode(generated.SecurityAuditListResponse{
				Items:      []generated.SecurityAuditLog{{ID: auditID, Category: generated.SecurityAuditCategoryAccess, Action: "role_updated", Result: generated.SecurityAuditResultSuccess, ActorType: generated.SecurityAuditActorTypeUser, Summary: "role changed", CreatedAt: now}},
				Total:      1,
				Limit:      50,
				NextCursor: &nextCur,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/queues/acme/app":
			_ = json.NewEncoder(w).Encode(generated.RepoQueueView{RepoFullName: "acme/app", PoolName: "default", EnrollmentMode: "label"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/users":
			_ = json.NewEncoder(w).Encode(generated.UserListResponse{
				Users: []generated.UserProfile{{ID: userID, Username: "alice", Role: generated.UserRoleViewer, Source: "gitea"}},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/users/"+userID:
			var req generated.UpdateUserRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			_ = json.NewEncoder(w).Encode(generated.UserProfile{ID: userID, Username: "alice", Role: req.Role, Disabled: req.Disabled})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/auth/sessions":
			kind := generated.Cli
			_ = json.NewEncoder(w).Encode(generated.AuthSessionListResponse{
				Sessions: []generated.AuthSessionView{{FamilyID: sessionID, UserID: userID, Username: "alice", IP: "10.0.0.1", SessionKind: &kind, ExpiresAt: now}},
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/auth/sessions/"+sessionID:
			_ = json.NewEncoder(w).Encode(generated.ActionResult{Ok: true, Message: "session family revoked"})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/auth/passkeys/"+passkeyID:
			var req generated.RenamePasskeyRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			_ = json.NewEncoder(w).Encode(generated.PasskeyView{ID: passkeyID, Name: req.Name, Username: "alice"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/system/settings":
			_ = json.NewEncoder(w).Encode(generated.SystemSettingsResponse{
				Version:   2,
				AuthMode:  generated.SystemSettingsResponseAuthModeAdminToken,
				ForgeType: "gitea",
				ForgeURL:  "https://forge.example",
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
				},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/system/settings":
			var req generated.SystemSettingsUpdateRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			_ = json.NewEncoder(w).Encode(generated.SystemSettingsResponse{
				Version: 3,
				Settings: generated.SystemSettings{
					LogLevel:      req.Settings.LogLevel,
					UpdateChannel: req.Settings.UpdateChannel,
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/system/settings/probe-forge":
			msg := "connected"
			_ = json.NewEncoder(w).Encode(generated.ForgeProbeResponse{Ok: true, ForgeType: "gitea", LatencyMs: 8, Message: &msg})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/system/settings/backup":
			_ = json.NewEncoder(w).Encode(generated.SystemBackupResponse{Filename: "mergerail-backup.db", SizeBytes: 2048, CreatedAt: now})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/system/settings/notify/test":
			_ = json.NewEncoder(w).Encode(generated.NotifyTestResponse{Ok: true, StatusCode: 200, LatencyMs: 11})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/system/update":
			_ = json.NewEncoder(w).Encode(generated.UpdateInfoResponse{CurrentVersion: "v1.0.0", GitCommit: "abc", Channel: generated.UpdateInfoResponseChannelStable, ExecutorMode: generated.UpdateExecutorModeSidecar})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/system/update/check":
			tag := "v1.3.0"
			_ = json.NewEncoder(w).Encode(generated.UpdateInfoResponse{CurrentVersion: "v1.0.0", LatestTag: &tag, UpdateAvailable: true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/system/update/apply":
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(generated.UpdateOperationStatus{OperationID: "op-42", State: generated.Pulling, FromVersion: "v1.0.0", TargetVersion: "v1.3.0", Message: "pulling"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/system/update/status":
			_ = json.NewEncoder(w).Encode(generated.UpdateOperationStatus{OperationID: "op-42", State: generated.Succeeded, Progress: 100, FromVersion: "v1.0.0", TargetVersion: "v1.3.0", Message: "done"})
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
		{"events cursor human", []string{"events", "--cursor", "cur_0"}, "Next cursor: cur_next_1"},
		{"events cursor json", []string{"events", "--cursor", "cur_0", "--json"}, `"next_cursor": "cur_next_1"`},
		{"audit list human", []string{"audit", "list", "--category", "access", "--cursor", "au_0"}, "role changed"},
		{"audit list json", []string{"audit", "list", "--category", "access", "--cursor", "au_0", "--json"}, auditID},
		{"queues list single repo", []string{"queues", "list", "--repo", "acme/app", "--json"}, `"repo_full_name": "acme/app"`},
		{"users list", []string{"users", "list"}, "alice"},
		{"users update", []string{"users", "update", userID, "--role", "operator", "--json"}, `"role": "operator"`},
		{"sessions list", []string{"sessions", "list"}, sessionID},
		{"sessions revoke", []string{"sessions", "revoke", sessionID, "--json"}, `"ok": true`},
		{"passkeys rename", []string{"passkeys", "rename", passkeyID, "--name", "Office Key", "--json"}, `"Office Key"`},
		{"settings get", []string{"settings", "get"}, "System Settings v2"},
		{"settings set", []string{"settings", "set", "--log-level", "debug", "--json"}, `"log_level": "debug"`},
		{"settings probe-forge", []string{"settings", "probe-forge", "--json"}, `"latency_ms": 8`},
		{"settings backup", []string{"settings", "backup"}, "mergerail-backup.db"},
		{"settings notify-test", []string{"settings", "notify-test", "--json"}, `"status_code": 200`},
		{"server-update info", []string{"server-update", "info"}, "Server v1.0.0"},
		{"server-update check", []string{"server-update", "check", "--json"}, `"v1.3.0"`},
		{"server-update apply", []string{"server-update", "apply", "--target-version", "v1.3.0", "--json"}, `"op-42"`},
		{"server-update status", []string{"server-update", "status"}, "state=succeeded"},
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

	// Verify completions include all new root commands.
	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		var stdout, stderr bytes.Buffer
		if err := run(context.Background(), []string{"completion", shell}, &stdout, &stderr); err != nil {
			t.Fatalf("completion %s failed: %v", shell, err)
		}
		for _, wantCmd := range []string{"audit", "users", "sessions", "settings", "server-update", "naming"} {
			if !strings.Contains(stdout.String(), wantCmd) {
				t.Fatalf("completion %s missing command %q", shell, wantCmd)
			}
		}
	}
}
