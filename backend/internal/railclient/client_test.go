package railclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/GeWuYou/mergerail/internal/api/generated"
)

func TestClientRequestsAndCASPolicyPatch(t *testing.T) {
	var putCount atomic.Int32
	var gotAuth string
	var gotRetryPath string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/diagnostics/brief":
			_ = json.NewEncoder(w).Encode(generated.DiagnosticBriefResponse{
				Version:   "v0.7.0",
				BotLogin:  "merge-queue-bot",
				ForgeType: "gitea",
				ForgeURL:  "https://forge.example.com",
				Window:    "7d",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/policies/global":
			v := int(putCount.Load()) + 1
			_ = json.NewEncoder(w).Encode(generated.GlobalPolicy{
				Version:        v,
				Enabled:        true,
				EnrollmentMode: generated.EnrollmentMode("auto_ready"),
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/policies/global":
			n := putCount.Add(1)
			if n == 1 {
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(generated.ErrorResponse{Code: "version_conflict", Message: "stale version"})
				return
			}
			var body generated.GlobalPolicy
			_ = json.NewDecoder(r.Body).Decode(&body)
			body.Version++
			_ = json.NewEncoder(w).Encode(body)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/repos/acme/app/link":
			_ = json.NewEncoder(w).Encode(generated.LinkRepoResponse{Ok: true, RepoFullName: "acme/app", Managed: true})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/repos/acme/app/link":
			_ = json.NewEncoder(w).Encode(generated.ActionResult{Ok: true, Message: "unlinked"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/queues/acme/app/items/42/retry":
			gotRetryPath = r.URL.Path
			_ = json.NewEncoder(w).Encode(generated.ActionResult{Ok: true, Message: "retried"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cli := New(srv.URL, "mrk_test_token_123", srv.Client())
	ctx := context.Background()

	brief, err := cli.DiagnosticBrief(ctx, "7d", "")
	if err != nil {
		t.Fatalf("DiagnosticBrief: %v", err)
	}
	if brief.Version != "v0.7.0" || gotAuth != "Bearer mrk_test_token_123" {
		t.Fatalf("unexpected brief=%+v auth=%q", brief, gotAuth)
	}

	batchOn := true
	maxSz := 3
	saved, err := cli.PatchGlobalPolicy(ctx, PolicyPatch{BatchEnabled: &batchOn, BatchMaxSize: &maxSz})
	if err != nil {
		t.Fatalf("PatchGlobalPolicy: %v", err)
	}
	if putCount.Load() != 2 || saved.BatchEnabled == nil || !*saved.BatchEnabled || saved.BatchMaxSize == nil || *saved.BatchMaxSize != 3 {
		t.Fatalf("expected CAS retry success, putCount=%d saved=%+v", putCount.Load(), saved)
	}

	linkRes, err := cli.LinkRepo(ctx, "acme", "app", generated.LinkRepoRequest{})
	if err != nil || !linkRes.Managed {
		t.Fatalf("LinkRepo: %+v err=%v", linkRes, err)
	}
	if _, err := cli.UnlinkRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("UnlinkRepo: %v", err)
	}
	if _, err := cli.RetryPR(ctx, "acme", "app", 42); err != nil || gotRetryPath != "/api/v1/queues/acme/app/items/42/retry" {
		t.Fatalf("RetryPR: path=%q err=%v", gotRetryPath, err)
	}
}

func TestConfigSaveLoadPermissions(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)

	if err := SaveConfig(Config{URL: "https://mq.example.com/", Token: "mrk_sample"}); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	p := filepath.Join(tmp, "mergerail", "config.json")
	info, err := os.Stat(p)
	if err != nil {
		t.Fatalf("stat config: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions, got %o", info.Mode().Perm())
	}
	cfg, err := LoadConfig()
	if err != nil || cfg.URL != "https://mq.example.com" || cfg.Token != "mrk_sample" {
		t.Fatalf("unexpected loaded config: %+v err=%v", cfg, err)
	}
	if err := DeleteConfig(); err != nil {
		t.Fatalf("DeleteConfig: %v", err)
	}
}

func TestRepoOverrideAndPasskeyClientMethods(t *testing.T) {
	existingTimeout := 40
	existingMerge := "merge"
	var lastPut generated.RepoOverride
	var deletedPasskey bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/policies/repos":
			_ = json.NewEncoder(w).Encode(generated.RepoOverrideListResponse{
				Overrides: []generated.RepoOverride{{
					RepoFullName: "acme/app",
					MergeMethod:  &existingMerge,
					CiTimeoutMin: &existingTimeout,
				}},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/policies/repos/acme/app":
			_ = json.NewDecoder(r.Body).Decode(&lastPut)
			_ = json.NewEncoder(w).Encode(lastPut)
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/policies/repos/acme/app":
			_ = json.NewEncoder(w).Encode(generated.ActionResult{Ok: true, Message: "deleted"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/auth/passkeys":
			_ = json.NewEncoder(w).Encode(generated.PasskeyListResponse{
				Passkeys: []generated.PasskeyView{{ID: 3, Name: "MacBook", Username: "alice", BackupState: true, Transports: []string{"internal"}}},
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/auth/passkeys/3":
			deletedPasskey = true
			_ = json.NewEncoder(w).Encode(generated.ActionResult{Ok: true, Message: "passkey deleted"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cli := New(srv.URL, "mrk_test", srv.Client())
	ctx := context.Background()

	newTimeout := 35
	delBranch := "true"
	saved, err := cli.PatchRepoOverride(ctx, "acme", "app", RepoOverridePatch{
		CITimeoutMin:           &newTimeout,
		DeleteBranchAfterMerge: &delBranch,
	})
	if err != nil {
		t.Fatalf("PatchRepoOverride: %v", err)
	}
	if saved.MergeMethod == nil || *saved.MergeMethod != "merge" || saved.CiTimeoutMin == nil || *saved.CiTimeoutMin != 35 {
		t.Fatalf("expected existing merge_method preserved and ci_timeout_min updated to 35, got %+v", saved)
	}
	if _, err := cli.DeleteRepoOverride(ctx, "acme", "app"); err != nil {
		t.Fatalf("DeleteRepoOverride: %v", err)
	}

	pks, err := cli.ListPasskeys(ctx)
	if err != nil || len(pks.Passkeys) != 1 || pks.Passkeys[0].Name != "MacBook" {
		t.Fatalf("ListPasskeys: %+v err=%v", pks, err)
	}
	if _, err := cli.DeletePasskey(ctx, 3); err != nil || !deletedPasskey {
		t.Fatalf("DeletePasskey: deleted=%v err=%v", deletedPasskey, err)
	}
}
