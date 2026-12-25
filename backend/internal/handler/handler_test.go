package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/handler"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
	"github.com/GeWuYou/mergerail/internal/metrics"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/router"
	"github.com/GeWuYou/mergerail/internal/scheduler"
	"github.com/GeWuYou/mergerail/internal/store"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
	"github.com/gin-gonic/gin"
)

type stubForge struct {
	forge.Client
}

func (stubForge) GetCurrentUser(context.Context) (forge.User, error) {
	return forge.User{ID: 1, Login: "merge-queue-bot"}, nil
}
func (stubForge) ListAccessibleRepos(context.Context) ([]forge.Repository, error) {
	return nil, nil
}
func (stubForge) GetFileContent(context.Context, string, string, string, string) ([]byte, bool, error) {
	return nil, false, nil
}
func (stubForge) GetPull(_ context.Context, _, _ string, n int) (forge.PullRequest, error) {
	return forge.PullRequest{Number: n, State: "open", BaseBranch: "main", HeadSHA: "abc1234"}, nil
}
func (stubForge) ListLabels(context.Context, string, string) ([]forge.Label, error) {
	return []forge.Label{{ID: 1, Name: "merge-queue"}, {ID: 2, Name: "merge-queue:failed"}}, nil
}
func (stubForge) AddIssueLabels(context.Context, string, string, int, []int64) error { return nil }
func (stubForge) RemoveIssueLabel(context.Context, string, string, int, int64) error { return nil }

func TestHandlerAuthAndPolicyHotReload(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = st.Close() }()

	fc := stubForge{}
	pm, err := policy.NewManager(ctx, st, fc, nil)
	if err != nil {
		t.Fatalf("new policy manager: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := scheduler.NewEngine(st, fc, pm, nil, logger)
	_, _ = eng.ProbeForge(ctx)

	srv := handler.NewServer("test", "http://gitea:3000", "admin-secret", st, pm, eng, nil)
	r := router.New(srv, nil, httpresponse.NewWriter(logger), router.Options{WebEnabled: false})

	// Unauthenticated health succeeds.
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("health expected 200, got %d", rec.Code)
	}

	// Protected endpoint without token -> 401.
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/overview", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("overview without auth expected 401, got %d", rec.Code)
	}

	// Protected endpoint with Bearer token -> 200.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/policies/global", nil)
	req.Header.Set("Authorization", "Bearer admin-secret")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("get global policy expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	var gp domain.GlobalPolicy
	if err := json.Unmarshal(rec.Body.Bytes(), &gp); err != nil {
		t.Fatalf("decode global policy: %v", err)
	}
	gp.DryRun = false
	body, _ := json.Marshal(gp)
	putReq := httptest.NewRequest(http.MethodPut, "/api/v1/policies/global", bytes.NewReader(body))
	putReq.Header.Set("Authorization", "Bearer admin-secret")
	putReq.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, putReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("update global policy expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	if pm.Global().DryRun {
		t.Fatal("expected hot-reloaded DryRun=false")
	}

	// System update endpoint requires auth and returns 200 with token.
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/system/update", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("system update without auth expected 401, got %d", rec.Code)
	}
	updReq := httptest.NewRequest(http.MethodGet, "/api/v1/system/update", nil)
	updReq.Header.Set("Authorization", "Bearer admin-secret")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, updReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("system update with auth expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func seedAnalyticsFixtures(ctx context.Context, st *sqlite.Store, now time.Time) {
	_ = st.UpsertKnownRepo(ctx, domain.KnownRepo{FullName: "gewuyou/CoreGrid", DefaultBranch: "main", DefaultMergeStyle: "merge", LastSeenAt: now})
	for _, spec := range []struct {
		pr       int
		state    domain.QueueState
		leadMin  int
		waitMin  int
		ciMin    int
		updates  int
		mergedMQ bool
		cat      domain.EjectCategory
		errMsg   string
	}{
		{101, domain.StateMerged, 6, 1, 5, 1, true, "", ""},
		{102, domain.StateMerged, 10, 2, 8, 2, true, "", ""},
		{103, domain.StateEjected, 4, 1, 3, 1, false, domain.EjectConflict, "Merge conflict against main"},
	} {
		enq := now.Add(-time.Duration(spec.leadMin+30) * time.Minute)
		comp := enq.Add(time.Duration(spec.leadMin) * time.Minute)
		prom := enq.Add(time.Duration(spec.waitMin) * time.Minute)
		ciAt := comp.Add(-time.Duration(spec.ciMin) * time.Minute)
		_, _ = st.UpsertQueueItem(ctx, domain.QueueItem{
			RepoFullName: "gewuyou/CoreGrid", PRNumber: spec.pr, BaseBranch: "main", HeadBranch: "feat/x",
			HeadSHA: "abc1234", Title: "Sample PR", State: spec.state, BranchUpdateCount: spec.updates,
			MergedByQueue: spec.mergedMQ, EjectCategory: spec.cat, LastError: spec.errMsg,
			EnqueuedAt: enq, PromotedAt: prom, CIStartedAt: ciAt, CompletedAt: comp, StateEnteredAt: comp, UpdatedAt: comp,
		})
	}
	for _, ev := range []domain.AuditEvent{
		{RepoFullName: "gewuyou/CoreGrid", PRNumber: 101, Kind: "branch_updated", Message: "Updated branch", CreatedAt: now.Add(-20 * time.Minute)},
		{RepoFullName: "gewuyou/CoreGrid", PRNumber: 101, Kind: "merged", Message: "Merged #101", CreatedAt: now.Add(-18 * time.Minute)},
		{RepoFullName: "gewuyou/CoreGrid", PRNumber: 101, Kind: "superseded_main_ci_cancelled", Message: "Cancelled main CI", CreatedAt: now.Add(-17 * time.Minute)},
		{RepoFullName: "gewuyou/CoreGrid", PRNumber: 102, Kind: "merged", Message: "Merged #102", CreatedAt: now.Add(-12 * time.Minute)},
		{RepoFullName: "gewuyou/CoreGrid", PRNumber: 103, Kind: "ejected", Message: "Merge conflict", CreatedAt: now.Add(-5 * time.Minute)},
	} {
		_ = st.AppendEvent(ctx, ev)
	}
	_ = st.AppendWebhookDelivery(ctx, domain.WebhookDelivery{
		Event: "pull_request", RepoFullName: "gewuyou/CoreGrid", Outcome: "accepted", Message: "ok", CreatedAt: now.Add(-2 * time.Minute),
	})
	_, _ = st.CreateBatch(ctx, domain.QueueBatch{
		RepoFullName: "gewuyou/CoreGrid", BaseBranch: "main", BaseSHA: "m0", BatchBranch: "mq-batch-1",
		BatchPRNumber: 901, BatchHeadSHA: "bsha1", State: domain.BatchMerged,
		MemberPRs: []int{101, 102}, CreatedAt: now.Add(-15 * time.Minute), CompletedAt: now.Add(-12 * time.Minute),
	})
}

func assertPopulatedAnalyticsResponse(t *testing.T, r http.Handler) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/analytics?window=24h", nil)
	req.Header.Set("Authorization", "Bearer admin-secret")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("populated analytics expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var popResp generated.AnalyticsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &popResp); err != nil {
		t.Fatalf("decode populated analytics: %v", err)
	}
	if popResp.Summary.MergedByQueue != 2 || popResp.Summary.EjectedTotal != 1 || popResp.Summary.BranchUpdates != 1 || popResp.Summary.CancelledMainCi != 1 {
		t.Fatalf("unexpected analytics summary: %+v", popResp.Summary)
	}
	if popResp.Summary.AutomatedActions != 5 || popResp.Summary.AvgLeadTimeSec == nil || *popResp.Summary.AvgLeadTimeSec != 480 {
		t.Fatalf("unexpected automated_actions or lead time: %+v", popResp.Summary)
	}
	if len(popResp.Trends) != 24 || len(popResp.EjectionReasons) != 1 || popResp.EjectionReasons[0].Category != generated.EjectCategoryConflict {
		t.Fatalf("unexpected trends/ejections: trends=%d reasons=%+v", len(popResp.Trends), popResp.EjectionReasons)
	}
	if popResp.Webhook.Received24H != 1 || popResp.Webhook.Accepted24H != 1 {
		t.Fatalf("unexpected webhook telemetry: %+v", popResp.Webhook)
	}
	if popResp.Summary.BatchesCreated == nil || *popResp.Summary.BatchesCreated != 1 ||
		popResp.Summary.BatchesMerged == nil || *popResp.Summary.BatchesMerged != 1 ||
		popResp.Summary.PrsMergedInBatches == nil || *popResp.Summary.PrsMergedInBatches != 2 ||
		popResp.Summary.BatchCiRunsSaved == nil || *popResp.Summary.BatchCiRunsSaved != 1 {
		t.Fatalf("unexpected batch ROI metrics: %+v", popResp.Summary)
	}
}

func assertAnalyticsMetricsAndActions(t *testing.T, r http.Handler, srv *handler.Server, logger *slog.Logger) {
	t.Helper()
	hReq := httptest.NewRequest(http.MethodGet, "/api/v1/queues/history?state=EJECTED&limit=10", nil)
	hReq.Header.Set("Authorization", "Bearer admin-secret")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, hReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("queue history expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var histResp generated.QueueHistoryResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &histResp); err != nil {
		t.Fatalf("decode queue history: %v", err)
	}
	if histResp.Total != 1 || len(histResp.Items) != 1 || histResp.Items[0].PrNumber != 103 {
		t.Fatalf("unexpected queue history: %+v", histResp)
	}

	recAllReq := httptest.NewRequest(http.MethodPost, "/api/v1/queues/reconcile-all", nil)
	recAllReq.Header.Set("Authorization", "Bearer admin-secret")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, recAllReq)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("reconcile-all expected 202, got %d", rec.Code)
	}

	retryReq := httptest.NewRequest(http.MethodPost, "/api/v1/queues/gewuyou/CoreGrid/items/103/retry", nil)
	retryReq.Header.Set("Authorization", "Bearer admin-secret")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, retryReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("retry expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("/metrics without token expected 401, got %d", rec.Code)
	}
	mReq := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	mReq.Header.Set("Authorization", "Bearer admin-secret")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, mReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("/metrics with token expected 200, got %d", rec.Code)
	}
	metricsBody := rec.Body.String()
	for _, needle := range []string{
		`mergerail_info{version="v0.4.0",forge_type="gitea",bot_login="merge-queue-bot"} 1`,
		`mergerail_events_total{kind="merged"} 2`,
		`mergerail_ejected_by_category_total{category="conflict"} 1`,
		`mergerail_webhook_deliveries_total{outcome="accepted"} 1`,
		`mergerail_lead_time_seconds_avg`,
	} {
		if !strings.Contains(metricsBody, needle) {
			t.Fatalf("expected /metrics to contain %q, got:\n%s", needle, metricsBody)
		}
	}

	rDisabled := router.New(srv, nil, httpresponse.NewWriter(logger), router.Options{WebEnabled: false, MetricsEnabled: false})
	rec = httptest.NewRecorder()
	rDisabled.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("disabled /metrics expected 404, got %d", rec.Code)
	}
}

func TestAnalyticsHistoryReconcileRetryAndPrometheusMetrics(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "analytics.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = st.Close() }()

	fc := stubForge{}
	pm, err := policy.NewManager(ctx, st, fc, nil)
	if err != nil {
		t.Fatalf("new policy manager: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := scheduler.NewEngine(st, fc, pm, nil, logger)
	_, _ = eng.ProbeForge(ctx)

	srv := handler.NewServer("v0.4.0", "http://gitea:3000", "admin-secret", st, pm, eng, nil)
	r := router.New(srv, nil, httpresponse.NewWriter(logger), router.Options{
		WebEnabled:     false,
		MetricsEnabled: true,
		MetricsHandler: metrics.NewHandler("v0.4.0", "gitea", st, pm, eng),
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/analytics?window=7d&tz_offset_min=480", nil)
	req.Header.Set("Authorization", "Bearer admin-secret")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("empty analytics expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var emptyResp generated.AnalyticsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &emptyResp); err != nil {
		t.Fatalf("decode empty analytics: %v", err)
	}
	if emptyResp.Summary.MergeSuccessRate != nil || emptyResp.Summary.AvgLeadTimeSec != nil || len(emptyResp.Trends) != 7 {
		t.Fatalf("unexpected empty analytics response: summary=%+v trends=%d", emptyResp.Summary, len(emptyResp.Trends))
	}

	seedAnalyticsFixtures(ctx, st, time.Now().UTC())
	assertPopulatedAnalyticsResponse(t, r)
	assertAnalyticsMetricsAndActions(t, r, srv, logger)
}

func findCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, ck := range cookies {
		if ck.Name == name {
			return ck
		}
	}
	return nil
}

func assertDualTokenLoginAndReplayRevocation(t *testing.T, r http.Handler) {
	t.Helper()
	loginReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"token":"admin-secret"}`))
	loginReq.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, loginReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("login expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var loginResp generated.LoginResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &loginResp); err != nil {
		t.Fatalf("decode login response: %v", err)
	}
	if loginResp.AccessToken == "" || strings.Count(loginResp.AccessToken, ".") != 2 {
		t.Fatalf("expected HS256 JWT access_token, got %q", loginResp.AccessToken)
	}
	refreshCookie := findCookie(rec.Result().Cookies(), auth.RefreshCookieName)
	if refreshCookie == nil || !refreshCookie.HttpOnly || refreshCookie.Path != auth.RefreshCookiePath {
		t.Fatalf("expected HttpOnly %s cookie scoped to %s, got %+v", auth.RefreshCookieName, auth.RefreshCookiePath, refreshCookie)
	}
	if refreshCookie.Value == "admin-secret" || refreshCookie.Value == "" {
		t.Fatal("refresh cookie must be opaque random token, never raw MERGERAIL_ADMIN_TOKEN")
	}

	refReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", nil)
	refReq.AddCookie(refreshCookie)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, refReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	rotatedCookie := findCookie(rec.Result().Cookies(), auth.RefreshCookieName)
	if rotatedCookie == nil || rotatedCookie.Value == refreshCookie.Value {
		t.Fatal("expected rotated refresh cookie value")
	}
	replayReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", nil)
	replayReq.AddCookie(refreshCookie)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, replayReq)
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "token_reused") {
		t.Fatalf("expected 401 token_reused on replay, got %d body=%s", rec.Code, rec.Body.String())
	}
	postReplayReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", nil)
	postReplayReq.AddCookie(rotatedCookie)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, postReplayReq)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected rotated cookie rejected after family revocation, got %d", rec.Code)
	}
}

func assertServiceTokenRBACMatrix(t *testing.T, r http.Handler) {
	t.Helper()
	createToken := func(name, role string, scopes []string) string {
		t.Helper()
		payload, _ := json.Marshal(map[string]any{"name": name, "role": role, "scopes": scopes, "expires_in_days": 7})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/tokens", bytes.NewReader(payload))
		req.Header.Set("Authorization", "Bearer admin-secret")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusCreated {
			t.Fatalf("create %s token expected 201, got %d body=%s", name, w.Code, w.Body.String())
		}
		var out generated.CreateAPITokenResponse
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode create token response: %v", err)
		}
		return out.PlainToken
	}

	viewerTok := createToken("viewer-bot", "viewer", nil)
	operatorTok := createToken("operator-bot", "operator", nil)
	metricsOnlyTok := createToken("prom-only", "viewer", []string{"metrics.read"})

	for _, tc := range []struct {
		name   string
		method string
		path   string
		tok    string
		want   int
	}{
		{"viewer overview", http.MethodGet, "/api/v1/overview", viewerTok, http.StatusOK},
		{"operator overview", http.MethodGet, "/api/v1/overview", operatorTok, http.StatusOK},
		{"metrics-only overview", http.MethodGet, "/api/v1/overview", metricsOnlyTok, http.StatusForbidden},
		{"viewer reconcile", http.MethodPost, "/api/v1/queues/reconcile-all", viewerTok, http.StatusForbidden},
		{"operator reconcile", http.MethodPost, "/api/v1/queues/reconcile-all", operatorTok, http.StatusAccepted},
		{"operator users", http.MethodGet, "/api/v1/users", operatorTok, http.StatusForbidden},
		{"admin users", http.MethodGet, "/api/v1/users", "admin-secret", http.StatusOK},
		{"metrics-only /metrics", http.MethodGet, "/metrics", metricsOnlyTok, http.StatusOK},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.Header.Set("Authorization", "Bearer "+tc.tok)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Fatalf("%s expected %d, got %d body=%s", tc.name, tc.want, w.Code, w.Body.String())
		}
	}
}

func TestDualTokenAuthFlowAndRBACMatrix(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "dual-rbac.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = st.Close() }()

	fc := stubForge{}
	pm, err := policy.NewManager(ctx, st, fc, nil)
	if err != nil {
		t.Fatalf("new policy manager: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := scheduler.NewEngine(st, fc, pm, nil, logger)
	_, _ = eng.ProbeForge(ctx)

	srv := handler.NewServer("v0.5.0", "http://gitea:3000", "admin-secret", st, pm, eng, nil)
	r := router.New(srv, nil, httpresponse.NewWriter(logger), router.Options{
		WebEnabled:     false,
		MetricsEnabled: true,
		MetricsHandler: metrics.NewHandler("v0.5.0", "gitea", st, pm, eng),
	})

	assertDualTokenLoginAndReplayRevocation(t, r)
	assertServiceTokenRBACMatrix(t, r)
}

type failingRotateStore struct {
	store.Store
}

func (failingRotateStore) RotateAuthSession(context.Context, string, string, time.Time, string, string) (domain.AuthSession, string, error) {
	return domain.AuthSession{}, "", errors.New("simulated transient sqlite busy")
}

func TestRefreshAuthPreservesCookieOnTransientError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "refresh_err.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	wrapped := failingRotateStore{Store: st}
	fc := stubForge{}
	pm, err := policy.NewManager(ctx, wrapped, fc, nil)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := scheduler.NewEngine(wrapped, fc, pm, nil, logger)
	srv := handler.NewServer("test", "http://gitea:3000", "admin-secret", wrapped, pm, eng, nil)
	r := router.New(srv, nil, httpresponse.NewWriter(logger), router.Options{WebEnabled: false})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", nil)
	req.AddCookie(&http.Cookie{Name: auth.RefreshCookieName, Value: "valid-looking-cookie"})
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on transient store error, got %d body=%s", rec.Code, rec.Body.String())
	}
	for _, ck := range rec.Result().Cookies() {
		if ck.Name == auth.RefreshCookieName && ck.MaxAge < 0 {
			t.Fatalf("transient 500 must NOT clear %s cookie, got %+v", auth.RefreshCookieName, ck)
		}
	}
}

type linkTestForge struct {
	stubForge
	botRepos  map[string]forge.Repository
	userRepos []forge.Repository
	granted   []string
	bps       map[string][]forge.BranchProtection
}

func (f *linkTestForge) ListAccessibleRepos(context.Context) ([]forge.Repository, error) {
	out := make([]forge.Repository, 0, len(f.botRepos))
	for _, r := range f.botRepos {
		out = append(out, r)
	}
	return out, nil
}

func (f *linkTestForge) GetRepo(_ context.Context, owner, repo string) (forge.Repository, error) {
	if r, ok := f.botRepos[owner+"/"+repo]; ok {
		return r, nil
	}
	return forge.Repository{}, domain.ErrNotFound
}

func (f *linkTestForge) ListUserReposWithToken(context.Context, string) ([]forge.Repository, error) {
	return append([]forge.Repository(nil), f.userRepos...), nil
}

func (f *linkTestForge) AddCollaboratorWithToken(_ context.Context, _, owner, repo, collaborator, permission string) error {
	f.granted = append(f.granted, owner+"/"+repo+":"+collaborator+":"+permission)
	for _, ur := range f.userRepos {
		if ur.FullName == owner+"/"+repo {
			f.botRepos[ur.FullName] = ur
		}
	}
	return nil
}

func (f *linkTestForge) ListBranchProtections(_ context.Context, owner, repo string) ([]forge.BranchProtection, error) {
	return f.bps[owner+"/"+repo], nil
}

func (f *linkTestForge) ListOpenPulls(context.Context, string, string) ([]forge.PullRequest, error) {
	return nil, nil
}

func (f *linkTestForge) CreateLabel(_ context.Context, _, _, name, color, _ string) (forge.Label, error) {
	return forge.Label{ID: 99, Name: name, Color: color}, nil
}

func newLinkTestRouter(t *testing.T) (http.Handler, *policy.Manager) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "link.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	fc := &linkTestForge{
		botRepos: map[string]forge.Repository{
			"acme/app": {
				FullName:                  "acme/app",
				DefaultBranch:             "main",
				DefaultMergeStyle:         "merge",
				AllowFastForwardOnlyMerge: true,
				AllowManualMerge:          true,
				AutodetectManualMerge:     true,
				HTMLURL:                   "http://forge:3000/acme/app",
			},
		},
		userRepos: []forge.Repository{
			{
				FullName:      "acme/private-svc",
				DefaultBranch: "main",
				Private:       true,
				HTMLURL:       "http://forge:3000/acme/private-svc",
			},
		},
		bps: map[string][]forge.BranchProtection{
			"acme/app": {{
				RuleName:              "main",
				EnableStatusCheck:     true,
				StatusCheckContexts:   []string{"CI / test"},
				BlockOnOutdatedBranch: true,
			}},
		},
	}

	pm, err := policy.NewManager(ctx, st, fc, nil)
	if err != nil {
		t.Fatal(err)
	}
	gp := pm.Global()
	gp.RepoAllowlist = []string{"acme/app"}
	gp.DryRun = false
	gp.BatchEnabled = false
	gp.CancelQueuedPRCI = false
	if _, err := pm.UpdateGlobal(ctx, gp); err != nil {
		t.Fatal(err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := scheduler.NewEngine(st, fc, pm, nil, logger)
	_, _ = eng.ProbeForge(ctx)

	authSvc, err := auth.NewService(ctx, st, auth.Options{
		AdminToken:     "admin-secret",
		ForgeType:      "forgejo",
		ForgeURL:       "http://forge:3000",
		ForgePublicURL: "https://forge.example.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := handler.NewServer("v0.7.0-test", "http://forge:3000", "admin-secret", st, pm, eng, nil).WithForgeType("forgejo").WithAuthService(authSvc)
	return router.New(srv, nil, httpresponse.NewWriter(logger), router.Options{WebEnabled: false}), pm
}

func assertLinkTestDiagnosticBrief(t *testing.T, r http.Handler) {
	t.Helper()
	diagReq := httptest.NewRequest(http.MethodGet, "/api/v1/diagnostics/brief?window=7d", nil)
	diagReq.Header.Set("Authorization", "Bearer admin-secret")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, diagReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("diagnostics brief expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var brief generated.DiagnosticBriefResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &brief); err != nil {
		t.Fatal(err)
	}
	if brief.ForgeURL != "https://forge.example.com" || brief.ForgeType != "forgejo" {
		t.Fatalf("expected rewritten public forge_url and forge_type=forgejo, got url=%q type=%q", brief.ForgeURL, brief.ForgeType)
	}
	recCodes := make(map[string]bool)
	for _, rc := range brief.Recommendations {
		recCodes[rc.Code] = true
	}
	if !recCodes["batch_disabled_on_compatible_repo"] || !recCodes["queued_pr_ci_cancellation_disabled"] {
		t.Fatalf("expected batch and queued_pr_ci recommendations, got %+v", brief.Recommendations)
	}
}

func TestRepoLinkUnlinkAvailableAndDiagnosticBrief(t *testing.T) {
	r, pm := newLinkTestRouter(t)
	assertLinkTestDiagnosticBrief(t, r)

	opBody, _ := json.Marshal(map[string]any{"name": "op-only", "role": "operator"})
	tokReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/tokens", bytes.NewReader(opBody))
	tokReq.Header.Set("Authorization", "Bearer admin-secret")
	tokReq.Header.Set("Content-Type", "application/json")
	tokRec := httptest.NewRecorder()
	r.ServeHTTP(tokRec, tokReq)
	var opTok generated.CreateAPITokenResponse
	_ = json.Unmarshal(tokRec.Body.Bytes(), &opTok)

	forbidReq := httptest.NewRequest(http.MethodPost, "/api/v1/repos/acme/private-svc/link", bytes.NewReader([]byte(`{}`)))
	forbidReq.Header.Set("Authorization", "Bearer "+opTok.PlainToken)
	forbidReq.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, forbidReq)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("operator without policies.write must get 403 on link, got %d", rec.Code)
	}

	availReq := httptest.NewRequest(http.MethodGet, "/api/v1/repos/available", nil)
	availReq.Header.Set("Authorization", "Bearer admin-secret")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, availReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("available repos expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var avail generated.AvailableReposResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &avail); err != nil {
		t.Fatal(err)
	}
	if len(avail.Repos) != 1 || avail.Repos[0].HTMLURL == nil || *avail.Repos[0].HTMLURL != "https://forge.example.com/acme/app" {
		t.Fatalf("unexpected available repos: %+v", avail.Repos)
	}

	unlinkReq := httptest.NewRequest(http.MethodDelete, "/api/v1/repos/acme/app/link", nil)
	unlinkReq.Header.Set("Authorization", "Bearer admin-secret")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, unlinkReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("unlink expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	afterUnlink := pm.Global()
	if afterUnlink.IsRepoAllowed("acme/app") {
		t.Fatal("acme/app must be disallowed after unlink")
	}
	if afterUnlink.IsRepoAllowed("acme/unrelated-repo") {
		t.Fatalf("unlinking sole allowlist repo must not open allowlist to unrelated repos: allow=%v deny=%v", afterUnlink.RepoAllowlist, afterUnlink.RepoDenylist)
	}

	linkReq := httptest.NewRequest(http.MethodPost, "/api/v1/repos/acme/app/link", bytes.NewReader([]byte(`{"sync_labels":true}`)))
	linkReq.Header.Set("Authorization", "Bearer admin-secret")
	linkReq.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, linkReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("link expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var linkResp generated.LinkRepoResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &linkResp); err != nil {
		t.Fatal(err)
	}
	if !linkResp.Managed || !pm.Global().IsRepoAllowed("acme/app") {
		t.Fatalf("expected acme/app managed after link, got %+v", linkResp)
	}
}

func newPasskeyTestRouter(t *testing.T) http.Handler {
	t.Helper()
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "passkey_http.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	fc := &linkTestForge{}
	pm, err := policy.NewManager(ctx, st, fc, nil)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := scheduler.NewEngine(st, fc, pm, nil, logger)
	authSvc, err := auth.NewService(ctx, st, auth.Options{
		AdminToken: "admin-secret",
		PublicURL:  "https://mergerail.example.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := handler.NewServer("v0.8.0-test", "http://forge:3000", "admin-secret", st, pm, eng, nil).WithAuthService(authSvc)
	return router.New(srv, nil, httpresponse.NewWriter(logger), router.Options{WebEnabled: false})
}

func TestPasskeyEndpointsAndAuthGuards(t *testing.T) {
	r := newPasskeyTestRouter(t)

	meReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, meReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /auth/me expected 200, got %d", rec.Code)
	}
	var me generated.AuthStatusResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &me)
	if me.PasskeyEnabled == nil || !*me.PasskeyEnabled || me.PasskeyAvailable == nil || *me.PasskeyAvailable {
		t.Fatalf("unexpected passkey flags in /auth/me: %+v", me)
	}

	beginLoginReq := httptest.NewRequest(http.MethodPost, "https://mergerail.example.com/api/v1/auth/passkeys/login/begin", nil)
	beginLoginReq.Header.Set("Origin", "https://mergerail.example.com")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, beginLoginReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /passkeys/login/begin expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var ch generated.PasskeyChallengeResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &ch)
	if ch.ChallengeID == "" || ch.PublicKey["challenge"] == nil {
		t.Fatalf("expected challenge_id and public_key.challenge, got %+v", ch)
	}

	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/passkeys", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET /passkeys expected 401, got %d", rec.Code)
	}

	tokBody, _ := json.Marshal(map[string]any{"name": "cli-bot", "role": "admin"})
	tokReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/tokens", bytes.NewReader(tokBody))
	tokReq.Header.Set("Authorization", "Bearer admin-secret")
	tokReq.Header.Set("Content-Type", "application/json")
	tokRec := httptest.NewRecorder()
	r.ServeHTTP(tokRec, tokReq)
	var apiTok generated.CreateAPITokenResponse
	_ = json.Unmarshal(tokRec.Body.Bytes(), &apiTok)

	regByTok := httptest.NewRequest(http.MethodPost, "https://mergerail.example.com/api/v1/auth/passkeys/register/begin", nil)
	regByTok.Header.Set("Authorization", "Bearer "+apiTok.PlainToken)
	regByTok.Header.Set("Origin", "https://mergerail.example.com")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, regByTok)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("api_token register/begin expected 403, got %d body=%s", rec.Code, rec.Body.String())
	}

	regByAdmin := httptest.NewRequest(http.MethodPost, "https://mergerail.example.com/api/v1/auth/passkeys/register/begin", nil)
	regByAdmin.Header.Set("Authorization", "Bearer admin-secret")
	regByAdmin.Header.Set("Origin", "https://mergerail.example.com")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, regByAdmin)
	if rec.Code != http.StatusOK {
		t.Fatalf("interactive admin register/begin expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func newPublicURLAndPoolTestRouter(t *testing.T) http.Handler {
	t.Helper()
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "urls_pools_analytics.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	fc := &linkTestForge{
		botRepos: map[string]forge.Repository{
			"gewuyou/CoreGrid": {
				FullName:                  "gewuyou/CoreGrid",
				DefaultBranch:             "main",
				DefaultMergeStyle:         "merge",
				HTMLURL:                   "http://gitea:3000/gewuyou/CoreGrid",
				AllowFastForwardOnlyMerge: true,
				AllowManualMerge:          true,
				AutodetectManualMerge:     true,
			},
		},
		bps: map[string][]forge.BranchProtection{
			"gewuyou/CoreGrid": {{RuleName: "main", EnableStatusCheck: true, BlockOnOutdatedBranch: true}},
		},
	}
	pm, err := policy.NewManager(ctx, st, fc, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pm.UpsertPool(ctx, domain.RunnerPool{
		Name:         "gewuyou-ci",
		MaxActive:    2,
		Enabled:      true,
		RepoPatterns: []string{"gewuyou/CoreGrid"},
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName: "gewuyou/CoreGrid", PRNumber: 420, BaseBranch: "main", HeadBranch: "fix/x",
		HeadSHA: "abc1234", Title: "Active PR", HTMLURL: "http://gitea:3000/gewuyou/CoreGrid/pulls/420",
		LastCIURL: "/gewuyou/CoreGrid/actions/runs/2613/jobs/26333", State: domain.StateWaitingCI,
		EnqueuedAt: now.Add(-time.Minute), StateEnteredAt: now.Add(-time.Minute), UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName: "gewuyou/CoreGrid", PRNumber: 418, BaseBranch: "main", HeadBranch: "feat/y",
		HeadSHA: "def5678", Title: "Merged PR", HTMLURL: "http://gitea:3000/gewuyou/CoreGrid/pulls/418",
		LastCIURL: "/gewuyou/CoreGrid/actions/runs/2611/jobs/26331", State: domain.StateMerged,
		MergedByQueue: true, EnqueuedAt: now.Add(-10 * time.Minute), StateEnteredAt: now.Add(-2 * time.Minute),
		CompletedAt: now.Add(-2 * time.Minute), UpdatedAt: now.Add(-2 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	_ = st.AppendSecurityAudit(ctx, domain.SecurityAuditLog{
		Category: domain.AuditCategoryAuth, Action: domain.AuditActionAdminTokenLogin,
		Result: domain.AuditResultSuccess, ActorType: domain.AuditActorUser, ActorName: "admin",
		Summary: "admin login", CreatedAt: now,
	})
	_ = st.AppendEvent(ctx, domain.AuditEvent{RepoFullName: "gewuyou/CoreGrid", PRNumber: 413, Kind: string(domain.QueueEventCandidateCICancelled), Message: "cancelled candidate", CreatedAt: now})
	_ = st.AppendEvent(ctx, domain.AuditEvent{RepoFullName: "gewuyou/CoreGrid", PRNumber: 418, Kind: string(domain.QueueEventMergeReconciled), Message: "reconciled merge", CreatedAt: now})

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := scheduler.NewEngine(st, fc, pm, nil, logger).WithForgeURLs("http://gitea:3000", "https://gitea.girigirilove.com")
	authSvc, err := auth.NewService(ctx, st, auth.Options{
		AdminToken:     "admin-secret",
		ForgeType:      "gitea",
		ForgeURL:       "http://gitea:3000",
		ForgePublicURL: "https://gitea.girigirilove.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := handler.NewServer("v0.8.1-test", "http://gitea:3000", "admin-secret", st, pm, eng, nil).WithAuthService(authSvc)
	return router.New(srv, nil, httpresponse.NewWriter(logger), router.Options{WebEnabled: false})
}

func TestQueuesRewritePublicURLsAndAnalyticsFiltersSystemAndCountsPools(t *testing.T) {
	r := newPublicURLAndPoolTestRouter(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/queues", nil)
	req.Header.Set("Authorization", "Bearer admin-secret")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /queues expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var queuesResp generated.ListQueues200JSONResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &queuesResp)
	if len(queuesResp.Queues) != 1 || queuesResp.Queues[0].ActiveHead == nil {
		t.Fatalf("unexpected queues response: %+v", queuesResp)
	}
	head := queuesResp.Queues[0].ActiveHead
	if head.HTMLURL == nil || *head.HTMLURL != "https://gitea.girigirilove.com/gewuyou/CoreGrid/pulls/420" {
		t.Fatalf("expected rewritten public PR URL, got %v", head.HTMLURL)
	}
	if head.LastCiURL == nil || *head.LastCiURL != "https://gitea.girigirilove.com/gewuyou/CoreGrid/actions/runs/2613/jobs/26333" {
		t.Fatalf("expected rewritten public CI URL, got %v", head.LastCiURL)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/queues/history", nil)
	req.Header.Set("Authorization", "Bearer admin-secret")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	var histResp generated.QueueHistoryResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &histResp)
	if len(histResp.Items) != 1 ||
		histResp.Items[0].HTMLURL == nil || *histResp.Items[0].HTMLURL != "https://gitea.girigirilove.com/gewuyou/CoreGrid/pulls/418" ||
		histResp.Items[0].LastCiURL == nil || *histResp.Items[0].LastCiURL != "https://gitea.girigirilove.com/gewuyou/CoreGrid/actions/runs/2611/jobs/26331" {
		t.Fatalf("unexpected history URLs: %+v", histResp.Items)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/overview", nil)
	req.Header.Set("Authorization", "Bearer admin-secret")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	var ov generated.OverviewResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &ov)
	poolActive := make(map[string]int)
	for _, p := range ov.Pools {
		poolActive[p.Name] = p.ActiveCount
	}
	if poolActive["gewuyou-ci"] != 1 || poolActive["default"] != 0 {
		t.Fatalf("expected gewuyou-ci=1 and default=0, got %+v", poolActive)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/analytics?window=7d", nil)
	req.Header.Set("Authorization", "Bearer admin-secret")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	var an generated.AnalyticsResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &an)
	for _, rp := range an.Repos {
		if rp.RepoFullName == "_system" {
			t.Fatalf("_system must not appear in analytics.repos: %+v", an.Repos)
		}
	}
	if an.Summary.CancelledMainCi != 1 || an.Summary.MergedByQueue != 1 {
		t.Fatalf("expected cancelled_main_ci=1 and merged_by_queue=1, got %+v", an.Summary)
	}
}
