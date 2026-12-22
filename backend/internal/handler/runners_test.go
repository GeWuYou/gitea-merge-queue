package handler_test

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/handler"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/runnermon"
	"github.com/GeWuYou/mergerail/internal/scheduler"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
)

type staticRunnerMon struct {
	snap runnermon.Snapshot
}

func (s staticRunnerMon) Snapshot() runnermon.Snapshot { return s.snap.Clone() }

func TestListRunnersAndDiagnosticRecommendations(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "runners.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	fc := stubForge{}
	pm, err := policy.NewManager(ctx, st, fc, nil)
	if err != nil {
		t.Fatalf("policy manager: %v", err)
	}
	eng := scheduler.NewEngine(st, fc, pm, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	now := time.Date(2026, 12, 22, 18, 0, 0, 0, time.UTC)
	mon := staticRunnerMon{
		snap: runnermon.Snapshot{
			ProbeScope:       runnermon.ScopeAdmin,
			ObservedAt:       now,
			OnlineCount:      1,
			OfflineCount:     1,
			StaleCount:       1,
			WaitingJobsTotal: 5,
			RunningJobsTotal: 1,
			MaxWaitSec:       140,
			Runners: []runnermon.RunnerView{
				{ID: 1, Name: "linux-1", Scope: "admin", Labels: []string{"ci-general"}, Status: "online", Online: true, Busy: true},
				{ID: 2, Name: "old-box", Scope: "admin", Labels: []string{"ci-general"}, Status: "offline", Online: false, Stale: true},
			},
			LabelBacklogs: []runnermon.LabelBacklog{
				{Label: "ci-general", OnlineRunners: 1, BusyRunners: 1, WaitingJobs: 5, RunningJobs: 1, MaxWaitSec: 140},
			},
			RepoBacklogs: []runnermon.RepoBacklog{
				{RepoFullName: "acme/app", WaitingJobs: 5, RunningJobs: 1, MaxWaitSec: 140},
			},
		},
	}

	srv := handler.NewServer("test", "http://gitea:3000", "", st, pm, eng, nil).
		WithRunnerMonitor(mon)

	resp, err := srv.ListRunners(ctx, generated.ListRunnersRequestObject{})
	if err != nil {
		t.Fatalf("ListRunners: %v", err)
	}
	okResp, ok := resp.(generated.ListRunners200JSONResponse)
	if !ok {
		t.Fatalf("unexpected response %T", resp)
	}
	if okResp.ProbeScope != generated.RunnerProbeScopeAdmin || okResp.OnlineCount != 1 || okResp.StaleCount != 1 || okResp.WaitingJobsTotal != 5 {
		t.Fatalf("unexpected runner topology: %+v", okResp)
	}

	diagResp, err := srv.GetDiagnosticBrief(ctx, generated.GetDiagnosticBriefRequestObject{})
	if err != nil {
		t.Fatalf("GetDiagnosticBrief: %v", err)
	}
	diagOK, ok := diagResp.(generated.GetDiagnosticBrief200JSONResponse)
	if !ok {
		t.Fatalf("unexpected diagnostic response %T", diagResp)
	}
	if diagOK.RunnerTopology == nil || diagOK.RunnerTopology.WaitingJobsTotal != 5 {
		t.Fatalf("expected runner_topology in diagnostic brief, got %+v", diagOK.RunnerTopology)
	}
	seenCodes := map[string]bool{}
	for _, rec := range diagOK.Recommendations {
		seenCodes[rec.Code] = true
	}
	if !seenCodes["runners_stale_offline"] || !seenCodes["runner_queue_backlog_high"] {
		t.Fatalf("expected stale & backlog recommendations, got %+v", diagOK.Recommendations)
	}
}
