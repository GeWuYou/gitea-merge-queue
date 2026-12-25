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
	cliParityUserID    = "0195b4e2-3d9a-7000-8000-000000000301"
	cliParitySessionID = "0195b4e2-3d9a-7000-8000-000000000302"
	cliParityPasskeyID = "0195b4e2-3d9a-7000-8000-000000000303"
	cliParityAuditID   = "0195b4e2-3d9a-7000-8000-000000000304"
	cliParityEventID   = "0195b4e2-3d9a-7000-8000-000000000305"
)

func newCLIParityTestServer(t *testing.T, now time.Time) *httptest.Server {
	t.Helper()
	routes := map[string]http.HandlerFunc{}
	registerCLIParityAccessRoutes(t, routes, now)
	registerCLIParitySystemRoutes(routes, now)
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h, ok := routes[r.Method+" "+r.URL.Path]; ok {
			h(w, r)
			return
		}
		http.NotFound(w, r)
	}))
}

func registerCLIParityAccessRoutes(t *testing.T, routes map[string]http.HandlerFunc, now time.Time) {
	nextCur := "cur_next_1"
	routes["GET /api/v1/events"] = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("cursor") != "cur_0" {
			t.Errorf("events missing cursor=cur_0, got %s", r.URL.RawQuery)
		}
		_ = json.NewEncoder(w).Encode(generated.AuditEventListResponse{
			Events:     []generated.AuditEvent{{ID: cliParityEventID, RepoFullName: "acme/app", PrNumber: 12, Kind: "merged", Message: "merged ok", CreatedAt: now}},
			Total:      2,
			NextCursor: &nextCur,
		})
	}
	routes["GET /api/v1/audit-logs"] = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("category") != "access" || r.URL.Query().Get("cursor") != "au_0" {
			t.Errorf("audit missing expected params: %s", r.URL.RawQuery)
		}
		_ = json.NewEncoder(w).Encode(generated.SecurityAuditListResponse{
			Items:      []generated.SecurityAuditLog{{ID: cliParityAuditID, Category: generated.SecurityAuditCategoryAccess, Action: "role_updated", Result: generated.SecurityAuditResultSuccess, ActorType: generated.SecurityAuditActorTypeUser, Summary: "role changed", CreatedAt: now}},
			Total:      1,
			Limit:      50,
			NextCursor: &nextCur,
		})
	}
	routes["GET /api/v1/queues/acme/app"] = func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(generated.RepoQueueView{RepoFullName: "acme/app", PoolName: "default", EnrollmentMode: "label"})
	}
	routes["GET /api/v1/runners"] = func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(generated.RunnerTopologyResponse{
			ProbeScope:       generated.RunnerProbeScopeAdmin,
			ObservedAt:       now,
			OnlineCount:      1,
			WaitingJobsTotal: 2,
			RunningJobsTotal: 1,
			MaxWaitSec:       45,
			Runners:          []generated.ForgeRunnerView{{ID: 1, Name: "host-a", Scope: "admin", Labels: []string{"ci-general"}, Status: "online", Online: true, Busy: true}},
			LabelBacklogs:    []generated.RunnerLabelBacklog{{Label: "ci-general", OnlineRunners: 1, BusyRunners: 1, WaitingJobs: 2, RunningJobs: 1, MaxWaitSec: 45}},
			RepoBacklogs:     []generated.RunnerRepoBacklog{{RepoFullName: "acme/app", WaitingJobs: 2, RunningJobs: 1, MaxWaitSec: 45}},
		})
	}
	routes["POST /api/v1/queues/acme/app/items/12/rerun-failed"] = func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(generated.ActionResult{Ok: true, Message: "failed CI jobs rerun triggered"})
	}
	routes["GET /api/v1/queues/history"] = func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(generated.QueueHistoryResponse{
			Items: []generated.QueueHistoryItem{{
				ID:            cliParityEventID,
				RepoFullName:  "acme/app",
				PrNumber:      12,
				Title:         "Parity PR",
				State:         generated.QueueStateMERGED,
				MergedByQueue: true,
			}},
			Total: 1,
		})
	}
	routes["GET /api/v1/queues/acme/app/items/12/diagnostics"] = func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(generated.QueueItemDiagnostics{
			AttemptID:    cliParityEventID,
			RepoFullName: "acme/app",
			PrNumber:     12,
			State:        generated.QueueStateMERGED,
			Reason:       generated.QueueDiagnosticReasonMerged,
			NextAction:   generated.None,
		})
	}
	routes["GET /api/v1/users"] = func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(generated.UserListResponse{
			Users: []generated.UserProfile{{ID: cliParityUserID, Username: "alice", Role: generated.UserRoleViewer, Source: "gitea"}},
		})
	}
	routes["PATCH /api/v1/users/"+cliParityUserID] = func(w http.ResponseWriter, r *http.Request) {
		var req generated.UpdateUserRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		_ = json.NewEncoder(w).Encode(generated.UserProfile{ID: cliParityUserID, Username: "alice", Role: generated.UserRole(req.Role), Disabled: req.Disabled})
	}
	routes["GET /api/v1/auth/sessions"] = func(w http.ResponseWriter, _ *http.Request) {
		kind := generated.Cli
		_ = json.NewEncoder(w).Encode(generated.AuthSessionListResponse{
			Sessions: []generated.AuthSessionView{{FamilyID: cliParitySessionID, UserID: cliParityUserID, Username: "alice", IP: "10.0.0.1", SessionKind: &kind, ExpiresAt: now}},
		})
	}
	routes["DELETE /api/v1/auth/sessions/"+cliParitySessionID] = func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(generated.ActionResult{Ok: true, Message: "session family revoked"})
	}
	routes["PATCH /api/v1/auth/passkeys/"+cliParityPasskeyID] = func(w http.ResponseWriter, r *http.Request) {
		var req generated.RenamePasskeyRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		_ = json.NewEncoder(w).Encode(generated.PasskeyView{ID: cliParityPasskeyID, Name: req.Name, Username: "alice"})
	}
}

func registerCLIParitySystemRoutes(routes map[string]http.HandlerFunc, now time.Time) {
	routes["GET /api/v1/system/settings"] = func(w http.ResponseWriter, _ *http.Request) {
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
	}
	routes["PUT /api/v1/system/settings"] = func(w http.ResponseWriter, r *http.Request) {
		var req generated.SystemSettingsUpdateRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		_ = json.NewEncoder(w).Encode(generated.SystemSettingsResponse{
			Version: 3,
			Settings: generated.SystemSettings{
				LogLevel:      req.Settings.LogLevel,
				UpdateChannel: req.Settings.UpdateChannel,
			},
		})
	}
	routes["POST /api/v1/system/settings/probe-forge"] = func(w http.ResponseWriter, _ *http.Request) {
		msg := "connected"
		_ = json.NewEncoder(w).Encode(generated.ForgeProbeResponse{Ok: true, ForgeType: "gitea", LatencyMs: 8, Message: &msg})
	}
	routes["POST /api/v1/system/settings/backup"] = func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(generated.SystemBackupResponse{Filename: "mergerail-backup.db", SizeBytes: 2048, CreatedAt: now})
	}
	routes["POST /api/v1/system/settings/notify/test"] = func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(generated.NotifyTestResponse{Ok: true, StatusCode: 200, LatencyMs: 11})
	}
	routes["GET /api/v1/system/update"] = func(w http.ResponseWriter, _ *http.Request) {
		execVer := "v0.9.0"
		execDrift := true
		_ = json.NewEncoder(w).Encode(generated.UpdateInfoResponse{
			CurrentVersion:            "v1.0.0",
			GitCommit:                 "abc",
			Channel:                   generated.UpdateInfoResponseChannelStable,
			ExecutorMode:              generated.UpdateExecutorModeSidecar,
			ExecutorVersion:           &execVer,
			ExecutorUpdateRecommended: &execDrift,
		})
	}
	routes["POST /api/v1/system/update/check"] = func(w http.ResponseWriter, _ *http.Request) {
		tag := "v1.3.0"
		_ = json.NewEncoder(w).Encode(generated.UpdateInfoResponse{CurrentVersion: "v1.0.0", LatestTag: &tag, UpdateAvailable: true})
	}
	routes["POST /api/v1/system/update/apply"] = func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(generated.UpdateOperationStatus{OperationID: "op-42", State: generated.UpdateOperationStatePulling, FromVersion: "v1.0.0", TargetVersion: "v1.3.0", Message: "pulling"})
	}
	routes["GET /api/v1/system/update/status"] = func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(generated.UpdateOperationStatus{OperationID: "op-42", State: generated.UpdateOperationStateSucceeded, Progress: 100, FromVersion: "v1.0.0", TargetVersion: "v1.3.0", Message: "done"})
	}
	routes["GET /api/v1/policies/global"] = func(w http.ResponseWriter, _ *http.Request) {
		prCmd := true
		skipCI := false
		bots := []string{}
		weights := map[string]int{}
		_ = json.NewEncoder(w).Encode(generated.GlobalPolicy{
			Version: 1, Enabled: true, EnrollmentMode: generated.EnrollmentMode("auto_ready"),
			PrCommandsEnabled: &prCmd, AutoReadySkipFailedCi: &skipCI,
			BotAuthors: &bots, AuthorPriorityWeights: &weights,
		})
	}
	routes["PUT /api/v1/policies/global"] = func(w http.ResponseWriter, r *http.Request) {
		var p generated.GlobalPolicy
		_ = json.NewDecoder(r.Body).Decode(&p)
		p.Version++
		_ = json.NewEncoder(w).Encode(p)
	}
	routes["GET /api/v1/policies/repos"] = func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(generated.RepoOverrideListResponse{Overrides: []generated.RepoOverride{}})
	}
	routes["PUT /api/v1/policies/repos/acme/app"] = func(w http.ResponseWriter, r *http.Request) {
		var ov generated.RepoOverride
		_ = json.NewDecoder(r.Body).Decode(&ov)
		_ = json.NewEncoder(w).Encode(ov)
	}
}

func TestCLIParityCommandsJSONAndHuman(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	srv := newCLIParityTestServer(t, now)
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
		{"audit list json", []string{"audit", "list", "--category", "access", "--cursor", "au_0", "--json"}, cliParityAuditID},
		{"queues list single repo", []string{"queues", "list", "--repo", "acme/app", "--json"}, `"repo_full_name": "acme/app"`},
		{"runners list human", []string{"runners", "list"}, "host-a"},
		{"runners list json", []string{"runners", "list", "--json"}, `"probe_scope": "admin"`},
		{"queues rerun-failed", []string{"queues", "rerun-failed", "acme/app", "12", "--json"}, `"failed CI jobs rerun triggered"`},
		{"queues wait", []string{"queues", "wait", "acme/app", "12", "--json"}, `"state": "MERGED"`},
		{"users list", []string{"users", "list"}, "alice"},
		{"users update", []string{"users", "update", cliParityUserID, "--role", "operator", "--json"}, `"role": "operator"`},
		{"sessions list", []string{"sessions", "list"}, cliParitySessionID},
		{"sessions revoke", []string{"sessions", "revoke", cliParitySessionID, "--json"}, `"ok": true`},
		{"passkeys rename", []string{"passkeys", "rename", cliParityPasskeyID, "--name", "Office Key", "--json"}, `"Office Key"`},
		{"settings get", []string{"settings", "get"}, "System Settings v2"},
		{"settings set", []string{"settings", "set", "--log-level", "debug", "--json"}, `"log_level": "debug"`},
		{"settings probe-forge", []string{"settings", "probe-forge", "--json"}, `"latency_ms": 8`},
		{"settings backup", []string{"settings", "backup"}, "mergerail-backup.db"},
		{"settings notify-test", []string{"settings", "notify-test", "--json"}, `"status_code": 200`},
		{"server-update info", []string{"server-update", "info"}, "Server v1.0.0"},
		{"server-update info sidecar drift", []string{"server-update", "info"}, "executor_version=v0.9.0 [update recommended:"},
		{"server-update check", []string{"server-update", "check", "--json"}, `"v1.3.0"`},
		{"server-update apply", []string{"server-update", "apply", "--target-version", "v1.3.0", "--json"}, `"op-42"`},
		{"server-update status", []string{"server-update", "status"}, "state=succeeded"},
		{"policy set hygiene and commands", []string{"policy", "set", "--auto-ready-skip-failed-ci", "true", "--pr-commands-enabled", "false", "--bot-authors", "renovate[bot],dependabot[bot]", "--author-priority-weights", "renovate[bot]=95,release-bot=10", "--json"}, `"auto_ready_skip_failed_ci": true`},
		{"policy repo set hygiene and commands", []string{"policy", "repo", "set", "acme/app", "--auto-ready-skip-failed-ci", "true", "--pr-commands-enabled", "true", "--bot-authors", "renovate[bot]", "--author-priority-weights", "renovate[bot]=90", "--json"}, `"renovate[bot]": 90`},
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
		for _, wantCmd := range []string{"audit", "users", "sessions", "settings", "server-update", "naming", "runners", "wait"} {
			if !strings.Contains(stdout.String(), wantCmd) {
				t.Fatalf("completion %s missing command %q", shell, wantCmd)
			}
		}
	}
}
