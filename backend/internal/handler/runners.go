package handler

import (
	"context"
	"fmt"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/runnermon"
)

// ListRunners returns the latest cached Forge Actions runner topology and job backlog snapshot.
func (s *Server) ListRunners(ctx context.Context, _ generated.ListRunnersRequestObject) (generated.ListRunnersResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapDashboardRead); err != nil {
		return nil, err
	}
	return generated.ListRunners200JSONResponse(s.currentRunnerTopologyDTO()), nil
}

func (s *Server) currentRunnerTopologyDTO() generated.RunnerTopologyResponse {
	mon := s.runnerMon
	if mon == nil && s.engine != nil {
		mon = s.engine.RunnerMonitor()
	}
	if mon == nil {
		return toRunnerTopologyDTO(runnermon.Snapshot{
			ProbeScope: runnermon.ScopeUnavailable,
			ObservedAt: time.Now().UTC(),
		})
	}
	return toRunnerTopologyDTO(mon.Snapshot())
}

func toRunnerTopologyDTO(snap runnermon.Snapshot) generated.RunnerTopologyResponse {
	scope := snap.ProbeScope
	if scope == "" {
		scope = runnermon.ScopeUnavailable
	}
	observedAt := snap.ObservedAt
	if observedAt.IsZero() {
		observedAt = time.Now().UTC()
	}

	runners := make([]generated.ForgeRunnerView, 0, len(snap.Runners))
	for _, r := range snap.Runners {
		labels := append([]string(nil), r.Labels...)
		if labels == nil {
			labels = []string{}
		}
		runners = append(runners, generated.ForgeRunnerView{
			ID:           r.ID,
			Name:         r.Name,
			Scope:        r.Scope,
			Labels:       labels,
			Status:       r.Status,
			Busy:         r.Busy,
			Online:       r.Online,
			Stale:        r.Stale,
			Ephemeral:    r.Ephemeral,
			Version:      strPtrOrNil(r.Version),
			LastOnline:   timePtrOrNil(r.LastOnline),
			ObservedOnly: r.ObservedOnly,
		})
	}

	labelBacklogs := make([]generated.RunnerLabelBacklog, 0, len(snap.LabelBacklogs))
	for _, lb := range snap.LabelBacklogs {
		labelBacklogs = append(labelBacklogs, generated.RunnerLabelBacklog{
			Label:         lb.Label,
			OnlineRunners: lb.OnlineRunners,
			BusyRunners:   lb.BusyRunners,
			WaitingJobs:   lb.WaitingJobs,
			RunningJobs:   lb.RunningJobs,
			MaxWaitSec:    lb.MaxWaitSec,
		})
	}

	repoBacklogs := make([]generated.RunnerRepoBacklog, 0, len(snap.RepoBacklogs))
	for _, rb := range snap.RepoBacklogs {
		repoBacklogs = append(repoBacklogs, generated.RunnerRepoBacklog{
			RepoFullName: rb.RepoFullName,
			WaitingJobs:  rb.WaitingJobs,
			RunningJobs:  rb.RunningJobs,
			MaxWaitSec:   rb.MaxWaitSec,
		})
	}

	return generated.RunnerTopologyResponse{
		ProbeScope:       generated.RunnerProbeScope(scope),
		ObservedAt:       observedAt,
		OnlineCount:      snap.OnlineCount,
		OfflineCount:     snap.OfflineCount,
		StaleCount:       snap.StaleCount,
		WaitingJobsTotal: snap.WaitingJobsTotal,
		RunningJobsTotal: snap.RunningJobsTotal,
		MaxWaitSec:       snap.MaxWaitSec,
		Runners:          runners,
		LabelBacklogs:    labelBacklogs,
		RepoBacklogs:     repoBacklogs,
	}
}

func appendRunnerDiagnosticRecommendations(
	recs []generated.DiagnosticRecommendation,
	gp domain.GlobalPolicy,
	topo generated.RunnerTopologyResponse,
) []generated.DiagnosticRecommendation {
	if (topo.ProbeScope == generated.RunnerProbeScopeAdmin || topo.ProbeScope == generated.RunnerProbeScopeOrgRepo) &&
		topo.OnlineCount == 0 && len(topo.Runners) > 0 {
		recs = append(recs, generated.DiagnosticRecommendation{
			Severity:        generated.DiagnosticRecommendationSeverityAction,
			Code:            "runners_all_offline",
			Title:           "All registered Forge Actions runners are offline",
			Message:         fmt.Sprintf("%d registered runner(s) are offline (%d stale >24h) and 0 are online.", topo.OfflineCount, topo.StaleCount),
			SuggestedAction: "Check runner host services and inspect live status with `mergerail runners list`.",
		})
	}
	if topo.StaleCount > 0 {
		recs = append(recs, generated.DiagnosticRecommendation{
			Severity:        generated.DiagnosticRecommendationSeverityWarning,
			Code:            "runners_stale_offline",
			Title:           "Stale offline Forge runners detected",
			Message:         fmt.Sprintf("%d registered runner(s) have been offline for more than 24 hours.", topo.StaleCount),
			SuggestedAction: "Inspect stale runners via `mergerail runners list` and prune decommissioned runner registrations on your Forge.",
		})
	}
	threshold := gp.EffectiveRunnerBackpressureWaitingThreshold()
	if topo.WaitingJobsTotal >= threshold {
		action := "Inspect waiting job pressure via `mergerail runners list`, scale runner capacity, or tune `runner_backpressure_waiting_threshold`."
		if !gp.RunnerBackpressureEnabled {
			action = "Enable adaptive runner backpressure via `mergerail policy set --runner-backpressure-enabled true` so speculative slots do not starve the head PR."
		}
		recs = append(recs, generated.DiagnosticRecommendation{
			Severity:        generated.DiagnosticRecommendationSeverityWarning,
			Code:            "runner_queue_backlog_high",
			Title:           "High Forge Actions waiting job backlog",
			Message:         fmt.Sprintf("%d Actions job(s) are waiting for runners (oldest wait %ds, %d running).", topo.WaitingJobsTotal, topo.MaxWaitSec, topo.RunningJobsTotal),
			SuggestedAction: action,
		})
	}
	return recs
}
