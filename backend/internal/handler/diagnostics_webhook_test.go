package handler_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/handler"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/router"
	"github.com/GeWuYou/mergerail/internal/scheduler"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
)

type repoDiagnosticForge struct {
	stubForge
	repos           []forge.Repository
	listCalls       int
	protectionCalls int
}

func (f *repoDiagnosticForge) ListAccessibleRepos(context.Context) ([]forge.Repository, error) {
	f.listCalls++
	return f.repos, nil
}

func (f *repoDiagnosticForge) GetRepo(_ context.Context, owner, repo string) (forge.Repository, error) {
	for _, entry := range f.repos {
		if strings.EqualFold(entry.FullName, owner+"/"+repo) {
			return entry, nil
		}
	}
	return forge.Repository{}, domain.ErrNotFound
}

func (f *repoDiagnosticForge) ListBranchProtections(context.Context, string, string) ([]forge.BranchProtection, error) {
	f.protectionCalls++
	return nil, nil
}

func newRepoDiagnosticRouter(t *testing.T, fc *repoDiagnosticForge) (http.Handler, *sqlite.Store) {
	t.Helper()
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "repo-diagnostic.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	pm, err := policy.NewManager(ctx, st, fc, nil)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := scheduler.NewEngine(st, fc, pm, nil, logger)
	srv := handler.NewServer("test", "http://forge.example", "fixture-token", st, pm, eng, nil)
	return router.New(srv, nil, httpresponse.NewWriter(logger), router.Options{WebEnabled: false}), st
}

func getRepoDiagnosticResponse(t *testing.T, r http.Handler, path string) []byte {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Authorization", "Bearer fixture-token")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s returned %d: %s", path, rec.Code, rec.Body.String())
	}
	return rec.Body.Bytes()
}

func TestDiagnosticBriefReturnsOnlyRetainedAcceptedEvidenceForSelectedRepo(t *testing.T) {
	r, st := newRepoDiagnosticRouter(t, &repoDiagnosticForge{repos: []forge.Repository{
		{FullName: "Example/Sample", DefaultBranch: "main"},
		{FullName: "example/old", DefaultBranch: "main"},
		{FullName: "example/unseen", DefaultBranch: "main"},
	}})
	now := time.Now().UTC()
	recent := now.Add(-time.Hour)
	old := now.Add(-25 * time.Hour)
	seedDiagnosticWebhookDeliveries(t, st, now, recent, old)

	for _, tc := range []struct {
		name string
		repo string
		want *generated.RepoWebhookEvidence
	}{
		{
			name: "recent accepted receipt ignores later unrelated and nonaccepted records",
			repo: "example/sample",
			want: &generated.RepoWebhookEvidence{RepoFullName: "Example/Sample", Event: "pull_request_label", ReceivedAt: recent},
		},
		{
			name: "old receipt remains visible and stale",
			repo: "example/old",
			want: &generated.RepoWebhookEvidence{RepoFullName: "example/old", Event: "workflow_run", ReceivedAt: old, Stale: true},
		},
		{name: "no recorded acceptance for this repository", repo: "example/unseen"},
		{name: "unfiltered does not expose the global latest receipt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertDiagnosticWebhookEvidence(t, r, tc.repo, tc.want)
		})
	}
}

func seedDiagnosticWebhookDeliveries(t *testing.T, st *sqlite.Store, now, recent, old time.Time) {
	t.Helper()
	for _, event := range []domain.WebhookDelivery{
		{RepoFullName: "Example/Sample", Event: "push", Outcome: "accepted", CreatedAt: recent.Add(-time.Minute)},
		{RepoFullName: "Example/Sample", Event: "pull_request", EventType: "pull_request_label", Outcome: "accepted", CreatedAt: recent},
		{RepoFullName: "Example/Sample", Event: "status", Outcome: "ignored", CreatedAt: now},
		{RepoFullName: "example/old", Event: "workflow_run", Outcome: "accepted", CreatedAt: old},
		{RepoFullName: "example/unseen", Event: "status", Outcome: "invalid_signature", CreatedAt: now},
		{RepoFullName: "example/other", Event: "push", Outcome: "accepted", CreatedAt: now},
	} {
		if err := st.AppendWebhookDelivery(context.Background(), event); err != nil {
			t.Fatal(err)
		}
	}
}

func assertDiagnosticWebhookEvidence(t *testing.T, r http.Handler, repo string, want *generated.RepoWebhookEvidence) {
	t.Helper()
	path := "/api/v1/diagnostics/brief"
	if repo != "" {
		path += "?window=24h&repo=" + url.QueryEscape(repo)
	}
	var brief generated.DiagnosticBriefResponse
	if err := json.Unmarshal(getRepoDiagnosticResponse(t, r, path), &brief); err != nil {
		t.Fatal(err)
	}
	got := brief.RepoWebhookEvidence
	if want == nil {
		if got != nil {
			t.Fatalf("expected no repository webhook evidence, got %+v", got)
		}
		return
	}
	if got == nil || *got != *want {
		t.Fatalf("webhook evidence got %+v, want %+v", got, want)
	}
}

func TestRepositoryListForgeFanout(t *testing.T) {
	for _, tc := range []struct {
		name     string
		requests int
	}{
		{name: "original one-minute page cadence", requests: 3},
		{name: "explicit one-minute page cadence", requests: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fc := &repoDiagnosticForge{repos: []forge.Repository{
				{FullName: "example/sample", DefaultBranch: "main"},
			}}
			r, _ := newRepoDiagnosticRouter(t, fc)
			for range tc.requests {
				getRepoDiagnosticResponse(t, r, "/api/v1/repos")
			}
			t.Logf("GET /repos=%d ListAccessibleRepos=%d ListBranchProtections=%d", tc.requests, fc.listCalls, fc.protectionCalls)
			if fc.listCalls != tc.requests || fc.protectionCalls != tc.requests*len(fc.repos) {
				t.Fatalf("unexpected fixture fanout: list=%d protection=%d", fc.listCalls, fc.protectionCalls)
			}
		})
	}
}
