package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/handler"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/railclient"
	"github.com/GeWuYou/mergerail/internal/router"
	"github.com/GeWuYou/mergerail/internal/scheduler"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
	"github.com/gin-gonic/gin"
)

func newLanesTestEnv(t *testing.T) (http.Handler, *handler.Server, *sqlite.Store) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "lanes.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	fc := stubForge{}
	pm, err := policy.NewManager(ctx, st, fc, nil)
	if err != nil {
		t.Fatalf("policy manager: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := scheduler.NewEngine(st, fc, pm, nil, logger)
	_, _ = eng.ProbeForge(ctx)

	srv := handler.NewServer("test", "http://gitea:3000", "admin-secret", st, pm, eng, nil)
	r := router.New(srv, nil, httpresponse.NewWriter(logger), router.Options{WebEnabled: false})
	return r, srv, st
}

func TestRepoOverrideLanesRoundTripAndMCPBackend(t *testing.T) {
	r, srv, st := newLanesTestEnv(t)

	lanes := []generated.QueueLane{
		{Name: "frontend", Paths: []string{"web/**"}},
		{Name: "backend", Paths: []string{"api/**", "pkg/**"}},
	}
	body, err := json.Marshal(generated.RepoOverride{
		RepoFullName: "acme/mono",
		Lanes:        &lanes,
	})
	if err != nil {
		t.Fatalf("marshal override: %v", err)
	}

	putReq := httptest.NewRequest(http.MethodPut, "/api/v1/policies/repos/acme/mono", bytes.NewReader(body))
	putReq.Header.Set("Authorization", "Bearer admin-secret")
	putReq.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, putReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT repo override expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var saved generated.RepoOverride
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
		t.Fatalf("decode saved override: %v", err)
	}
	if saved.Lanes == nil || len(*saved.Lanes) != 2 || (*saved.Lanes)[0].Name != "frontend" || len((*saved.Lanes)[1].Paths) != 2 {
		t.Fatalf("unexpected saved lanes: %+v", saved.Lanes)
	}

	listReq := httptest.NewRequest(http.MethodGet, "/api/v1/policies/repos", nil)
	listReq.Header.Set("Authorization", "Bearer admin-secret")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, listReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET repo overrides expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var listResp generated.RepoOverrideListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode repo override list: %v", err)
	}
	if len(listResp.Overrides) != 1 || listResp.Overrides[0].Lanes == nil || len(*listResp.Overrides[0].Lanes) != 2 {
		t.Fatalf("expected lanes round-tripped in list response, got %+v", listResp.Overrides)
	}

	// Reserved lane name "shared" must be rejected.
	badLanes := []generated.QueueLane{{Name: "shared", Paths: []string{"**"}}}
	badBody, _ := json.Marshal(generated.RepoOverride{RepoFullName: "acme/mono", Lanes: &badLanes})
	badReq := httptest.NewRequest(http.MethodPut, "/api/v1/policies/repos/acme/mono", bytes.NewReader(badBody))
	badReq.Header.Set("Authorization", "Bearer admin-secret")
	badReq.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, badReq)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for reserved lane name, got %d body=%s", rec.Code, rec.Body.String())
	}

	// In-process MCP backend PatchRepoOverride must also apply Lanes.
	ctx := context.Background()
	adminUser, err := st.EnsureBreakGlassUser(ctx)
	if err != nil {
		t.Fatalf("EnsureBreakGlassUser: %v", err)
	}
	actCtx := auth.WithActor(ctx, &auth.Actor{
		UserID:       adminUser.ID,
		Username:     adminUser.Username,
		Role:         auth.RoleAdmin,
		Capabilities: auth.CapabilitiesForRole(auth.RoleAdmin),
	})
	mcpLanes := []generated.QueueLane{{Name: "docs", Paths: []string{"docs/**"}}}
	patched, err := handler.NewMCPBackend(srv).PatchRepoOverride(actCtx, "acme", "mono", railclient.RepoOverridePatch{
		Lanes: &mcpLanes,
	})
	if err != nil {
		t.Fatalf("MCP PatchRepoOverride: %v", err)
	}
	if patched.Lanes == nil || len(*patched.Lanes) != 1 || (*patched.Lanes)[0].Name != "docs" {
		t.Fatalf("unexpected MCP patched lanes: %+v", patched.Lanes)
	}
}

func TestQueueItemAndActiveBatchLaneDTOMapping(t *testing.T) {
	r, _, st := newLanesTestEnv(t)
	ctx := context.Background()
	now := time.Now().UTC()

	for _, it := range []domain.QueueItem{
		{
			RepoFullName:     "acme/mono",
			PRNumber:         10,
			BaseBranch:       "main",
			Lane:             "backend",
			HeadBranch:       "feat/api",
			HeadSHA:          "aaa111",
			Title:            "feat: api lane",
			Author:           "alice",
			State:            domain.StateWaitingCI,
			AutoResolveCount: 2,
			EnqueuedAt:       now.Add(-5 * time.Minute),
			StateEnteredAt:   now.Add(-2 * time.Minute),
			UpdatedAt:        now,
		},
		{
			RepoFullName:   "acme/mono",
			PRNumber:       11,
			BaseBranch:     "main",
			Lane:           "shared",
			HeadBranch:     "chore/deps",
			HeadSHA:        "bbb222",
			Title:          "chore: shared barrier",
			Author:         "bob",
			State:          domain.StateQueued,
			EnqueuedAt:     now.Add(-3 * time.Minute),
			StateEnteredAt: now.Add(-3 * time.Minute),
			UpdatedAt:      now,
		},
		{
			RepoFullName:   "acme/mono",
			PRNumber:       12,
			BaseBranch:     "main",
			HeadBranch:     "fix/plain",
			HeadSHA:        "ccc333",
			Title:          "fix: no lane",
			Author:         "carol",
			State:          domain.StateQueued,
			EnqueuedAt:     now.Add(-2 * time.Minute),
			StateEnteredAt: now.Add(-2 * time.Minute),
			UpdatedAt:      now,
		},
	} {
		if _, err := st.UpsertQueueItem(ctx, it); err != nil {
			t.Fatalf("UpsertQueueItem #%d: %v", it.PRNumber, err)
		}
	}

	if _, err := st.CreateBatch(ctx, domain.QueueBatch{
		RepoFullName:   "acme/mono",
		BaseBranch:     "main",
		Lane:           "frontend",
		BaseSHA:        "base000",
		BatchBranch:    "mq-batch-lane",
		BatchPRNumber:  99,
		BatchHeadSHA:   "batch999",
		State:          domain.BatchWaitingCI,
		MemberPRs:      []int{21, 22},
		CreatedAt:      now.Add(-1 * time.Minute),
		StateEnteredAt: now.Add(-1 * time.Minute),
		UpdatedAt:      now,
	}); err != nil {
		t.Fatalf("CreateBatch: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/queues/acme/mono", nil)
	req.Header.Set("Authorization", "Bearer admin-secret")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET repo queue expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	var view generated.RepoQueueView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatalf("decode repo queue view: %v", err)
	}
	if view.ActiveHead == nil || view.ActiveHead.Lane == nil || *view.ActiveHead.Lane != "backend" {
		t.Fatalf("expected active_head lane=backend, got %+v", view.ActiveHead)
	}
	if view.ActiveHead.AutoResolveCount == nil || *view.ActiveHead.AutoResolveCount != 2 {
		t.Fatalf("expected active_head auto_resolve_count=2, got %+v", view.ActiveHead.AutoResolveCount)
	}
	if view.ActiveBatch == nil || view.ActiveBatch.Lane == nil || *view.ActiveBatch.Lane != "frontend" {
		t.Fatalf("expected active_batch lane=frontend, got %+v", view.ActiveBatch)
	}
	if len(view.Items) != 2 {
		t.Fatalf("expected 2 waiting items, got %d", len(view.Items))
	}
	if view.Items[0].Lane == nil || *view.Items[0].Lane != "shared" || view.Items[0].AutoResolveCount != nil {
		t.Fatalf("expected first waiting item lane=shared and nil auto_resolve_count, got %+v", view.Items[0])
	}
	if view.Items[1].Lane != nil || view.Items[1].AutoResolveCount != nil {
		t.Fatalf("expected second waiting item nil lane and nil auto_resolve_count, got %+v", view.Items[1])
	}
}
