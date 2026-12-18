package gitea

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/GeWuYou/gitea-merge-queue/internal/domain"
	"github.com/GeWuYou/gitea-merge-queue/internal/forge"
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
