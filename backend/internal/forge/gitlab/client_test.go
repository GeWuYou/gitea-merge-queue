package gitlab

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

func TestClientCapabilitiesAndBaseURL(t *testing.T) {
	cli := NewClient("https://gitlab.example.com/", "glpat-tok", nil)
	if cli.baseURL != "https://gitlab.example.com/api/v4" {
		t.Fatalf("unexpected baseURL: %q", cli.baseURL)
	}
	caps := cli.Capabilities()
	if caps.ProviderType != forge.TypeGitLab || caps.SupportsVerifiedFF ||
		caps.PRRefFormat != "refs/merge-requests/%d/head" || caps.GitAuthUsername != "oauth2" {
		t.Fatalf("unexpected gitlab capabilities: %+v", caps)
	}
}

func newCoreGitLabHandler(t *testing.T) http.Handler {
	t.Helper()
	routes := map[string]http.HandlerFunc{
		"GET /api/v4/user": func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 9, "username": "gl-bot", "is_admin": false})
		},
		"GET /api/v4/projects": func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"path_with_namespace": "acme/app", "default_branch": "main", "merge_method": "merge", "jobs_enabled": true, "visibility": "private"},
			})
		},
		"GET /api/v4/projects/acme%2Fapp/repository/branches/main": func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "main", "commit": map[string]any{"id": "sha-main"}})
		},
		"GET /api/v4/projects/acme%2Fapp/protected_branches": func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode([]map[string]any{{"name": "main", "allow_force_push": false}})
		},
		"GET /api/v4/projects/acme%2Fapp/approval_rules": func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode([]map[string]any{{"approvals_required": 2}})
		},
		"GET /api/v4/projects/acme%2Fapp/repository/files/.mergerail.toml": func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"encoding": "base64",
				"content":  base64.StdEncoding.EncodeToString([]byte("enabled = true\n")),
			})
		},
		"DELETE /api/v4/projects/acme%2Fapp/repository/branches/mq-batch-1": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "gl-tok" {
			t.Errorf("missing PRIVATE-TOKEN header: %q", r.Header.Get("PRIVATE-TOKEN"))
		}
		if fn, ok := routes[r.Method+" "+r.URL.EscapedPath()]; ok {
			fn(w, r)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
}

func TestClientCoreProjectsBranchesProtectionsAndFiles(t *testing.T) {
	server := httptest.NewServer(newCoreGitLabHandler(t))
	defer server.Close()

	ctx := context.Background()
	cli := NewClient(server.URL, "gl-tok", server.Client())

	u, err := cli.GetCurrentUser(ctx)
	if err != nil || u.Login != "gl-bot" || u.ID != 9 {
		t.Fatalf("GetCurrentUser failed: %+v err=%v", u, err)
	}
	repos, err := cli.ListAccessibleRepos(ctx)
	if err != nil || len(repos) != 1 || repos[0].FullName != "acme/app" || !repos[0].Private {
		t.Fatalf("ListAccessibleRepos failed: %+v err=%v", repos, err)
	}
	br, err := cli.GetBranch(ctx, "acme", "app", "main")
	if err != nil || br.CommitID != "sha-main" {
		t.Fatalf("GetBranch failed: %+v err=%v", br, err)
	}
	bps, err := cli.ListBranchProtections(ctx, "acme", "app")
	if err != nil || len(bps) != 1 || bps[0].BranchName != "main" || bps[0].RequiredApprovals != 2 {
		t.Fatalf("ListBranchProtections failed: %+v err=%v", bps, err)
	}
	raw, found, err := cli.GetFileContent(ctx, "acme", "app", ".mergerail.toml", "main")
	if err != nil || !found || string(raw) != "enabled = true\n" {
		t.Fatalf("GetFileContent failed: found=%v raw=%q err=%v", found, string(raw), err)
	}
	if err := cli.DeleteBranch(ctx, "acme", "app", "mq-batch-1"); err != nil {
		t.Fatalf("DeleteBranch should ignore 404, got %v", err)
	}
}

type mrTestRecorder struct {
	addLabels   string
	removeLabel string
	editedBody  string
	emoji       string
}

func newMRGitLabHandler(rec *mrTestRecorder) http.Handler {
	routes := map[string]http.HandlerFunc{
		"GET /api/v4/projects/acme%2Fapp/merge_requests/15": func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"iid": 15, "state": "opened", "title": "feat: gitlab", "description": "desc",
				"sha": "head-sha", "source_branch": "feat", "target_branch": "main",
				"merge_status": "can_be_merged", "has_conflicts": false,
				"author":    map[string]any{"username": "alice"},
				"diff_refs": map[string]any{"base_sha": "base-sha", "head_sha": "head-sha"},
				"labels":    []string{"merge-queue"},
			})
		},
		"PUT /api/v4/projects/acme%2Fapp/merge_requests/15/merge": func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"iid": 15, "state": "merged", "merge_commit_sha": "merged-sha"})
		},
		"PUT /api/v4/projects/acme%2Fapp/merge_requests/16/merge": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"message":"SHA does not match HEAD of source branch"}`))
		},
		"GET /api/v4/projects/acme%2Fapp/merge_requests/15/approvals": func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"approved_by": []map[string]any{{"user": map[string]any{"id": 3, "username": "bob"}}},
			})
		},
		"GET /api/v4/projects/acme%2Fapp/merge_requests/15/notes": func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": 501, "body": "queue status", "system": false, "author": map[string]any{"id": 9, "username": "gl-bot"}, "created_at": "2026-12-25T10:00:00Z"},
				{"id": 502, "body": "merged", "system": true, "author": map[string]any{"id": 1, "username": "sys"}},
			})
		},
		"POST /api/v4/projects/acme%2Fapp/merge_requests/15/notes": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 503, "body": "created"})
		},
		"PUT /api/v4/projects/acme%2Fapp/merge_requests/15/notes/501": func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			rec.editedBody, _ = body["body"].(string)
			w.WriteHeader(http.StatusOK)
		},
		"POST /api/v4/projects/acme%2Fapp/merge_requests/15/notes/501/award_emoji": func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			rec.emoji, _ = body["name"].(string)
			w.WriteHeader(http.StatusCreated)
		},
		"GET /api/v4/projects/acme%2Fapp/merge_requests/15/changes": func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"changes": []map[string]any{{"old_path": "a.go", "new_path": "a.go"}, {"old_path": "old.go", "new_path": "renamed.go"}},
			})
		},
		"GET /api/v4/projects/acme%2Fapp/labels": func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 70, "name": "merge-queue", "color": "#00aa00"}})
		},
		"PUT /api/v4/projects/acme%2Fapp/merge_requests/15": func(w http.ResponseWriter, r *http.Request) {
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if v := body["add_labels"]; v != "" {
				rec.addLabels = v
			}
			if v := body["remove_labels"]; v != "" {
				rec.removeLabel = v
			}
			w.WriteHeader(http.StatusOK)
		},
		"GET /api/v4/projects/acme%2Fapp/members/all": func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 4, "username": "alice", "access_level": 30}})
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fn, ok := routes[r.Method+" "+r.URL.EscapedPath()]; ok {
			fn(w, r)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
}

func TestClientMRsApprovalsAndChanges(t *testing.T) {
	rec := &mrTestRecorder{}
	server := httptest.NewServer(newMRGitLabHandler(rec))
	defer server.Close()

	ctx := context.Background()
	cli := NewClient(server.URL, "gl-tok", server.Client())

	pr, err := cli.GetPull(ctx, "acme", "app", 15)
	if err != nil || pr.Number != 15 || pr.HeadSHA != "head-sha" || pr.BaseSHA != "base-sha" || !pr.Mergeable {
		t.Fatalf("GetPull failed: %+v err=%v", pr, err)
	}
	sha, err := cli.MergePull(ctx, "acme", "app", 15, forge.MergeOptions{Method: "squash", HeadCommitID: "head-sha"})
	if err != nil || sha != "merged-sha" {
		t.Fatalf("MergePull failed: sha=%q err=%v", sha, err)
	}
	if _, err := cli.MergePull(ctx, "acme", "app", 16, forge.MergeOptions{HeadCommitID: "stale"}); !errors.Is(err, domain.ErrHeadDrift) {
		t.Fatalf("expected ErrHeadDrift on 409, got %v", err)
	}
	reviews, err := cli.ListPullReviews(ctx, "acme", "app", 15)
	if err != nil || len(reviews) != 2 || reviews[0].State != "APPROVED" || reviews[0].User != "bob" {
		t.Fatalf("ListPullReviews failed: %+v err=%v", reviews, err)
	}
	files, err := cli.ListPullFiles(ctx, "acme", "app", 15)
	if err != nil || len(files) != 2 || files[1] != "renamed.go" {
		t.Fatalf("ListPullFiles failed: %v err=%v", files, err)
	}
}

func TestClientLabelsNotesReactionsAndPermissions(t *testing.T) {
	rec := &mrTestRecorder{}
	server := httptest.NewServer(newMRGitLabHandler(rec))
	defer server.Close()

	ctx := context.Background()
	cli := NewClient(server.URL, "gl-tok", server.Client())

	if err := cli.AddIssueLabels(ctx, "acme", "app", 15, []int64{70}); err != nil || rec.addLabels != "merge-queue" {
		t.Fatalf("AddIssueLabels failed: add=%q err=%v", rec.addLabels, err)
	}
	if err := cli.RemoveIssueLabel(ctx, "acme", "app", 15, 70); err != nil || rec.removeLabel != "merge-queue" {
		t.Fatalf("RemoveIssueLabel failed: remove=%q err=%v", rec.removeLabel, err)
	}
	comments, err := cli.ListIssueComments(ctx, "acme", "app", 15)
	if err != nil || len(comments) != 1 || comments[0].ID != 501 {
		t.Fatalf("ListIssueComments failed: %+v err=%v", comments, err)
	}
	if err := cli.CreateStatusComment(ctx, "acme", "app", 15, "queued"); err != nil {
		t.Fatalf("CreateStatusComment failed: %v", err)
	}
	if err := cli.EditIssueComment(ctx, "acme", "app", 501, "updated status"); err != nil || rec.editedBody != "updated status" {
		t.Fatalf("EditIssueComment failed: body=%q err=%v", rec.editedBody, err)
	}
	if err := cli.AddCommentReaction(ctx, "acme", "app", 501, "+1"); err != nil || rec.emoji != "thumbsup" {
		t.Fatalf("AddCommentReaction failed: emoji=%q err=%v", rec.emoji, err)
	}
	perm, err := cli.GetCollaboratorPermission(ctx, "acme", "app", "alice")
	if err != nil || perm != "write" {
		t.Fatalf("expected Developer(30) -> write, got %q err=%v", perm, err)
	}
}

func newPipelinesGitLabHandler(canceled, retried *bool) http.Handler {
	routes := map[string]http.HandlerFunc{
		"GET /api/v4/projects/acme%2Fapp/repository/commits/sha1/statuses": func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": 1, "name": "build", "status": "success", "target_url": "https://gitlab.example/jobs/1"},
				{"id": 2, "name": "test", "status": "running", "target_url": "https://gitlab.example/jobs/2"},
			})
		},
		"GET /api/v4/projects/acme%2Fapp/repository/commits/sha2/statuses": func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode([]map[string]any{})
		},
		"GET /api/v4/projects/acme%2Fapp/pipelines": func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("sha") == "sha2" {
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{"id": 88, "iid": 8, "sha": "sha2", "status": "failed", "source": "merge_request_event", "web_url": "https://gitlab.example/pipelines/88"},
				})
				return
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": 99, "iid": 9, "ref": "feat", "sha": "sha1", "status": "success", "source": "merge_request_event", "web_url": "https://gitlab.example/pipelines/99"},
			})
		},
		"GET /api/v4/projects/acme%2Fapp/pipelines/99/jobs": func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"id": 301, "name": "go-test", "stage": "test", "status": "success",
					"web_url": "https://gitlab.example/jobs/301", "tag_list": []string{"docker"},
					"runner":      map[string]any{"id": 11, "description": "runner-eu-1"},
					"created_at":  "2026-12-25T10:00:00Z",
					"started_at":  "2026-12-25T10:00:05Z",
					"finished_at": "2026-12-25T10:01:00Z",
				},
			})
		},
		"POST /api/v4/projects/acme%2Fapp/pipelines/99/cancel": func(w http.ResponseWriter, _ *http.Request) {
			*canceled = true
			w.WriteHeader(http.StatusOK)
		},
		"POST /api/v4/projects/acme%2Fapp/pipelines/99/retry": func(w http.ResponseWriter, _ *http.Request) {
			*retried = true
			w.WriteHeader(http.StatusCreated)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fn, ok := routes[r.Method+" "+r.URL.EscapedPath()]; ok {
			fn(w, r)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
}

func TestClientStatusesPipelinesAndJobs(t *testing.T) {
	var canceled, retried bool
	server := httptest.NewServer(newPipelinesGitLabHandler(&canceled, &retried))
	defer server.Close()

	ctx := context.Background()
	cli := NewClient(server.URL, "gl-tok", server.Client())

	st1, err := cli.GetCombinedStatus(ctx, "acme", "app", "sha1")
	if err != nil || st1.State != "pending" || st1.TotalCount != 2 {
		t.Fatalf("GetCombinedStatus(sha1) failed: %+v err=%v", st1, err)
	}
	st2, err := cli.GetCombinedStatus(ctx, "acme", "app", "sha2")
	if err != nil || st2.State != "failure" || st2.TotalCount != 1 || st2.Statuses[0].Context != "gitlab-ci/pipeline" {
		t.Fatalf("GetCombinedStatus(sha2 fallback) failed: %+v err=%v", st2, err)
	}
	runs, err := cli.ListActionRuns(ctx, "acme", "app", 20)
	if err != nil || len(runs) != 1 || runs[0].Event != "pull_request" || runs[0].Status != "completed" || runs[0].Conclusion != "success" {
		t.Fatalf("ListActionRuns failed: %+v err=%v", runs, err)
	}
	jobs, err := cli.ListActionRunJobs(ctx, "acme", "app", 99)
	if err != nil || len(jobs) != 1 || jobs[0].Name != "go-test" || jobs[0].RunnerName != "runner-eu-1" || jobs[0].Conclusion != "success" {
		t.Fatalf("ListActionRunJobs failed: %+v err=%v", jobs, err)
	}
	if err := cli.CancelActionRun(ctx, "acme", "app", 99); err != nil || !canceled {
		t.Fatalf("CancelActionRun failed: canceled=%v err=%v", canceled, err)
	}
	if err := cli.RerunActionRun(ctx, "acme", "app", 99); err != nil || !retried {
		t.Fatalf("RerunActionRun failed: retried=%v err=%v", retried, err)
	}
}
