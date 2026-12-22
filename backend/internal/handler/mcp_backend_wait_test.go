package handler_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/handler"
	"github.com/GeWuYou/mergerail/internal/mcpserver"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/railclient"
	"github.com/GeWuYou/mergerail/internal/realtime"
	"github.com/GeWuYou/mergerail/internal/scheduler"
	"github.com/GeWuYou/mergerail/internal/store"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
)

func newInProcessWaitFixture(t *testing.T, withBroker bool) (context.Context, store.Store, *realtime.Broker, mcpserver.Backend, *mcpserver.Server) {
	t.Helper()
	ctx := context.Background()
	rawStore, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "mcp-wait.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = rawStore.Close() })

	var broker *realtime.Broker
	var st store.Store = rawStore
	if withBroker {
		broker = realtime.NewBroker(realtime.WithCoalesceWindow(10 * time.Millisecond))
		t.Cleanup(broker.Close)
		st = realtime.ObserveStore(rawStore, broker)
	}

	fc := stubForge{}
	pm, err := policy.NewManager(ctx, st, fc, nil)
	if err != nil {
		t.Fatalf("policy manager: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := scheduler.NewEngine(st, fc, pm, nil, logger)
	srv := handler.NewServer("test", "http://gitea:3000", "admin-secret", st, pm, eng, nil)
	if broker != nil {
		srv.WithRealtimeBroker(broker)
	}

	adminUser, err := rawStore.EnsureBreakGlassUser(ctx)
	if err != nil {
		t.Fatalf("ensure break-glass user: %v", err)
	}
	actor := &auth.Actor{
		UserID:       adminUser.ID,
		Username:     adminUser.Username,
		Role:         auth.RoleAdmin,
		Capabilities: auth.CapabilitiesForRole(auth.RoleAdmin),
	}
	backend := handler.NewMCPBackend(srv)
	return auth.WithActor(ctx, actor), st, broker, backend, mcpserver.New(backend, "v1.0.0-test")
}

func TestInProcessMCPWaitPRBrokerWakeupEjectDiagnosticsAndTimeout(t *testing.T) {
	actCtx, st, _, backend, mcpSrv := newInProcessWaitFixture(t, true)
	now := time.Now().UTC()

	assertInProcessEjectedDiagnostics(actCtx, t, st, backend, now)
	assertInProcessBrokerWakeup(actCtx, t, st, backend, now)
	assertInProcessTimeoutAndRBAC(actCtx, t, st, backend, mcpSrv, now)
}

func assertInProcessEjectedDiagnostics(actCtx context.Context, t *testing.T, st store.Store, backend mcpserver.Backend, now time.Time) {
	t.Helper()
	ejectedItem, err := st.UpsertQueueItem(actCtx, domain.QueueItem{
		RepoFullName:  "acme/app",
		PRNumber:      21,
		BaseBranch:    "main",
		HeadBranch:    "fix/tests",
		HeadSHA:       "deadbeef",
		Title:         "Failing PR",
		State:         domain.StateEjected,
		EjectCategory: domain.EjectCIFailed,
		LastError:     "CI check unit failed",
		CIObservation: domain.CIObservation{
			HeadSHA:    "deadbeef",
			Reason:     "ci_failed",
			Summary:    "unit job failed",
			ObservedAt: now,
			FailedJobs: []domain.FailedJobSummary{{
				ID:         501,
				Name:       "unit",
				Conclusion: "failure",
				URL:        "https://forge.example/acme/app/actions/runs/501",
				LogTail:    "FAIL TestInProcess\nassertion failed",
			}},
		},
		EnqueuedAt:  now.Add(-time.Minute),
		CompletedAt: now,
	})
	if err != nil {
		t.Fatalf("UpsertQueueItem ejected: %v", err)
	}

	ejectRes, err := backend.WaitPR(actCtx, "acme", "app", 21, railclient.WaitPROptions{Timeout: time.Second, PollFallback: time.Second})
	if err != nil {
		t.Fatalf("WaitPR ejected: %v", err)
	}
	if !ejectRes.Terminal || ejectRes.TimedOut || ejectRes.State != "EJECTED" || ejectRes.Item == nil || ejectRes.Item.ID != ejectedItem.ID {
		t.Fatalf("unexpected ejected result: %+v", ejectRes)
	}
	if ejectRes.Item.EjectCategory == nil || *ejectRes.Item.EjectCategory != "ci_failed" || ejectRes.Item.LastError != "CI check unit failed" {
		t.Fatalf("missing ejection metadata: %+v", ejectRes.Item)
	}
	if ejectRes.Diagnostics == nil || ejectRes.Diagnostics.FailedJobs == nil || len(*ejectRes.Diagnostics.FailedJobs) != 1 {
		t.Fatalf("expected C1 failed_jobs diagnostics, got %+v", ejectRes.Diagnostics)
	}
	if !strings.Contains(*(*ejectRes.Diagnostics.FailedJobs)[0].LogTail, "FAIL TestInProcess") {
		t.Fatalf("missing failed job log_tail: %+v", (*ejectRes.Diagnostics.FailedJobs)[0])
	}
}

func assertInProcessBrokerWakeup(actCtx context.Context, t *testing.T, st store.Store, backend mcpserver.Backend, now time.Time) {
	t.Helper()
	activeItem, err := st.UpsertQueueItem(actCtx, domain.QueueItem{
		RepoFullName:   "acme/app",
		PRNumber:       22,
		BaseBranch:     "main",
		HeadBranch:     "feat/sse",
		HeadSHA:        "cafebabe",
		Title:          "Live PR",
		State:          domain.StateWaitingCI,
		EnqueuedAt:     now,
		StateEnteredAt: now,
	})
	if err != nil {
		t.Fatalf("UpsertQueueItem active: %v", err)
	}

	go func() {
		time.Sleep(40 * time.Millisecond)
		updated := activeItem
		updated.State = domain.StateMerged
		updated.MergedByQueue = true
		updated.CompletedAt = time.Now().UTC()
		_ = st.UpdateQueueItem(context.Background(), updated)
	}()

	start := time.Now()
	mergeRes, err := backend.WaitPR(actCtx, "acme", "app", 22, railclient.WaitPROptions{
		Timeout:      5 * time.Second,
		PollFallback: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("WaitPR broker wakeup: %v", err)
	}
	if !mergeRes.Terminal || mergeRes.TimedOut || mergeRes.State != "MERGED" {
		t.Fatalf("unexpected broker merge result: %+v", mergeRes)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("expected immediate broker wakeup well before 10s poll fallback, took %v", time.Since(start))
	}
}

func assertInProcessTimeoutAndRBAC(actCtx context.Context, t *testing.T, st store.Store, backend mcpserver.Backend, mcpSrv *mcpserver.Server, now time.Time) {
	t.Helper()
	if _, err := st.UpsertQueueItem(actCtx, domain.QueueItem{
		RepoFullName:   "acme/app",
		PRNumber:       23,
		BaseBranch:     "main",
		HeadBranch:     "feat/slow",
		HeadSHA:        "12345678",
		Title:          "Waiting PR",
		State:          domain.StateQueued,
		EnqueuedAt:     now,
		StateEnteredAt: now,
	}); err != nil {
		t.Fatalf("UpsertQueueItem queued: %v", err)
	}

	req := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"mq_wait_pr","arguments":{"repo":"acme/app","pr":23,"timeout_sec":1}}}`
	respBytes, isNotif, _, _, parseErr := mcpSrv.HandleMessage(actCtx, []byte(req))
	if isNotif || parseErr {
		t.Fatalf("unexpected HandleMessage flags: isNotif=%v parseErr=%v", isNotif, parseErr)
	}
	var decoded struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(respBytes, &decoded); err != nil {
		t.Fatalf("unmarshal MCP response: %v", err)
	}
	if decoded.Result.IsError || len(decoded.Result.Content) == 0 {
		t.Fatalf("expected normal tool result on timeout, got %+v", decoded.Result)
	}
	var payload railclient.WaitPRResult
	if err := json.Unmarshal([]byte(decoded.Result.Content[0].Text), &payload); err != nil {
		t.Fatalf("unmarshal WaitPRResult: %v", err)
	}
	if payload.Terminal || !payload.TimedOut || payload.State != "QUEUED" {
		t.Fatalf("unexpected timeout payload: %+v", payload)
	}

	noQueuesCtx := auth.WithActor(context.Background(), &auth.Actor{
		UserID:       "0195b4e2-3d9a-7000-8000-000000000999",
		Username:     "metrics-only",
		Role:         auth.RoleViewer,
		Capabilities: []auth.Capability{auth.CapMetricsRead},
	})
	if _, err := backend.WaitPR(noQueuesCtx, "acme", "app", 21, railclient.WaitPROptions{Timeout: time.Second}); err == nil {
		t.Fatalf("expected forbidden error for actor without queues.read")
	}
}

func TestInProcessMCPWaitPRWithoutBrokerFallsBackToPolling(t *testing.T) {
	actCtx, st, _, backend, _ := newInProcessWaitFixture(t, false)
	now := time.Now().UTC()

	item, err := st.UpsertQueueItem(actCtx, domain.QueueItem{
		RepoFullName:   "acme/app",
		PRNumber:       31,
		BaseBranch:     "main",
		HeadBranch:     "feat/poll",
		HeadSHA:        "abcdef01",
		Title:          "Fallback Poll PR",
		State:          domain.StateQueued,
		EnqueuedAt:     now,
		StateEnteredAt: now,
	})
	if err != nil {
		t.Fatalf("UpsertQueueItem: %v", err)
	}

	go func() {
		time.Sleep(40 * time.Millisecond)
		updated := item
		updated.State = domain.StateMerged
		updated.MergedByQueue = true
		updated.CompletedAt = time.Now().UTC()
		_ = st.UpdateQueueItem(context.Background(), updated)
	}()

	res, err := backend.WaitPR(actCtx, "acme", "app", 31, railclient.WaitPROptions{
		Timeout:      2 * time.Second,
		PollFallback: 25 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("WaitPR without broker: %v", err)
	}
	if !res.Terminal || res.TimedOut || res.State != "MERGED" {
		t.Fatalf("unexpected fallback poll result: %+v", res)
	}
}
