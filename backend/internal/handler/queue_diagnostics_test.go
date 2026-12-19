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

func TestQueueDiagnosticsUsesRecordedAttemptAndLocalEvidence(t *testing.T) {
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
	fresh := now.Add(-time.Second)
	entered := now.Add(-time.Minute)

	save := func(pr int, state domain.QueueState, configure func(*domain.QueueItem)) domain.QueueItem {
		t.Helper()
		item := domain.QueueItem{
			RepoFullName: "acme/widget", PRNumber: pr, BaseBranch: "trunk", State: state,
			HeadSHA: fmt.Sprintf("head-%d", pr), BaseSHA: "base", EnqueuedAt: entered, StateEnteredAt: entered,
		}
		if configure != nil {
			configure(&item)
		}
		item, err = st.UpsertQueueItem(ctx, item)
		if err != nil {
			t.Fatal(err)
		}
		return item
	}
	read := func(pr int, attemptID int64, token string) *httptest.ResponseRecorder {
		t.Helper()
		path := fmt.Sprintf("/api/v1/queues/acme/widget/items/%d/diagnostics", pr)
		if attemptID > 0 {
			path += fmt.Sprintf("?attempt_id=%d", attemptID)
		}
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}
	check := func(pr int, attemptID int64, reason generated.QueueDiagnosticReason) generated.QueueItemDiagnostics {
		t.Helper()
		rec := read(pr, attemptID, "local-fixture-key")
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

	save(1, domain.StateQueued, nil)
	full := check(1, 0, generated.QueueDiagnosticReasonRunnerPoolFull)
	if full.Pool == nil || full.Pool.Active != 1 || full.Pool.MaxActive != 1 || full.Since != nil {
		t.Fatalf("pool evidence should be current occupancy with unknown onset: %+v", full)
	}
	save(2, domain.StateWaitingDep, func(item *domain.QueueItem) { item.DependsOn = []int{1} })
	dep := check(2, 0, generated.QueueDiagnosticReasonWaitingDependencies)
	if dep.Dependencies == nil || len(*dep.Dependencies) != 1 || (*dep.Dependencies)[0] != 1 {
		t.Fatalf("missing dependency evidence: %+v", dep)
	}
	pr := save(3, domain.StateWaitingCI, func(item *domain.QueueItem) {
		item.CIObservation = domain.CIObservation{
			Reason: "checks_not_seen", HeadSHA: item.HeadSHA, BaseSHA: item.BaseSHA, ObservedAt: fresh, Since: fresh,
			Summary: "Required checks have not appeared",
		}
	})
	check(3, 0, generated.QueueDiagnosticReasonChecksNotSeen)
	pr.CIObservation.Reason = "checks_running"
	pr.CIObservation.URL = "https://forge.test/acme/widget/actions/runs/4"
	if err := st.UpdateQueueItem(ctx, pr); err != nil {
		t.Fatal(err)
	}
	running := check(3, 0, generated.QueueDiagnosticReasonChecksRunning)
	if running.Evidence[0].URL == nil || !running.ObservedAt.Equal(fresh) {
		t.Fatalf("missing exact CI evidence: %+v", running)
	}
	pr.CIObservation.ObservedAt = now.Add(-time.Hour)
	if err := st.UpdateQueueItem(ctx, pr); err != nil {
		t.Fatal(err)
	}
	check(3, 0, generated.QueueDiagnosticReasonUnknown)
	pr.CIObservation.ObservedAt = fresh
	pr.HeadSHA = "fresh-unobserved-head"
	if err := st.UpdateQueueItem(ctx, pr); err != nil {
		t.Fatal(err)
	}
	check(3, 0, generated.QueueDiagnosticReasonUnknown)

	pr.State = domain.StateMerging
	pr.MergeAttemptMethod = "merge"
	if err := st.UpdateQueueItem(ctx, pr); err != nil {
		t.Fatal(err)
	}
	check(3, 0, generated.QueueDiagnosticReasonMergeConfirmationPending)

	old := save(4, domain.StateEjected, func(item *domain.QueueItem) {
		item.CompletedAt = fresh
		item.EjectCategory = domain.EjectCIFailed
	})
	current := save(4, domain.StateWaitingDep, func(item *domain.QueueItem) {
		item.DependsOn = []int{1}
		item.EnqueuedAt, item.StateEnteredAt = now, now
	})
	if err := st.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName: "acme/widget", PRNumber: 4, Kind: "retry_enqueued",
		ToState: string(domain.StateWaitingDep), CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	failure := check(4, old.ID, generated.QueueDiagnosticReasonCiFailed)
	if failure.AttemptID != old.ID || failure.State != "EJECTED" || !failure.ObservedAt.Equal(fresh) || len(failure.Evidence) != 1 {
		t.Fatalf("history attempt was overwritten: %+v", failure)
	}
	if got := check(4, 0, generated.QueueDiagnosticReasonWaitingDependencies); got.AttemptID != current.ID || len(got.Evidence) != 2 {
		t.Fatalf("default did not select current attempt: %+v", got)
	}
	if got := read(4, pr.ID, "local-fixture-key"); got.Code != http.StatusNotFound {
		t.Fatalf("mismatched attempt ID returned %d: %s", got.Code, got.Body.String())
	}
	if got := read(4, 0, ""); got.Code != http.StatusUnauthorized {
		t.Fatalf("missing credentials returned %d", got.Code)
	}
}
