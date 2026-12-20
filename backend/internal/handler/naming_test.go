package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/handler"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
	"github.com/GeWuYou/mergerail/internal/mcpserver"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/router"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
	"github.com/gin-gonic/gin"
)

type namingTestHarness struct {
	srv     *handler.Server
	eng     http.Handler
	pm      *policy.Manager
	st      *sqlite.Store
	wantRef string
}

func (h namingTestHarness) doReq(method, path string, body any) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Authorization", "Bearer secret-admin")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.eng.ServeHTTP(rec, req)
	return rec
}

func TestNamingHTTPAndMCPWorkflow(t *testing.T) {
	h := newNamingTestHarness(t)
	assertNamingCatalogAndPreview(t, h)
	assertNamingPatchAndAudit(t, h)
	assertNamingMCPWorkflow(t, h)
}

func newNamingTestHarness(t *testing.T) namingTestHarness {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "naming.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	fc := stubForge{}
	pm, err := policy.NewManager(ctx, st, fc, nil)
	if err != nil {
		t.Fatalf("policy manager: %v", err)
	}
	srv := handler.NewServer("test", "https://forge.example.com", "secret-admin", st, pm, nil, nil)
	eng := router.New(srv, nil, httpresponse.NewWriter(nil), router.Options{})

	// Seed a live batch + queue item so repo-scoped preview exercises live_candidate sampling.
	now := time.Now().UTC()
	if _, err := st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName:   "acme/app",
		PRNumber:       495,
		BaseBranch:     "main",
		HeadBranch:     "feat/overdrive",
		HeadSHA:        "1234567890abcdef",
		Title:          "feat(core): ship overdrive",
		State:          domain.StateWaitingCI,
		EnqueuedAt:     now,
		StateEnteredAt: now,
		UpdatedAt:      now,
	}); err != nil {
		t.Fatalf("upsert queue item: %v", err)
	}
	batch, err := st.CreateBatch(ctx, domain.QueueBatch{
		RepoFullName:   "acme/app",
		BaseBranch:     "main",
		BaseSHA:        "abcdef1234567890",
		BatchBranch:    "mq-batch-1",
		State:          domain.BatchWaitingCI,
		MemberPRs:      []int{495},
		CreatedAt:      now,
		StateEnteredAt: now,
		UpdatedAt:      now,
	})
	if err != nil {
		t.Fatalf("create batch: %v", err)
	}
	return namingTestHarness{
		srv:     srv,
		eng:     eng,
		pm:      pm,
		st:      st,
		wantRef: domain.FormatCandidateRef(batch.ID),
	}
}

func assertNamingCatalogAndPreview(t *testing.T, h namingTestHarness) {
	t.Helper()
	catRec := h.doReq(http.MethodGet, "/api/v1/naming/catalog?repo=acme/app", nil)
	if catRec.Code != http.StatusOK {
		t.Fatalf("catalog status=%d body=%s", catRec.Code, catRec.Body.String())
	}
	var cat generated.NamingCatalogResponse
	if err := json.Unmarshal(catRec.Body.Bytes(), &cat); err != nil {
		t.Fatalf("decode catalog: %v", err)
	}
	if len(cat.Effective) != 5 || len(cat.Presets) != 4 || len(cat.Refs) < 7 {
		t.Fatalf("unexpected catalog counts: eff=%d presets=%d refs=%d", len(cat.Effective), len(cat.Presets), len(cat.Refs))
	}

	prevRec := h.doReq(http.MethodPost, "/api/v1/naming/preview", map[string]any{
		"slot":     "candidate_pr_title",
		"template": "[MergeRail] {kind} {ref} · {members} → {base}",
		"repo":     "acme/app",
	})
	if prevRec.Code != http.StatusOK {
		t.Fatalf("preview status=%d body=%s", prevRec.Code, prevRec.Body.String())
	}
	var prev generated.NamingPreviewResponse
	_ = json.Unmarshal(prevRec.Body.Bytes(), &prev)
	if !prev.Valid || prev.SampleSource != generated.LiveCandidate || !strings.Contains(prev.Rendered, h.wantRef) {
		t.Fatalf("unexpected live preview: %+v", prev)
	}

	badPrevRec := h.doReq(http.MethodPost, "/api/v1/naming/preview", map[string]any{
		"slot":     "candidate_pr_title",
		"template": "[MergeRail] #{ref} {batch_id}",
	})
	var badPrev generated.NamingPreviewResponse
	_ = json.Unmarshal(badPrevRec.Body.Bytes(), &badPrev)
	if badPrev.Valid || len(badPrev.Errors) < 2 {
		t.Fatalf("expected invalid preview with multiple structured errors, got %+v", badPrev)
	}
}

func assertNamingPatchAndAudit(t *testing.T, h namingTestHarness) {
	t.Helper()
	dryRec := h.doReq(http.MethodPatch, "/api/v1/naming", map[string]any{
		"scope":   "global",
		"dry_run": true,
		"templates": map[string]any{
			"candidate_pr_title": "chore(mq): {members} ({ref})",
		},
	})
	if dryRec.Code != http.StatusOK {
		t.Fatalf("dry-run status=%d body=%s", dryRec.Code, dryRec.Body.String())
	}
	var dryResp generated.UpdateNamingResponse
	_ = json.Unmarshal(dryRec.Body.Bytes(), &dryResp)
	if dryResp.Applied || len(dryResp.Changes) != 1 {
		t.Fatalf("expected unapplied dry-run with 1 change, got %+v", dryResp)
	}
	if h.pm.Global().Naming.CandidatePRTitle != nil {
		t.Fatal("dry-run must not mutate persisted global naming")
	}

	applyRec := h.doReq(http.MethodPatch, "/api/v1/naming", map[string]any{
		"scope": "global",
		"templates": map[string]any{
			"candidate_pr_title": "chore(mq): {members} ({ref})",
			"merge_commit_body":  "",
		},
	})
	if applyRec.Code != http.StatusOK {
		t.Fatalf("apply status=%d body=%s", applyRec.Code, applyRec.Body.String())
	}
	if got := h.pm.Global().EffectiveNaming(domain.SlotMergeCommitBody); got != "" {
		t.Fatalf("expected empty merge_commit_body persisted, got %q", got)
	}
	audits, total, err := h.st.ListSecurityAudits(context.Background(), domain.SecurityAuditFilter{Action: string(domain.AuditActionPolicyNamingUpdated)})
	if err != nil || total != 1 || len(audits) != 1 {
		t.Fatalf("expected 1 policy.naming_updated audit entry, got total=%d len=%d err=%v", total, len(audits), err)
	}
}

func assertNamingMCPWorkflow(t *testing.T, h namingTestHarness) {
	t.Helper()
	mcpSrv := mcpserver.New(handler.NewMCPBackend(h.srv), "test")
	adminActor := auth.Actor{
		UserID:       "0195b4e2-3d9a-7000-8000-000000000001",
		Username:     "ai-agent",
		DisplayName:  "AI Agent",
		Role:         auth.RoleAdmin,
		AuthMethod:   "api_token",
		Capabilities: []auth.Capability{auth.CapPoliciesRead, auth.CapPoliciesWrite},
	}
	mcpCtx := auth.WithActor(context.Background(), &adminActor)

	callMCP := func(name string, args map[string]any) (string, bool) {
		payload, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "tools/call",
			"params": map[string]any{
				"name":      name,
				"arguments": args,
			},
		})
		respBytes, _, _, _, parseErr := mcpSrv.HandleMessage(mcpCtx, payload)
		if parseErr {
			t.Fatalf("mcp parse error for %s", name)
		}
		var env struct {
			Result struct {
				IsError bool `json:"isError"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
		}
		_ = json.Unmarshal(respBytes, &env)
		text := ""
		if len(env.Result.Content) > 0 {
			text = env.Result.Content[0].Text
		}
		return text, env.Result.IsError
	}

	getText, isErr := callMCP("mq_get_naming", map[string]any{"repo": "acme/app"})
	if isErr || !strings.Contains(getText, "chore(mq): {members} ({ref})") {
		t.Fatalf("mq_get_naming failed: isErr=%v text=%s", isErr, getText)
	}

	resetText, isErr := callMCP("mq_set_naming", map[string]any{
		"scope": "global",
		"templates": map[string]any{
			"candidate_pr_title": nil,
		},
	})
	if isErr || !strings.Contains(resetText, `"source_after": "default"`) {
		t.Fatalf("mq_set_naming null reset failed: isErr=%v text=%s", isErr, resetText)
	}
	if h.pm.Global().Naming.CandidatePRTitle != nil {
		t.Fatal("expected candidate_pr_title to be reset to nil")
	}

	badText, isErr := callMCP("mq_set_naming", map[string]any{
		"scope": "global",
		"templates": map[string]any{
			"candidate_pr_title": "[Bad] #{ref}",
		},
	})
	if !isErr || !strings.Contains(badText, "naming.hash_before_internal_ref") {
		t.Fatalf("expected structured validation error from mq_set_naming, got isErr=%v text=%s", isErr, badText)
	}
}
