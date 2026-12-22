package metrics_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/metrics"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/runnermon"
	"github.com/GeWuYou/mergerail/internal/scheduler"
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

func TestPrometheusExportsActiveBatchesAndPureQueueEventsAndEjectedByCategory(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "metrics.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = st.Close() }()

	now := time.Now().UTC()
	if _, err := st.CreateBatch(ctx, domain.QueueBatch{
		RepoFullName:   "acme/app",
		BaseBranch:     "main",
		BaseSHA:        "base1",
		BatchBranch:    "mq-batch-1",
		BatchPRNumber:  99,
		BatchHeadSHA:   "head1",
		State:          domain.BatchWaitingCI,
		MemberPRs:      []int{1, 2},
		CreatedAt:      now,
		StateEnteredAt: now,
		UpdatedAt:      now,
	}); err != nil {
		t.Fatalf("CreateBatch: %v", err)
	}
	if _, err := st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName:   "acme/app",
		PRNumber:       5,
		BaseBranch:     "main",
		HeadBranch:     "feat/5",
		HeadSHA:        "sha5",
		Title:          "Failing PR",
		State:          domain.StateEjected,
		EjectCategory:  domain.EjectConflict,
		LastError:      "Merge conflict",
		EnqueuedAt:     now.Add(-5 * time.Minute),
		StateEnteredAt: now,
		UpdatedAt:      now,
		CompletedAt:    now,
	}); err != nil {
		t.Fatalf("UpsertQueueItem: %v", err)
	}
	_ = st.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName: "acme/app",
		PRNumber:     7,
		Kind:         string(domain.QueueEventMergeReconciled),
		Message:      "reconciled merge",
		CreatedAt:    now,
	})
	_ = st.AppendSecurityAudit(ctx, domain.SecurityAuditLog{
		Category:  domain.AuditCategoryAuth,
		Action:    domain.AuditActionAdminTokenLogin,
		Result:    domain.AuditResultSuccess,
		ActorType: domain.AuditActorUser,
		ActorName: "admin",
		Summary:   "admin login",
		CreatedAt: now,
	})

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
		`mergerail_ejected_by_category_total{category="conflict"} 1`,
		`mergerail_events_total{kind="merge_reconciled"} 1`,
		`mergerail_repo_events_total{repo="acme/app",kind="merge_reconciled"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected %q in /metrics output:\n%s", want, body)
		}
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
