package metrics_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/metrics"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/realtime"
	"github.com/GeWuYou/mergerail/internal/runnermon"
	"github.com/GeWuYou/mergerail/internal/scheduler"
	"github.com/GeWuYou/mergerail/internal/store"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
	"github.com/gin-gonic/gin"
)

type noopForge struct{ forge.Client }

func (noopForge) GetCurrentUser(context.Context) (forge.User, error) {
	return forge.User{Login: "merge-bot"}, nil
}

type staticRunnerSnapshot struct {
	snap runnermon.Snapshot
}

func (s staticRunnerSnapshot) Snapshot() runnermon.Snapshot {
	return s.snap
}

func seedPrometheusFixtureData(ctx context.Context, t *testing.T, st *sqlite.Store, now time.Time) {
	t.Helper()
	if _, err := st.CreateBatch(ctx, domain.QueueBatch{
		RepoFullName: "acme/app", BaseBranch: "main", BaseSHA: "base1",
		BatchBranch: "mq-batch-1", BatchPRNumber: 99, BatchHeadSHA: "head1",
		State: domain.BatchWaitingCI, MemberPRs: []int{1, 2},
		CreatedAt: now, StateEnteredAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("CreateBatch: %v", err)
	}
	if _, err := st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName: "acme/app", PRNumber: 5, BaseBranch: "main", HeadBranch: "feat/5", HeadSHA: "sha5",
		Title: "Failing PR", State: domain.StateEjected, EjectCategory: domain.EjectConflict,
		LastError: "Merge conflict", EnqueuedAt: now.Add(-5 * time.Minute),
		StateEnteredAt: now, UpdatedAt: now, CompletedAt: now,
	}); err != nil {
		t.Fatalf("UpsertQueueItem: %v", err)
	}
	_ = st.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName: "acme/app", PRNumber: 7, Kind: string(domain.QueueEventMergeReconciled),
		Message: "reconciled merge", CreatedAt: now,
	})
	_ = st.AppendSecurityAudit(ctx, domain.SecurityAuditLog{
		Category: domain.AuditCategoryAuth, Action: domain.AuditActionAdminTokenLogin,
		Result: domain.AuditResultSuccess, ActorType: domain.AuditActorUser,
		ActorName: "admin", Summary: "admin login", CreatedAt: now,
	})
}

func TestPrometheusExportsActiveBatchesAndPureQueueEventsAndEjectedByCategory(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "metrics.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = st.Close() }()

	seedPrometheusFixtureData(ctx, t, st, time.Now().UTC())

	fc := noopForge{}
	pm, err := policy.NewManager(ctx, st, fc, nil)
	if err != nil {
		t.Fatal(err)
	}
	eng := scheduler.NewEngine(st, fc, pm, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	_, _ = eng.ProbeForge(ctx)

	r := gin.New()
	r.GET("/metrics", metrics.NewHandler("v1.0.0-test", "gitea", st, pm, eng))

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	body := rec.Body.String()

	for _, want := range []string{
		"mergerail_active_batches 1",
		"# TYPE mergerail_events_total gauge",
		"# TYPE mergerail_repo_events_total gauge",
		"# TYPE mergerail_ejected_by_category_total gauge",
		"# TYPE mergerail_webhook_deliveries_total gauge",
		`mergerail_ejected_by_category_total{category="conflict"} 1`,
		`mergerail_events_total{kind="merge_reconciled"} 1`,
		`mergerail_repo_events_total{repo="acme/app",kind="merge_reconciled"} 1`,
		"mergerail_sqlite_db_bytes ",
		"mergerail_sqlite_wal_bytes ",
		"mergerail_sse_subscribers 0",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected %q in /metrics output:\n%s", want, body)
		}
	}
	if strings.Contains(body, "# TYPE ") && strings.Contains(body, " counter\n") {
		t.Fatalf("expected zero non-monotonic SQLite-backed counters in /metrics output:\n%s", body)
	}
	for _, forbidden := range []string{"auth_login", "auth.admin_token_login", "_system"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("security audit noise %q leaked into /metrics:\n%s", forbidden, body)
		}
	}
}

func TestPrometheusExportsForgeRunnerMetrics(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "metrics-runners.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = st.Close() }()

	fc := noopForge{}
	pm, err := policy.NewManager(ctx, st, fc, nil)
	if err != nil {
		t.Fatal(err)
	}
	eng := scheduler.NewEngine(st, fc, pm, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	r := gin.New()
	r.GET("/metrics", metrics.NewHandler("v1.0.0-test", "gitea", st, pm, eng, staticRunnerSnapshot{
		snap: runnermon.Snapshot{
			ProbeScope:       runnermon.ScopeAdmin,
			OnlineCount:      3,
			OfflineCount:     2,
			StaleCount:       1,
			WaitingJobsTotal: 5,
			RunningJobsTotal: 2,
			MaxWaitSec:       185,
		},
	}))

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"mergerail_forge_runners_online 3",
		"mergerail_forge_runners_offline 2",
		"mergerail_forge_runners_stale 1",
		"mergerail_forge_jobs_waiting 5",
		"mergerail_forge_jobs_running 2",
		"mergerail_forge_jobs_max_wait_seconds 185",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected %q in /metrics output:\n%s", want, body)
		}
	}
}

type countingMetricsStore struct {
	store.Store
	inner              *sqlite.Store
	listOpenCalls      atomic.Int32
	fullCompletedCalls atomic.Int32
	slimDurationCalls  atomic.Int32
}

func (c *countingMetricsStore) ListOpenQueueItems(ctx context.Context) ([]domain.QueueItem, error) {
	c.listOpenCalls.Add(1)
	return c.Store.ListOpenQueueItems(ctx)
}

func (c *countingMetricsStore) ListCompletedItemsSince(ctx context.Context, since *time.Time, repo string) ([]domain.QueueItem, error) {
	c.fullCompletedCalls.Add(1)
	return c.Store.ListCompletedItemsSince(ctx, since, repo)
}

func (c *countingMetricsStore) ListCompletedDurationsSince(ctx context.Context, since *time.Time, repo string) ([]store.CompletedDurationSample, error) {
	c.slimDurationCalls.Add(1)
	return c.inner.ListCompletedDurationsSince(ctx, since, repo)
}

func (c *countingMetricsStore) StorageStats(ctx context.Context) (store.StorageStats, error) {
	return c.inner.StorageStats(ctx)
}

func TestPrometheusScrapeCacheSlimDurationsAndOperationalGauges(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	rawStore, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "metrics-cache.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = rawStore.Close() }()

	now := time.Now().UTC()
	if _, err := rawStore.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName:   "acme/app",
		PRNumber:       11,
		BaseBranch:     "main",
		HeadBranch:     "feat/11",
		HeadSHA:        "sha11",
		Title:          "Merged PR",
		State:          domain.StateMerged,
		MergedByQueue:  true,
		EnqueuedAt:     now.Add(-180 * time.Second),
		PromotedAt:     now.Add(-120 * time.Second),
		CIStartedAt:    now.Add(-90 * time.Second),
		CompletedAt:    now,
		StateEnteredAt: now,
		UpdatedAt:      now,
	}); err != nil {
		t.Fatalf("UpsertQueueItem: %v", err)
	}

	broker := realtime.NewBroker(realtime.WithCoalesceWindow(0))
	defer broker.Close()
	sub, err := broker.SubscribeForUser("user-1", map[realtime.Topic]bool{realtime.TopicQueues: true})
	if err != nil {
		t.Fatalf("SubscribeForUser: %v", err)
	}
	defer broker.Unsubscribe(sub)

	counting := &countingMetricsStore{Store: rawStore, inner: rawStore}
	fc := noopForge{}
	pm, err := policy.NewManager(ctx, counting, fc, nil)
	if err != nil {
		t.Fatal(err)
	}
	eng := scheduler.NewEngine(counting, fc, pm, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))

	curTime := now
	r := gin.New()
	r.GET("/metrics", metrics.NewHandlerWithOptions("v1.0.0-test", "gitea", counting, pm, eng, metrics.Options{
		SSEStats: broker,
		CacheTTL: 5 * time.Second,
		Now:      func() time.Time { return curTime },
	}))

	// 1st scrape populates cache using slim duration query (0 full completed queries).
	rec1 := httptest.NewRecorder()
	r.ServeHTTP(rec1, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec1.Code != http.StatusOK {
		t.Fatalf("scrape 1 expected 200, got %d", rec1.Code)
	}
	body1 := rec1.Body.String()
	for _, want := range []string{
		"mergerail_lead_time_seconds_avg 180.0",
		"mergerail_lead_time_seconds_p50 180",
		"mergerail_wait_time_seconds_avg 60.0",
		"mergerail_ci_time_seconds_avg 90.0",
		"mergerail_sse_subscribers 1",
		"mergerail_sqlite_db_bytes ",
		"mergerail_sqlite_wal_bytes ",
	} {
		if !strings.Contains(body1, want) {
			t.Fatalf("scrape 1 missing %q:\n%s", want, body1)
		}
	}
	if counting.slimDurationCalls.Load() != 1 || counting.fullCompletedCalls.Load() != 0 {
		t.Fatalf("expected 1 slim duration call and 0 full calls, got slim=%d full=%d",
			counting.slimDurationCalls.Load(), counting.fullCompletedCalls.Load())
	}

	// 2nd scrape within 5s must serve from cache without hitting SQLite again.
	curTime = curTime.Add(2 * time.Second)
	broker.Unsubscribe(sub)
	rec2 := httptest.NewRecorder()
	r.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec2.Code != http.StatusOK || rec2.Body.String() != body1 {
		t.Fatalf("expected cached payload within 5s TTL")
	}
	if counting.listOpenCalls.Load() != 1 {
		t.Fatalf("expected 1 ListOpenQueueItems call while cached, got %d", counting.listOpenCalls.Load())
	}

	// 3rd scrape after 5s TTL must refresh and observe updated subscriber count (0).
	curTime = curTime.Add(4 * time.Second)
	rec3 := httptest.NewRecorder()
	r.ServeHTTP(rec3, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec3.Code != http.StatusOK {
		t.Fatalf("scrape 3 expected 200, got %d", rec3.Code)
	}
	if !strings.Contains(rec3.Body.String(), "mergerail_sse_subscribers 0") {
		t.Fatalf("expected refreshed subscriber count 0 after TTL:\n%s", rec3.Body.String())
	}
	if counting.listOpenCalls.Load() != 2 {
		t.Fatalf("expected 2 ListOpenQueueItems calls after TTL expiry, got %d", counting.listOpenCalls.Load())
	}
}
