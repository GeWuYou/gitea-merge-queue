package github

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

func TestClientCapabilitiesAndBaseURL(t *testing.T) {
	cli := NewClient("", "ghp_secret", nil)
	if cli.baseURL != "https://api.github.com" {
		t.Fatalf("expected default api.github.com, got %q", cli.baseURL)
	}
	if ghe := NewClient("https://ghe.corp.example/api/v3/", "ghp_secret", nil); ghe.baseURL != "https://ghe.corp.example/api/v3" {
		t.Fatalf("expected trimmed enterprise URL, got %q", ghe.baseURL)
	}
	caps := cli.Capabilities()
	if caps.ProviderType != forge.TypeGitHub || caps.SupportsVerifiedFF ||
		caps.PRRefFormat != "refs/pull/%d/head" || caps.GitAuthUsername != "x-access-token" {
		t.Fatalf("unexpected github capabilities: %+v", caps)
	}
}

func newCoreTestMux(t *testing.T) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /user", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"id": 7, "login": "mr-bot", "site_admin": false})
	})
	mux.HandleFunc("GET /user/repos", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"full_name": "acme/app", "default_branch": "main", "allow_squash_merge": true, "archived": false},
			{"full_name": "acme/old", "default_branch": "main", "archived": true},
		})
	})
	mux.HandleFunc("GET /repos/acme/app/branches/main", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"name": "main", "commit": map[string]any{"sha": "abc123"}})
	})
	mux.HandleFunc("GET /repos/acme/app/branches", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{{"name": "main", "protected": true}})
	})
	mux.HandleFunc("GET /repos/acme/app/branches/main/protection", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"required_status_checks": map[string]any{
				"strict":   true,
				"contexts": []string{"ci/test"},
				"checks":   []map[string]any{{"context": "ci/lint"}, {"context": "ci/test"}},
			},
			"enforce_admins":                map[string]any{"enabled": true},
			"required_pull_request_reviews": map[string]any{"required_approving_review_count": 2},
		})
	})
	mux.HandleFunc("GET /repos/acme/app/contents/.mergerail.toml", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"encoding": "base64",
			"content":  base64.StdEncoding.EncodeToString([]byte("enabled = true\n")),
		})
	})
	mux.HandleFunc("DELETE /repos/acme/app/git/refs/heads/mq-batch-1", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer gh-tok" {
			t.Errorf("unexpected auth header: %q", r.Header.Get("Authorization"))
		}
		if r.Header.Get("Accept") != "application/vnd.github+json" || r.Header.Get("X-GitHub-Api-Version") != "2022-11-28" {
			t.Errorf("missing github headers: accept=%q ver=%q", r.Header.Get("Accept"), r.Header.Get("X-GitHub-Api-Version"))
		}
		mux.ServeHTTP(w, r)
	})
}

func TestClientCoreReposBranchesProtectionsAndFiles(t *testing.T) {
	server := httptest.NewServer(newCoreTestMux(t))
	defer server.Close()

	ctx := context.Background()
	cli := NewClient(server.URL, "gh-tok", server.Client())

	u, err := cli.GetCurrentUser(ctx)
	if err != nil || u.Login != "mr-bot" || u.ID != 7 {
		t.Fatalf("GetCurrentUser failed: u=%+v err=%v", u, err)
	}
	repos, err := cli.ListAccessibleRepos(ctx)
	if err != nil || len(repos) != 1 || repos[0].FullName != "acme/app" || !repos[0].AllowSquashMerge {
		t.Fatalf("ListAccessibleRepos failed: repos=%+v err=%v", repos, err)
	}
	br, err := cli.GetBranch(ctx, "acme", "app", "main")
	if err != nil || br.CommitID != "abc123" {
		t.Fatalf("GetBranch failed: br=%+v err=%v", br, err)
	}
	bps, err := cli.ListBranchProtections(ctx, "acme", "app")
	if err != nil || len(bps) != 1 || !bps[0].EnableStatusCheck || !bps[0].BlockOnOutdatedBranch ||
		!bps[0].BlockAdminMergeOverride || bps[0].RequiredApprovals != 2 || len(bps[0].StatusCheckContexts) != 2 {
		t.Fatalf("ListBranchProtections failed: bps=%+v err=%v", bps, err)
	}
	content, found, err := cli.GetFileContent(ctx, "acme", "app", ".mergerail.toml", "main")
	if err != nil || !found || string(content) != "enabled = true\n" {
		t.Fatalf("GetFileContent failed: found=%v content=%q err=%v", found, string(content), err)
	}
	if err := cli.DeleteBranch(ctx, "acme", "app", "mq-batch-1"); err != nil {
		t.Fatalf("DeleteBranch should ignore 404, got %v", err)
	}
}

type prTestRecorder struct {
	mergeMethod string
	reaction    string
	addedLabels string
}

func newPullTestMux(rec *prTestRecorder) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/app/pulls/12", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"number": 12, "state": "open", "title": "feat: multi-forge", "mergeable": true,
			"user": map[string]any{"login": "alice"},
			"base": map[string]any{"ref": "main", "sha": "base1", "repo": map[string]any{"full_name": "acme/app"}},
			"head": map[string]any{"ref": "feat", "sha": "head1", "repo": map[string]any{"full_name": "acme/app"}},
		})
	})
	mux.HandleFunc("PUT /repos/acme/app/pulls/12/merge", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		rec.mergeMethod, _ = body["merge_method"].(string)
		_ = json.NewEncoder(w).Encode(map[string]any{"sha": "mergedsha1", "merged": true})
	})
	mux.HandleFunc("PUT /repos/acme/app/pulls/13/merge", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"message":"Head branch was modified. Review and try the merge again."}`))
	})
	mux.HandleFunc("GET /repos/acme/app/pulls/12/reviews", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"id": 1, "user": map[string]any{"login": "bob"}, "state": "APPROVED", "submitted_at": "2026-12-25T10:00:00Z"},
			{"id": 2, "user": map[string]any{"login": "carol"}, "state": "CHANGES_REQUESTED", "submitted_at": "2026-12-25T11:00:00Z"},
		})
	})
	mux.HandleFunc("GET /repos/acme/app/pulls/12/files", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{{"filename": "backend/main.go"}, {"filename": "docs/forge-setup.md"}})
	})
	mux.HandleFunc("GET /repos/acme/app/labels", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 50, "name": "merge-queue", "color": "0e8a16"}})
	})
	mux.HandleFunc("POST /repos/acme/app/issues/12/labels", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Labels []string `json:"labels"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		rec.addedLabels = strings.Join(body.Labels, ",")
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("DELETE /repos/acme/app/issues/12/labels/merge-queue", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("GET /repos/acme/app/issues/12/comments", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 901, "user": map[string]any{"id": 7}, "body": "status"}})
	})
	mux.HandleFunc("POST /repos/acme/app/issues/12/comments", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
	})
	mux.HandleFunc("PATCH /repos/acme/app/issues/comments/901", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("GET /repos/acme/app/collaborators/alice/permission", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"permission": "maintain"})
	})
	mux.HandleFunc("POST /repos/acme/app/issues/comments/901/reactions", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		rec.reaction, _ = body["content"].(string)
		w.WriteHeader(http.StatusCreated)
	})
	return mux
}

func TestClientPullsReviewsAndFiles(t *testing.T) {
	rec := &prTestRecorder{}
	server := httptest.NewServer(newPullTestMux(rec))
	defer server.Close()

	ctx := context.Background()
	cli := NewClient(server.URL, "gh-tok", server.Client())

	pr, err := cli.GetPull(ctx, "acme", "app", 12)
	if err != nil || pr.Number != 12 || pr.HeadSHA != "head1" || !pr.Mergeable {
		t.Fatalf("GetPull failed: pr=%+v err=%v", pr, err)
	}
	sha, err := cli.MergePull(ctx, "acme", "app", 12, forge.MergeOptions{Method: "squash", HeadCommitID: "head1"})
	if err != nil || sha != "mergedsha1" || rec.mergeMethod != "squash" {
		t.Fatalf("MergePull failed: sha=%q method=%q err=%v", sha, rec.mergeMethod, err)
	}
	if _, err := cli.MergePull(ctx, "acme", "app", 13, forge.MergeOptions{HeadCommitID: "old"}); !errors.Is(err, domain.ErrHeadDrift) {
		t.Fatalf("expected ErrHeadDrift on 409 modified head, got %v", err)
	}
	reviews, err := cli.ListPullReviews(ctx, "acme", "app", 12)
	if err != nil || len(reviews) != 2 || reviews[0].State != "APPROVED" || reviews[1].State != "REQUEST_CHANGES" {
		t.Fatalf("ListPullReviews failed: reviews=%+v err=%v", reviews, err)
	}
	files, err := cli.ListPullFiles(ctx, "acme", "app", 12)
	if err != nil || len(files) != 2 || files[0] != "backend/main.go" {
		t.Fatalf("ListPullFiles failed: files=%v err=%v", files, err)
	}
}

func TestClientLabelsCommentsAndPermissions(t *testing.T) {
	rec := &prTestRecorder{}
	server := httptest.NewServer(newPullTestMux(rec))
	defer server.Close()

	ctx := context.Background()
	cli := NewClient(server.URL, "gh-tok", server.Client())

	if err := cli.AddIssueLabels(ctx, "acme", "app", 12, []int64{50}); err != nil || rec.addedLabels != "merge-queue" {
		t.Fatalf("AddIssueLabels failed: labels=%q err=%v", rec.addedLabels, err)
	}
	if err := cli.RemoveIssueLabel(ctx, "acme", "app", 12, 50); err != nil {
		t.Fatalf("RemoveIssueLabel failed: %v", err)
	}
	comments, err := cli.ListIssueComments(ctx, "acme", "app", 12)
	if err != nil || len(comments) != 1 || comments[0].ID != 901 {
		t.Fatalf("ListIssueComments failed: %+v err=%v", comments, err)
	}
	if err := cli.CreateStatusComment(ctx, "acme", "app", 12, "queued"); err != nil {
		t.Fatalf("CreateStatusComment failed: %v", err)
	}
	if err := cli.EditIssueComment(ctx, "acme", "app", 901, "updated"); err != nil {
		t.Fatalf("EditIssueComment failed: %v", err)
	}
	perm, err := cli.GetCollaboratorPermission(ctx, "acme", "app", "alice")
	if err != nil || perm != "write" {
		t.Fatalf("expected maintain normalized to write, got %q err=%v", perm, err)
	}
	if err := cli.AddCommentReaction(ctx, "acme", "app", 901, "+1"); err != nil || rec.reaction != "+1" {
		t.Fatalf("AddCommentReaction failed: reaction=%q err=%v", rec.reaction, err)
	}
}

func newChecksTestMux(canceled, rerun *bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/app/commits/sha123/status", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"state":       "success",
			"total_count": 1,
			"statuses":    []map[string]any{{"context": "external/lint", "state": "success", "target_url": "https://ci.example/1"}},
		})
	})
	mux.HandleFunc("GET /repos/acme/app/commits/sha123/check-runs", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"total_count": 2,
			"check_runs": []map[string]any{
				{"id": 10, "name": "build", "status": "completed", "conclusion": "success", "html_url": "https://github.com/acme/app/runs/10"},
				{"id": 11, "name": "test", "status": "in_progress", "conclusion": "", "html_url": "https://github.com/acme/app/runs/11"},
			},
		})
	})
	mux.HandleFunc("GET /repos/acme/app/actions/runs", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"total_count": 1,
			"workflow_runs": []map[string]any{
				{
					"id": 100, "run_number": 42, "path": ".github/workflows/ci.yml",
					"event": "pull_request", "status": "completed", "conclusion": "success",
					"head_branch": "feat", "head_sha": "sha123", "html_url": "https://github.com/acme/app/actions/runs/100",
					"pull_requests": []map[string]any{{"number": 12}},
				},
			},
		})
	})
	mux.HandleFunc("GET /repos/acme/app/actions/runs/100/jobs", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"total_count": 1,
			"jobs": []map[string]any{
				{
					"id": 200, "name": "unit-tests", "status": "completed", "conclusion": "success",
					"labels": []string{"ubuntu-latest"}, "runner_id": 5, "runner_name": "gh-1",
					"created_at": "2026-12-25T10:00:00Z", "started_at": "2026-12-25T10:00:05Z", "completed_at": "2026-12-25T10:01:00Z",
				},
			},
		})
	})
	mux.HandleFunc("POST /repos/acme/app/actions/runs/100/cancel", func(w http.ResponseWriter, _ *http.Request) {
		*canceled = true
		w.WriteHeader(http.StatusAccepted)
	})
	mux.HandleFunc("POST /repos/acme/app/actions/runs/100/rerun", func(w http.ResponseWriter, _ *http.Request) {
		*rerun = true
		w.WriteHeader(http.StatusCreated)
	})
	return mux
}

func TestClientCombinedStatusCheckRunsAndActions(t *testing.T) {
	var canceled, rerun bool
	server := httptest.NewServer(newChecksTestMux(&canceled, &rerun))
	defer server.Close()

	ctx := context.Background()
	cli := NewClient(server.URL, "gh-tok", server.Client())

	combined, err := cli.GetCombinedStatus(ctx, "acme", "app", "sha123")
	if err != nil || combined.State != "pending" || combined.TotalCount != 3 || len(combined.Statuses) != 3 {
		t.Fatalf("expected pending combined status with 3 entries, got %+v err=%v", combined, err)
	}
	runs, err := cli.ListActionRuns(ctx, "acme", "app", 20)
	if err != nil || len(runs) != 1 || runs[0].ID != 100 || len(runs[0].PullNumbers) != 1 || runs[0].PullNumbers[0] != 12 {
		t.Fatalf("ListActionRuns failed: runs=%+v err=%v", runs, err)
	}
	jobs, err := cli.ListActionRunJobs(ctx, "acme", "app", 100)
	if err != nil || len(jobs) != 1 || jobs[0].Name != "unit-tests" || jobs[0].RunnerName != "gh-1" {
		t.Fatalf("ListActionRunJobs failed: jobs=%+v err=%v", jobs, err)
	}
	if err := cli.CancelActionRun(ctx, "acme", "app", 100); err != nil || !canceled {
		t.Fatalf("CancelActionRun failed: canceled=%v err=%v", canceled, err)
	}
	if err := cli.RerunActionRun(ctx, "acme", "app", 100); err != nil || !rerun {
		t.Fatalf("RerunActionRun failed: rerun=%v err=%v", rerun, err)
	}
}
