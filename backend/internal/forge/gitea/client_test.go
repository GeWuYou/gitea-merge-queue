package gitea

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

func TestClientUpdateConflictAndMergeOptimisticLock(t *testing.T) {
	var capturedMergeBody map[string]any
	merged := false

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "token test-pat" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/repos/gewuyou/CoreGrid/pulls/10/update":
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]string{"message": "merge conflict"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/repos/gewuyou/CoreGrid/pulls/11/merge":
			_ = json.NewDecoder(r.Body).Decode(&capturedMergeBody)
			merged = true
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/gewuyou/CoreGrid/pulls/11":
			sha := "merge123"
			_ = json.NewEncoder(w).Encode(apiPullRequest{
				Number:         11,
				State:          "closed",
				Merged:         merged,
				MergeCommitSHA: &sha,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/repos/gewuyou/CoreGrid/pulls/12/merge":
			w.WriteHeader(http.StatusMethodNotAllowed)
			_ = json.NewEncoder(w).Encode(map[string]string{"message": "status check failed"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "test-pat", srv.Client())
	ctx := context.Background()

	if err := c.UpdatePullBranch(ctx, "gewuyou", "CoreGrid", 10, "merge"); !errors.Is(err, domain.ErrMergeConflict) {
		t.Fatalf("expected ErrMergeConflict, got %v", err)
	}

	mergeSHA, err := c.MergePull(ctx, "gewuyou", "CoreGrid", 11, forge.MergeOptions{
		Method:                 "merge",
		HeadCommitID:           "headabc",
		DeleteBranchAfterMerge: true,
	})
	if err != nil {
		t.Fatalf("merge pull failed: %v", err)
	}
	if mergeSHA != "merge123" {
		t.Fatalf("expected merge123, got %q", mergeSHA)
	}
	if capturedMergeBody["do"] != "merge" || capturedMergeBody["head_commit_id"] != "headabc" || capturedMergeBody["force_merge"] != false {
		t.Fatalf("unexpected merge payload: %+v", capturedMergeBody)
	}

	if _, err := c.MergePull(ctx, "gewuyou", "CoreGrid", 12, forge.MergeOptions{Method: "merge", HeadCommitID: "abc"}); !errors.Is(err, domain.ErrProtectionBlocked) {
		t.Fatalf("expected ErrProtectionBlocked, got %v", err)
	}
}

func TestClientBranchPathEscapingAndPullRepoMetadata(t *testing.T) {
	deleteCalls := 0
	var seenPaths []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPaths = append(seenPaths, r.Method+" "+r.URL.EscapedPath())
		switch {
		case r.Method == http.MethodGet && r.URL.EscapedPath() == "/api/v1/repos/acme/app/branches/feat/sub-branch":
			var b apiBranch
			b.Name = "feat/sub-branch"
			b.Commit.ID = "abc123"
			_ = json.NewEncoder(w).Encode(b)
		case r.Method == http.MethodDelete && r.URL.EscapedPath() == "/api/v1/repos/acme/app/branches/feat/sub-branch":
			deleteCalls++
			if deleteCalls == 1 {
				w.WriteHeader(http.StatusNoContent)
			} else {
				w.WriteHeader(http.StatusNotFound)
			}
		case r.Method == http.MethodGet && r.URL.EscapedPath() == "/api/v1/repos/acme/app/pulls/7":
			_ = json.NewEncoder(w).Encode(apiPullRequest{
				Number: 7,
				State:  "open",
				Base: apiPRBranch{
					Ref:  "main",
					SHA:  "base-sha",
					Repo: &apiPRRepo{FullName: "acme/app"},
				},
				Head: apiPRBranch{
					Ref:  "feat/sub-branch",
					SHA:  "head-sha",
					Repo: &apiPRRepo{FullName: "contrib/app"},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "test-pat", srv.Client())
	ctx := context.Background()

	br, err := c.GetBranch(ctx, "acme", "app", "feat/sub-branch")
	if err != nil {
		t.Fatalf("GetBranch failed: %v (paths=%v)", err, seenPaths)
	}
	if br.Name != "feat/sub-branch" || br.CommitID != "abc123" {
		t.Fatalf("unexpected branch: %+v", br)
	}

	if err := c.DeleteBranch(ctx, "acme", "app", "feat/sub-branch"); err != nil {
		t.Fatalf("DeleteBranch (204) failed: %v", err)
	}
	if err := c.DeleteBranch(ctx, "acme", "app", "feat/sub-branch"); err != nil {
		t.Fatalf("DeleteBranch (404) should be idempotent, got: %v", err)
	}

	pr, err := c.GetPull(ctx, "acme", "app", 7)
	if err != nil {
		t.Fatalf("GetPull failed: %v", err)
	}
	if pr.BaseRepoFullName != "acme/app" || pr.HeadRepoFullName != "contrib/app" {
		t.Fatalf("unexpected PR repo metadata: base=%q head=%q", pr.BaseRepoFullName, pr.HeadRepoFullName)
	}
}

func TestClient_MarkPullManuallyMerged(t *testing.T) {
	var capturedBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "token test-pat" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/repos/acme/app/pulls/15/merge":
			_ = json.NewDecoder(r.Body).Decode(&capturedBody)
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/repos/acme/app/pulls/16/merge":
			w.WriteHeader(http.StatusMethodNotAllowed)
			_ = json.NewEncoder(w).Encode(map[string]string{"message": "branch protection blocked"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/repos/acme/app/pulls/17/merge":
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]string{"message": "permission denied"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "test-pat", srv.Client())
	ctx := context.Background()

	if err := c.MarkPullManuallyMerged(ctx, "acme", "app", 15, "deadbeef1234", false); err != nil {
		t.Fatalf("MarkPullManuallyMerged failed: %v", err)
	}
	if capturedBody["do"] != "manually-merged" {
		t.Fatalf("expected lowercase do='manually-merged', got %+v", capturedBody)
	}
	if capturedBody["merge_commit_id"] != "deadbeef1234" {
		t.Fatalf("expected snake_case merge_commit_id='deadbeef1234', got %+v", capturedBody)
	}
	if _, legacyKey := capturedBody["MergeCommitID"]; legacyKey {
		t.Fatalf("legacy PascalCase MergeCommitID key must not be sent: %+v", capturedBody)
	}
	if capturedBody["delete_branch_after_merge"] != false {
		t.Fatalf("expected delete_branch_after_merge=false, got %+v", capturedBody)
	}
	if err := c.MarkPullManuallyMerged(ctx, "acme", "app", 16, "deadbeef", false); !errors.Is(err, domain.ErrProtectionBlocked) {
		t.Fatalf("expected ErrProtectionBlocked on 405, got %v", err)
	}
	if err := c.MarkPullManuallyMerged(ctx, "acme", "app", 17, "deadbeef", false); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Fatalf("expected ErrPermissionDenied on 403, got %v", err)
	}
}
