package scheduler

import (
	"fmt"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/runnermon"
)

const runnerOfflineNotifyInterval = 15 * time.Minute

func hasQueuedItems(items []domain.QueueItem) bool {
	for _, it := range items {
		if it.State == domain.StateQueued {
			return true
		}
	}
	return false
}

func (e *Engine) shouldPauseQueuedAdmission(eff domain.EffectivePolicy, fullName string, items []domain.QueueItem) bool {
	return hasQueuedItems(items) && e.shouldPauseForOfflineRunners(eff, fullName)
}

func excludeBatchOwnedQueuedItems(items []domain.QueueItem, activeBatches []domain.QueueBatch) []domain.QueueItem {
	for _, batch := range activeBatches {
		// An interrupted terminal transition may have detached some members
		// already. The active batch still owns its branch until it is closed.
		filtered := items[:0]
		for _, item := range items {
			if item.State == domain.StateQueued && item.BaseBranch == batch.BaseBranch {
				continue
			}
			filtered = append(filtered, item)
		}
		items = filtered
	}
	return items
}

// isSpeculativeBackpressured reports whether adaptive backpressure should cap
// speculative train depth to 1 for fullName due to Forge job queue backlog.
func (e *Engine) isSpeculativeBackpressured(eff domain.EffectivePolicy, fullName string) bool {
	if !eff.RunnerBackpressureEnabled || e.runnerMon == nil {
		return false
	}
	snap := e.runnerMon.Snapshot()
	threshold := eff.EffectiveRunnerBackpressureWaitingThreshold()
	waiting := snap.RepoWaitingJobs(fullName)
	if len(snap.RepoBacklogs) == 0 {
		waiting = snap.WaitingJobsTotal
	}
	if waiting >= threshold {
		e.logger.Info("runner backpressure capping speculative train depth to 1",
			"repo", fullName,
			"waiting_jobs", waiting,
			"threshold", threshold,
			"probe_scope", snap.ProbeScope,
		)
		return true
	}
	return false
}

// shouldPauseForOfflineRunners reports whether direct runner telemetry shows zero
// online runners while registered runners exist, pausing new admissions cleanly.
func (e *Engine) shouldPauseForOfflineRunners(eff domain.EffectivePolicy, fullName string) bool {
	if !eff.RunnerBackpressureEnabled || e.runnerMon == nil {
		return false
	}
	snap := e.runnerMon.Snapshot()
	if snap.ProbeScope != runnermon.ScopeAdmin && snap.ProbeScope != runnermon.ScopeOrgRepo {
		return false
	}
	if snap.OnlineCount > 0 || len(snap.Runners) == 0 {
		return false
	}
	e.logger.Warn("runner backpressure pausing new queue admissions: zero online runners",
		"repo", fullName,
		"offline_runners", snap.OfflineCount,
		"stale_runners", snap.StaleCount,
		"probe_scope", snap.ProbeScope,
	)
	e.maybeNotifyRunnersOffline(fullName, snap)
	return true
}

func (e *Engine) maybeNotifyRunnersOffline(fullName string, snap runnermon.Snapshot) {
	now := e.now()
	e.runnerOfflineNotifyMu.Lock()
	if !e.lastRunnerOfflineNotify.IsZero() && now.Sub(e.lastRunnerOfflineNotify) < runnerOfflineNotifyInterval {
		e.runnerOfflineNotifyMu.Unlock()
		return
	}
	e.lastRunnerOfflineNotify = now
	e.runnerOfflineNotifyMu.Unlock()

	e.notify(
		domain.NotifyEventRunnerOffline,
		fmt.Sprintf("All %d configured Forge Actions runner(s) are offline; pausing new queue admissions for %s", len(snap.Runners), fullName),
		map[string]any{
			"repo":          fullName,
			"probe_scope":   snap.ProbeScope,
			"runners_total": len(snap.Runners),
			"offline_count": snap.OfflineCount,
			"stale_count":   snap.StaleCount,
			"waiting_jobs":  snap.WaitingJobsTotal,
		},
	)
}
