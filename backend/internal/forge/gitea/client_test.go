package gitea

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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

func newActionJobDiagTestServer(rerunCalled *bool) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/acme/app/actions/runs/77/jobs":
			var jobs []map[string]any
			switch r.URL.Query().Get("page") {
			case "1":
				for i := 1; i <= 50; i++ {
					jobs = append(jobs, map[string]any{
						"id":           i,
						"name":         fmt.Sprintf("job-%d", i),
						"status":       "completed",
						"conclusion":   "success",
						"html_url":     fmt.Sprintf("https://forge.example/acme/app/actions/runs/77/jobs/%d", i),
						"labels":       []string{"ubuntu-latest"},
						"runner_id":    9,
						"runner_name":  "runner-a",
						"created_at":   "2026-12-20T10:00:00Z",
						"started_at":   "2026-12-20T10:01:00Z",
						"completed_at": "2026-12-20T10:02:00Z",
					})
				}
			case "2":
				jobs = append(jobs, map[string]any{
					"id":         51,
					"name":       "e2e-smoke",
					"status":     "completed",
					"conclusion": "failure",
					"html_url":   "https://forge.example/acme/app/actions/runs/77/jobs/51",
					"labels":     []string{"linux-x64"},
					"created_at": "2026-12-20T10:00:00Z",
					"started_at": "0001-01-01T00:00:00Z",
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"jobs": jobs})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/repos/acme/app/actions/runs/77/rerun-failed-jobs":
			*rerunCalled = true
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/acme/app/actions/jobs/51/logs":
			var b strings.Builder
			for i := 1; i <= 60; i++ {
				_, _ = fmt.Fprintf(&b, "\x1b[31mstep %02d\x1b[0m: normal output\n\n", i)
			}
			b.WriteString("Authorization: Bearer super_secret_jwt_123\n")
			b.WriteString("Using token abcdef1234567890 and ghp_secretTokenValue99 and mrk_localKey123\n")
			b.WriteString("password=topsecret123 secret:mysecretvalue\n")
			_, _ = w.Write([]byte(b.String()))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func TestClientActionJobDiagnosticsAndPagination(t *testing.T) {
	rerunCalled := false
	srv := newActionJobDiagTestServer(&rerunCalled)
	defer srv.Close()

	c := NewClient(srv.URL, "test-pat", srv.Client())
	ctx := context.Background()

	jobs, err := c.ListActionRunJobs(ctx, "acme", "app", 77)
	if err != nil {
		t.Fatalf("ListActionRunJobs failed: %v", err)
	}
	if len(jobs) != 51 {
		t.Fatalf("expected 51 paginated jobs, got %d", len(jobs))
	}
	if jobs[0].RunnerID != 9 || jobs[0].RunnerName != "runner-a" || jobs[0].HTMLURL == "" || len(jobs[0].Labels) != 1 {
		t.Fatalf("unexpected first job metadata: %+v", jobs[0])
	}
	wantStart := time.Date(2026, 12, 20, 10, 1, 0, 0, time.UTC)
	if !jobs[0].StartedAt.Equal(wantStart) {
		t.Fatalf("expected StartedAt=%v, got %v", wantStart, jobs[0].StartedAt)
	}
	if !jobs[50].StartedAt.IsZero() {
		t.Fatalf("expected zero StartedAt for placeholder timestamp, got %v", jobs[50].StartedAt)
	}

	if err := c.RerunFailedActionJobs(ctx, "acme", "app", 77); err != nil {
		t.Fatalf("RerunFailedActionJobs failed: %v", err)
	}
	if !rerunCalled {
		t.Fatal("expected rerun-failed-jobs endpoint to be called")
	}

	logTail, err := c.GetActionJobLog(ctx, "acme", "app", 51)
	if err != nil {
		t.Fatalf("GetActionJobLog failed: %v", err)
	}
	if strings.Contains(logTail, "\x1b[") {
		t.Fatalf("ANSI escape codes should be stripped: %q", logTail)
	}
	lines := strings.Split(logTail, "\n")
	if len(lines) != maxActionJobLogLines {
		t.Fatalf("expected %d tail lines, got %d", maxActionJobLogLines, len(lines))
	}
	for _, secret := range []string{"super_secret_jwt_123", "abcdef1234567890", "ghp_secretTokenValue99", "mrk_localKey123", "topsecret123", "mysecretvalue"} {
		if strings.Contains(logTail, secret) {
			t.Fatalf("expected secret %q to be redacted in log tail: %q", secret, logTail)
		}
	}
	if !strings.Contains(logTail, "Bearer [REDACTED]") || !strings.Contains(logTail, "ghp_[REDACTED]") || !strings.Contains(logTail, "mrk_[REDACTED]") {
		t.Fatalf("expected redaction placeholders in log tail: %q", logTail)
	}

	// Verify 3072-byte tail cap on huge lines.
	huge := strings.Repeat("x", 5000) + "\nFINAL_ERR_MARKER"
	capped := sanitizeActionJobLogTail(huge)
	if len(capped) > maxActionJobLogBytes {
		t.Fatalf("expected capped log <= %d bytes, got %d", maxActionJobLogBytes, len(capped))
	}
	if !strings.HasSuffix(capped, "FINAL_ERR_MARKER") {
		t.Fatalf("expected tail cap to keep final error marker, got suffix %q", capped[max(0, len(capped)-32):])
	}
}

func TestParseOptionalRFC3339TreatsEpochAsZero(t *testing.T) {
	for _, raw := range []string{"", "0001-01-01T00:00:00Z", "1970-01-01T00:00:00Z", "1970-01-01T00:00:00+00:00", "1969-12-31T23:59:59Z"} {
		if got := parseOptionalRFC3339(raw); !got.IsZero() {
			t.Fatalf("expected zero time for sentinel %q, got %v", raw, got)
		}
	}
	valid := parseOptionalRFC3339("2026-12-23T14:00:49Z")
	if valid.IsZero() || valid.Year() != 2026 {
		t.Fatalf("expected valid 2026 timestamp, got %v", valid)
	}
}

func TestListActionRunJobsDeduplicatesHistoricalAttempts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/repos/acme/app/actions/runs/88/jobs" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		jobs := []map[string]any{
			{"id": 100, "name": "Browser acceptance (admin)", "status": "completed", "conclusion": "failure", "started_at": "2026-12-23T14:00:00Z", "completed_at": "2026-12-23T14:10:00Z"},
			{"id": 101, "name": "Browser acceptance (layout)", "status": "queued", "conclusion": "", "started_at": "1970-01-01T00:00:00Z"},
			{"id": 200, "name": "Browser acceptance (admin)", "status": "in_progress", "conclusion": "", "started_at": "2026-12-23T18:00:00Z"},
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jobs": jobs})
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "test-pat", srv.Client())
	jobs, err := c.ListActionRunJobs(context.Background(), "acme", "app", 88)
	if err != nil {
		t.Fatalf("ListActionRunJobs failed: %v", err)
	}
	if len(jobs) != 2 {
		t.Fatalf("expected 2 deduplicated jobs, got %d: %+v", len(jobs), jobs)
	}
	if jobs[0].ID != 101 || !jobs[0].StartedAt.IsZero() {
		t.Fatalf("expected queued job 101 with zero StartedAt for 1970 epoch, got %+v", jobs[0])
	}
	if jobs[1].ID != 200 || jobs[1].Status != "in_progress" {
		t.Fatalf("expected latest attempt job 200 kept, got %+v", jobs[1])
	}
}

func TestGetActionJobLogStripsPostCheckoutAndReadsLargeTail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		var b strings.Builder
		for i := 0; i < 6000; i++ {
			_, _ = fmt.Fprintf(&b, "2026-12-25T10:40:00Z Compiling object %05d with lots of verbose output padding line\n", i)
		}
		b.WriteString("2026-12-25T10:47:40Z Running unit tests...\n")
		b.WriteString("2026-12-25T10:47:41Z FAIL: DungeonRunSession_MaxLinesExceeded (got 1420, max 1400)\n")
		b.WriteString("2026-12-25T10:47:42Z ##[error]Process completed with exit code 1.\n")
		b.WriteString("2026-12-25T10:47:45Z Run Preserve tests and diagnostics\n")
		b.WriteString("2026-12-25T10:47:46Z File upload process has finished. Finalizing the artifact upload\n")
		b.WriteString("2026-12-25T10:47:47Z Artifact has been finalized. All files have been successfully uploaded!\n")
		b.WriteString("2026-12-25T10:47:47Z Run Post Checkout\n")
		b.WriteString("2026-12-25T10:47:48Z Post job cleanup.\n")
		b.WriteString("2026-12-25T10:47:48Z [command]/usr/bin/git config --local --unset-all http.extraheader\n")
		b.WriteString("2026-12-25T10:47:48Z Success - Post Checkout\n")
		b.WriteString("2026-12-25T10:47:48Z Cleaning up container for job Build, rules and native smoke\n")
		b.WriteString("2026-12-25T10:47:48Z Job failed\n")
		_, _ = w.Write([]byte(b.String()))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "test-pat", srv.Client())
	tail, err := c.GetActionJobLog(context.Background(), "acme", "app", 99)
	if err != nil {
		t.Fatalf("GetActionJobLog failed: %v", err)
	}
	if !strings.Contains(tail, "DungeonRunSession_MaxLinesExceeded") {
		t.Fatalf("expected real failure message preserved from >300 KiB log, got:\n%s", tail)
	}
	if strings.Contains(tail, "Post Checkout") || strings.Contains(tail, "Artifact has been finalized") {
		t.Fatalf("expected trailing upload-artifact and Post Checkout noise stripped, got:\n%s", tail)
	}
}
