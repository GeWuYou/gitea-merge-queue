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
	wave3CTokenID        = "0195b4e2-3d9a-7000-8000-000000000801"
	wave3CRotatedTokenID = "0195b4e2-3d9a-7000-8000-000000000802"
)

func newCLIWave3CTestServer(now time.Time) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/analytics/flaky-jobs":
			_ = json.NewEncoder(w).Encode(generated.FlakyJobsResponse{
				Window:      "7d",
				GeneratedAt: now,
				Jobs: []generated.FlakyJobStat{{
					JobName: "e2e (ubuntu)", RepoFullName: "acme/app", RetryCount: 3, FailedCount: 2, SuggestedGlob: "e2e (*)", LastSeenAt: now,
				}},
			})
		case "POST /api/v1/policies/simulate":
			var req generated.PolicySimulateRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			_ = json.NewEncoder(w).Encode(generated.PolicySimulationResponse{
				RepoFullName: req.Repo, BaseBranch: "main", OpenPrsEvaluated: 2,
				BatchPreview: []generated.PolicySimulationBatch{{BaseBranch: "main", CandidateKind: generated.PolicySimulationBatchCandidateKindBatch, MemberPrs: []int{1, 2}}},
			})
		case "GET /api/v1/webhooks/deliveries":
			repo := "acme/app"
			hasPayload := true
			_ = json.NewEncoder(w).Encode(generated.WebhookDeliveryListResponse{
				Deliveries: []generated.WebhookDeliverySummary{{ID: 42, RepoFullName: &repo, Event: "pull_request", Outcome: "failed", HasPayload: &hasPayload, CreatedAt: now}},
				Total:      1,
			})
		case "GET /api/v1/webhooks/deliveries/42":
			repo := "acme/app"
			payload := `{"action":"opened"}`
			_ = json.NewEncoder(w).Encode(generated.WebhookDeliveryDetail{ID: 42, RepoFullName: &repo, Event: "pull_request", Outcome: "failed", PayloadJSON: &payload, CreatedAt: now})
		case "POST /api/v1/webhooks/deliveries/42/replay":
			_ = json.NewEncoder(w).Encode(generated.ActionResult{Ok: true, Message: "webhook delivery #42 replayed"})
		case "POST /api/v1/auth/tokens":
			var req generated.CreateAPITokenRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(generated.CreateAPITokenResponse{
				Token: generated.APITokenView{ID: wave3CTokenID, Name: req.Name, Role: req.Role, AllowedRepos: req.AllowedRepos}, PlainToken: "mrk_scoped_plain",
			})
		case "POST /api/v1/auth/tokens/" + wave3CTokenID + "/rotate":
			_ = json.NewEncoder(w).Encode(generated.CreateAPITokenResponse{
				Token: generated.APITokenView{ID: wave3CRotatedTokenID, Name: "ci-bot", Role: generated.UserRoleOperator}, PlainToken: "mrk_rotated_plain",
			})
		case "GET /api/v1/system/backups":
			_ = json.NewEncoder(w).Encode(generated.SystemBackupListResponse{
				BackupDir: "/data/backups",
				Backups:   []generated.SystemBackupItem{{Name: "mergerail-backup-20261226.db", Kind: generated.SystemBackupItemKindManual, SizeBytes: 4096, QuickCheck: generated.SystemBackupItemQuickCheckOk, ModifiedAt: now}},
			})
		case "POST /api/v1/diagnostics/bundle":
			_ = json.NewEncoder(w).Encode(generated.DiagnosticsBundleResponse{Version: "v1.9.0", Window: "7d", Redacted: true, GeneratedAt: now})
		case "GET /api/v1/policies/global":
			_ = json.NewEncoder(w).Encode(generated.GlobalPolicy{Version: 1, Enabled: true})
		case "PUT /api/v1/policies/global":
			var gp generated.GlobalPolicy
			_ = json.NewDecoder(r.Body).Decode(&gp)
			gp.Version++
			_ = json.NewEncoder(w).Encode(gp)
		case "GET /api/v1/policies/repos":
			_ = json.NewEncoder(w).Encode(generated.RepoOverrideListResponse{Overrides: []generated.RepoOverride{}})
		case "PUT /api/v1/policies/repos/acme/app":
			var ov generated.RepoOverride
			_ = json.NewDecoder(r.Body).Decode(&ov)
			_ = json.NewEncoder(w).Encode(ov)
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestCLIWave3CCommandsAndCompletions(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	srv := newCLIWave3CTestServer(now)
	defer srv.Close()

	base := []string{"--url", srv.URL, "--token", "mrk_test"}
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"analytics flaky-jobs human", []string{"analytics", "flaky-jobs", "--window", "7d", "--repo", "acme/app", "--limit", "10"}, `e2e (*)`},
		{"analytics flaky-jobs json", []string{"analytics", "flaky-jobs", "--json"}, `"retry_count": 3`},
		{"policy simulate human", []string{"policy", "simulate", "acme/app", "--base-branch", "main", "--draft-json", `{"batch_enabled":true}`}, "Policy Simulation for acme/app"},
		{"policy simulate json", []string{"policy", "simulate", "acme/app", "--json"}, `"open_prs_evaluated": 2`},
		{"webhooks list human", []string{"webhooks", "list", "--repo", "acme/app", "--outcome", "failed"}, "#42"},
		{"webhooks get human", []string{"webhooks", "get", "42"}, `"action":"opened"`},
		{"webhooks replay json", []string{"webhooks", "replay", "42", "--json"}, `"webhook delivery #42 replayed"`},
		{"tokens create allowed-repos", []string{"tokens", "create", "--name", "scoped", "--role", "operator", "--allowed-repos", "acme/*", "--json"}, `"acme/*"`},
		{"tokens rotate", []string{"tokens", "rotate", wave3CTokenID}, "mrk_rotated_plain"},
		{"auth tokens rotate alias", []string{"auth", "tokens", "rotate", wave3CTokenID, "--json"}, `"mrk_rotated_plain"`},
		{"system backups human", []string{"system", "backups", "--verify"}, "mergerail-backup-20261226.db"},
		{"settings backups alias", []string{"settings", "backups", "--verify", "--json"}, `"/data/backups"`},
		{"diagnose bundle human", []string{"diagnose", "bundle", "--window", "7d", "--repo", "acme/app"}, "redacted=true"},
		{"policy set preempt-on-urgent", []string{"policy", "set", "--preempt-on-urgent", "true", "--json"}, `"preempt_on_urgent": true`},
		{"policy repo set preempt-on-urgent", []string{"policy", "repo", "set", "acme/app", "--preempt-on-urgent", "true", "--json"}, `"preempt_on_urgent": true`},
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
		for _, want := range []string{"webhooks", "system", "flaky-jobs", "simulate", "rotate", "backups", "bundle"} {
			if !strings.Contains(stdout.String(), want) {
				t.Fatalf("completion %s missing %q", shell, want)
			}
		}
	}
}
