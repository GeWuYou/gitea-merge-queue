package gitea

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/GeWuYou/mergerail/internal/domain"
)

func newRunnerInspectorTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/admin/actions/runners":
			_, _ = w.Write([]byte(`{
				"runners": [
					{
						"id": 10,
						"name": "linux-box-1",
						"status": "online",
						"busy": true,
						"ephemeral": false,
						"version": "0.2.11",
						"last_online": "2026-12-22T18:00:00Z",
						"labels": [{"id": 1, "name": "ci-general"}, {"id": 2, "name": "linux-amd64"}]
					},
					{
						"id": 11,
						"name": "stale-runner",
						"status": "offline",
						"busy": false,
						"last_online": "2026-12-10T00:00:00Z",
						"labels": ["gpu-heavy", "gpu-heavy"]
					}
				]
			}`))
		case "/api/v1/orgs/acme/actions/runners":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"must be org admin"}`))
		case "/api/v1/repos/acme/app/actions/runners":
			_, _ = w.Write([]byte(`[{"id": 20, "name": "repo-runner", "status": "idle", "labels": ["self-hosted"]}]`))
		case "/api/v1/repos/acme/app/actions/jobs":
			handleTestRepoJobs(t, w, r)
		case "/api/v1/admin/actions/jobs":
			_, _ = w.Write([]byte(`{
				"jobs": [
					{
						"id": 601,
						"run_id": 100,
						"name": "build",
						"status": "in_progress",
						"labels": [{"name": "ci-general"}],
						"runner_id": 10,
						"runner_name": "linux-box-1",
						"html_url": "https://forge.example/acme/app/actions/runs/100/jobs/601",
						"created_at": "2026-12-22T18:00:00Z",
						"started_at": "2026-12-22T18:00:10Z"
					}
				]
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
}

func handleTestRepoJobs(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()
	if r.URL.Query().Get("status") == "running" {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"message":"invalid status"}`))
		return
	}
	if r.URL.Query().Get("sort") != "id" || r.URL.Query().Get("order") != "desc" {
		t.Errorf("unexpected query params: %s", r.URL.RawQuery)
	}
	_, _ = w.Write([]byte(`{
		"jobs": [
			{
				"id": 501,
				"run_id": 99,
				"name": "test-go",
				"status": "queued",
				"labels": ["ci-general"],
				"runner_id": 0,
				"created_at": "2026-12-22T18:01:00Z"
			}
		]
	}`))
}

func TestRunnerInspectorListRunnersAndJobs(t *testing.T) {
	srv := newRunnerInspectorTestServer(t)
	defer srv.Close()

	cli := NewClient(srv.URL, "secret-token", srv.Client())
	ctx := context.Background()

	adminRunners, err := cli.ListAdminRunners(ctx)
	if err != nil || len(adminRunners) != 2 {
		t.Fatalf("ListAdminRunners: got %d err=%v", len(adminRunners), err)
	}
	if !adminRunners[0].Online || !adminRunners[0].Busy || len(adminRunners[0].Labels) != 2 {
		t.Fatalf("unexpected runner[0]: %+v", adminRunners[0])
	}
	if adminRunners[1].Online || len(adminRunners[1].Labels) != 1 || adminRunners[1].Labels[0] != "gpu-heavy" {
		t.Fatalf("unexpected runner[1]: %+v", adminRunners[1])
	}
	if _, err := cli.ListOrgRunners(ctx, "acme"); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Fatalf("expected ErrPermissionDenied for 403 org runners, got %v", err)
	}

	repoRunners, err := cli.ListRepoRunners(ctx, "acme", "app")
	if err != nil || len(repoRunners) != 1 || !repoRunners[0].Online || repoRunners[0].Scope != "repo" {
		t.Fatalf("unexpected repo runners: %+v err=%v", repoRunners, err)
	}
	repoJobs, err := cli.ListRepoJobs(ctx, "acme", "app", "running", 25)
	if err != nil || len(repoJobs) != 1 || repoJobs[0].RepoFullName != "acme/app" {
		t.Fatalf("unexpected repo jobs: %+v err=%v", repoJobs, err)
	}
	adminJobs, err := cli.ListAdminJobs(ctx, "in_progress", 50)
	if err != nil || len(adminJobs) != 1 || adminJobs[0].RepoFullName != "acme/app" || adminJobs[0].RunnerID != 10 {
		t.Fatalf("unexpected admin jobs: %+v err=%v", adminJobs, err)
	}
}
