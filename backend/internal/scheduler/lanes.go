package scheduler

import (
	"context"
	"strings"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

func normalizeLane(lane string) string {
	return strings.ToLower(strings.TrimSpace(lane))
}

func branchLaneKey(baseBranch, lane string) string {
	return baseBranch + "\x00" + normalizeLane(lane)
}

// lanesConflict reports whether two lanes on the same (repo, base_branch) cannot run concurrently.
// Empty lanes preserve legacy single-lane exclusivity, and LaneShared acts as a strict barrier
// against all other lanes on the same base branch.
func lanesConflict(a, b string) bool {
	la := normalizeLane(a)
	lb := normalizeLane(b)
	if la == "" || lb == "" {
		return true
	}
	if la == domain.LaneShared || lb == domain.LaneShared {
		return true
	}
	return la == lb
}

type activeBranchLanes map[string][]string

func collectActiveBranchLanes(items []domain.QueueItem, batches []domain.QueueBatch) activeBranchLanes {
	active := make(activeBranchLanes)
	for _, it := range items {
		if it.State.IsActive() {
			active[it.BaseBranch] = append(active[it.BaseBranch], normalizeLane(it.Lane))
		}
	}
	for _, b := range batches {
		if b.State.IsActive() {
			active[b.BaseBranch] = append(active[b.BaseBranch], normalizeLane(b.Lane))
		}
	}
	return active
}

func (a activeBranchLanes) blocks(baseBranch, lane string) bool {
	for _, activeLane := range a[baseBranch] {
		if lanesConflict(activeLane, lane) {
			return true
		}
	}
	return false
}

func isConfiguredOrSharedLane(lanes []domain.QueueLane, lane string) bool {
	norm := normalizeLane(lane)
	if norm == "" {
		return false
	}
	if norm == domain.LaneShared {
		return true
	}
	for _, l := range lanes {
		if normalizeLane(l.Name) == norm {
			return true
		}
	}
	return false
}

func (e *Engine) classifyPRLane(ctx context.Context, owner, repo string, eff domain.EffectivePolicy, prNumber int) string {
	if len(eff.Lanes) == 0 {
		return ""
	}
	inspector, ok := e.forge.(forge.PullFilesInspector)
	if !ok {
		return domain.LaneShared
	}
	files, err := inspector.ListPullFiles(ctx, owner, repo, prNumber)
	if err != nil {
		e.logger.Warn("list pull files for lane classification failed; using shared barrier",
			"repo", owner+"/"+repo, "pr", prNumber, "error", err)
		return domain.LaneShared
	}
	return domain.ClassifyPRLane(eff.Lanes, files)
}

func (e *Engine) refreshItemLane(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
	existing *domain.QueueItem,
	headChanged bool,
) bool {
	if existing.State.IsActive() {
		return false
	}
	if len(eff.Lanes) == 0 {
		if existing.Lane != "" {
			existing.Lane = ""
			return true
		}
		return false
	}
	if !headChanged && isConfiguredOrSharedLane(eff.Lanes, existing.Lane) {
		return false
	}
	nextLane := e.classifyPRLane(ctx, owner, repo, eff, existing.PRNumber)
	if existing.Lane == nextLane {
		return false
	}
	existing.Lane = nextLane
	return true
}
