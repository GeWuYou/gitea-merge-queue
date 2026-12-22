package handler_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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
	"github.com/gin-gonic/gin"
)

type queueDiagnosticsHarness struct {
	st      *sqlite.Store
	r       http.Handler
	now     time.Time
	fresh   time.Time
	entered time.Time
}

func newQueueDiagnosticsHarness(t *testing.T) queueDiagnosticsHarness {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "diagnostics.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	// Every Forge method would panic. PR diagnostics must read local evidence only.
	fc := struct{ forge.Client }{}
	pm, err := policy.NewManager(ctx, st, fc, nil)
	if err != nil {
		t.Fatal(err)
	}
	dryRun := false
	if _, err := pm.UpsertRepoOverride(ctx, domain.RepoOverride{RepoFullName: "acme/widget", DryRun: &dryRun}); err != nil {
		t.Fatal(err)
	}
	if _, err := pm.UpsertPool(ctx, domain.RunnerPool{
		Name: "shared", MaxActive: 1, Enabled: true, RepoPatterns: []string{"acme/*"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertKnownRepo(ctx, domain.KnownRepo{FullName: "acme/widget", DefaultBranch: "trunk"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateBatch(ctx, domain.QueueBatch{
		RepoFullName: "acme/other", BaseBranch: "trunk", State: domain.BatchBuilding,
	}); err != nil {
		t.Fatal(err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := scheduler.NewEngine(st, fc, pm, nil, logger)
	srv := handler.NewServer("test", "https://forge.test", "local-fixture-key", st, pm, eng, nil)
	r := router.New(srv, nil, httpresponse.NewWriter(logger), router.Options{WebEnabled: false})
	now := time.Now().UTC()
	return queueDiagnosticsHarness{
		st:      st,
		r:       r,
		now:     now,
		fresh:   now.Add(-time.Second),
		entered: now.Add(-time.Minute),
	}
}

func (h queueDiagnosticsHarness) save(t *testing.T, pr int, state domain.QueueState, configure func(*domain.QueueItem)) domain.QueueItem {
	t.Helper()
	item := domain.QueueItem{
		RepoFullName: "acme/widget", PRNumber: pr, BaseBranch: "trunk", State: state,
		HeadSHA: fmt.Sprintf("head-%d", pr), BaseSHA: "base", EnqueuedAt: h.entered, StateEnteredAt: h.entered,
	}
	if configure != nil {
		configure(&item)
	}
	saved, err := h.st.UpsertQueueItem(context.Background(), item)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func (h queueDiagnosticsHarness) read(t *testing.T, pr int, attemptID, token string) *httptest.ResponseRecorder {
	t.Helper()
	path := fmt.Sprintf("/api/v1/queues/acme/widget/items/%d/diagnostics", pr)
	if attemptID != "" {
		path += "?attempt_id=" + attemptID
	}
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.r.ServeHTTP(rec, req)
	return rec
}

func (h queueDiagnosticsHarness) check(t *testing.T, pr int, attemptID string, reason generated.QueueDiagnosticReason) generated.QueueItemDiagnostics {
	t.Helper()
	rec := h.read(t, pr, attemptID, "local-fixture-key")
	var result generated.QueueItemDiagnostics
	if rec.Code != http.StatusOK {
		t.Fatalf("PR %d: %d %s", pr, rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Reason != reason || result.ObservedAt.IsZero() || len(result.Evidence) == 0 {
		t.Fatalf("PR %d: want %s with evidence, got %+v", pr, reason, result)
	}
	return result
}

func TestQueueDiagnosticsUsesRecordedAttemptAndLocalEvidence(t *testing.T) {
	h := newQueueDiagnosticsHarness(t)
	assertQueuePoolAndDepDiagnostics(t, h)
	pr := assertQueueCIDiagnosticsTransitions(t, h)
	assertQueueHistoricalAttemptDiagnostics(t, h, pr.ID)
}

func assertQueuePoolAndDepDiagnostics(t *testing.T, h queueDiagnosticsHarness) {
	t.Helper()
	h.save(t, 1, domain.StateQueued, nil)
	full := h.check(t, 1, "", generated.QueueDiagnosticReasonRunnerPoolFull)
	if full.Pool == nil || full.Pool.Active != 1 || full.Pool.MaxActive != 1 || full.Since != nil {
		t.Fatalf("pool evidence should be current occupancy with unknown onset: %+v", full)
	}
	h.save(t, 2, domain.StateWaitingDep, func(item *domain.QueueItem) { item.DependsOn = []int{1} })
	dep := h.check(t, 2, "", generated.QueueDiagnosticReasonWaitingDependencies)
	if dep.Dependencies == nil || len(*dep.Dependencies) != 1 || (*dep.Dependencies)[0] != 1 {
		t.Fatalf("missing dependency evidence: %+v", dep)
	}
}

func assertQueueCIDiagnosticsTransitions(t *testing.T, h queueDiagnosticsHarness) domain.QueueItem {
	t.Helper()
	ctx := context.Background()
	pr := h.save(t, 3, domain.StateWaitingCI, func(item *domain.QueueItem) {
		item.CIObservation = domain.CIObservation{
			Reason: "checks_not_seen", HeadSHA: item.HeadSHA, BaseSHA: item.BaseSHA, ObservedAt: h.fresh, Since: h.fresh,
			Summary: "Required checks have not appeared",
		}
	})
	h.check(t, 3, "", generated.QueueDiagnosticReasonChecksNotSeen)

	pr.CIObservation.Reason = "checks_running"
	pr.CIObservation.URL = "https://forge.test/acme/widget/actions/runs/4"
	if err := h.st.UpdateQueueItem(ctx, pr); err != nil {
		t.Fatal(err)
	}
	running := h.check(t, 3, "", generated.QueueDiagnosticReasonChecksRunning)
	if running.Evidence[0].URL == nil || !running.ObservedAt.Equal(h.fresh) {
		t.Fatalf("missing exact CI evidence: %+v", running)
	}

	pr.CIObservation.ObservedAt = h.now.Add(-time.Hour)
	if err := h.st.UpdateQueueItem(ctx, pr); err != nil {
		t.Fatal(err)
	}
	h.check(t, 3, "", generated.QueueDiagnosticReasonUnknown)

	pr.CIObservation.ObservedAt = h.fresh
	pr.HeadSHA = "fresh-unobserved-head"
	if err := h.st.UpdateQueueItem(ctx, pr); err != nil {
		t.Fatal(err)
	}
	h.check(t, 3, "", generated.QueueDiagnosticReasonUnknown)

	pr.State = domain.StateMerging
	pr.MergeAttemptMethod = "merge"
	if err := h.st.UpdateQueueItem(ctx, pr); err != nil {
		t.Fatal(err)
	}
	h.check(t, 3, "", generated.QueueDiagnosticReasonMergeConfirmationPending)
	return pr
}

func assertQueueHistoricalAttemptDiagnostics(t *testing.T, h queueDiagnosticsHarness, otherAttemptID string) {
	t.Helper()
	old := h.save(t, 4, domain.StateEjected, func(item *domain.QueueItem) {
		item.CompletedAt = h.fresh
		item.EjectCategory = domain.EjectCIFailed
	})
	current := h.save(t, 4, domain.StateWaitingDep, func(item *domain.QueueItem) {
		item.DependsOn = []int{1}
		item.EnqueuedAt, item.StateEnteredAt = h.now, h.now
	})
	if err := h.st.AppendEvent(context.Background(), domain.AuditEvent{
		RepoFullName: "acme/widget", PRNumber: 4, Kind: "retry_enqueued",
		ToState: string(domain.StateWaitingDep), CreatedAt: h.now,
	}); err != nil {
		t.Fatal(err)
	}
	failure := h.check(t, 4, old.ID, generated.QueueDiagnosticReasonCiFailed)
	if failure.AttemptID != old.ID || failure.State != "EJECTED" || !failure.ObservedAt.Equal(h.fresh) || len(failure.Evidence) != 1 {
		t.Fatalf("history attempt was overwritten: %+v", failure)
	}
	if got := h.check(t, 4, "", generated.QueueDiagnosticReasonWaitingDependencies); got.AttemptID != current.ID || len(got.Evidence) != 2 {
		t.Fatalf("default did not select current attempt: %+v", got)
	}
	if got := h.read(t, 4, otherAttemptID, "local-fixture-key"); got.Code != http.StatusNotFound {
		t.Fatalf("mismatched attempt ID returned %d: %s", got.Code, got.Body.String())
	}
	if got := h.read(t, 4, "", ""); got.Code != http.StatusUnauthorized {
		t.Fatalf("missing credentials returned %d", got.Code)
	}
}

func TestQueueItemDiagnosticsSurfacesRunnerWaitAndFailedJobs(t *testing.T) {
	h := newQueueDiagnosticsHarness(t)
	h.save(t, 20, domain.StateWaitingCI, func(item *domain.QueueItem) {
		item.CIObservation = domain.CIObservation{
			Reason:           "checks_running",
			HeadSHA:          "head-20",
			BaseSHA:          "base",
			Summary:          "Waiting for CI runner (180s)",
			WaitingForRunner: true,
			QueueWaitSec:     180,
			Since:            h.entered,
			ObservedAt:       h.fresh,
		}
	})
	waiting := h.check(t, 20, "", generated.QueueDiagnosticReasonChecksRunning)
	if waiting.WaitingForRunner == nil || !*waiting.WaitingForRunner || waiting.QueueWaitSec == nil || *waiting.QueueWaitSec != 180 {
		t.Fatalf("expected waiting_for_runner=true queue_wait_sec=180, got %+v", waiting)
	}

	ejected := h.save(t, 21, domain.StateEjected, func(item *domain.QueueItem) {
		item.CompletedAt = h.fresh
		item.EjectCategory = domain.EjectCIFailed
		item.CIObservation = domain.CIObservation{
			Reason:  "ci_failed",
			HeadSHA: "head-21",
			BaseSHA: "base",
			Summary: "Job unit-test failed",
			FailedJobs: []domain.FailedJobSummary{{
				ID:         901,
				Name:       "unit-test",
				Conclusion: "failure",
				URL:        "https://forge.test/acme/widget/actions/runs/5/jobs/901",
				LogTail:    "FAIL TestExample",
			}},
			Since:      h.entered,
			ObservedAt: h.fresh,
		}
	})
	failed := h.check(t, 21, ejected.ID, generated.QueueDiagnosticReasonCiFailed)
	if failed.FailedJobs == nil || len(*failed.FailedJobs) != 1 || (*failed.FailedJobs)[0].Name != "unit-test" {
		t.Fatalf("expected failed_jobs surfaced in diagnostics, got %+v", failed.FailedJobs)
	}
	if (*failed.FailedJobs)[0].LogTail == nil || *(*failed.FailedJobs)[0].LogTail != "FAIL TestExample" {
		t.Fatalf("expected failed job log_tail surfaced, got %+v", (*failed.FailedJobs)[0])
	}
}
