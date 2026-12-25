package scheduler

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/policy"
)

// ScheduleDecision describes which queued PRs may become active on a repository branch.
type ScheduleDecision struct {
	Promote *domain.QueueItem
	Reason  string
}

// SchedulingStrategy abstracts queue admission so serial/pool-throttled strategies
// can later be extended with speculative batch strategies on higher-capacity runners.
type SchedulingStrategy interface {
	Name() string
	SelectNext(eff domain.EffectivePolicy, repoItems []domain.QueueItem) ScheduleDecision
}

// SerialPoolStrategy chooses at most one active head per repository branch.
type SerialPoolStrategy struct{}

// Name returns the strategy identifier.
func (SerialPoolStrategy) Name() string { return "serial-pool" }

// SelectNext picks the highest-priority queued PR on any base branch that currently has no active head.
func (s SerialPoolStrategy) SelectNext(
	eff domain.EffectivePolicy,
	repoItems []domain.QueueItem,
) ScheduleDecision {
	return s.SelectNextAt(eff, repoItems, time.Now().UTC())
}

// SelectNextAt evaluates SelectNext at an explicit timestamp (enforcing merge freeze windows).
func (SerialPoolStrategy) SelectNextAt(
	eff domain.EffectivePolicy,
	repoItems []domain.QueueItem,
	now time.Time,
) ScheduleDecision {
	if !eff.Enabled {
		return ScheduleDecision{Reason: "global queue disabled"}
	}
	if eff.Paused {
		return ScheduleDecision{Reason: "repository paused"}
	}
	fw, frozen := eff.ActiveFreezeWindow(now)
	if frozen && !fw.AllowUrgentBypass {
		return ScheduleDecision{Reason: freezeBlockReason(fw)}
	}

	// Track active lanes per base branch so disjoint monorepo lanes may run concurrently
	// while empty/shared lanes preserve strict single-lane / barrier exclusivity.
	activeLanes := collectActiveBranchLanes(repoItems, nil)

	// Filter eligible QUEUED candidates not blocked by an active head on the same (base, lane).
	candidates := make([]domain.QueueItem, 0)
	for _, it := range repoItems {
		if it.State != domain.StateQueued {
			continue
		}
		if activeLanes.blocks(it.BaseBranch, it.Lane) {
			continue
		}
		if frozen && !isUrgentFreezeBypass(fw, it) {
			continue
		}
		candidates = append(candidates, it)
	}
	if len(candidates) == 0 {
		if frozen {
			return ScheduleDecision{Reason: freezeBlockReason(fw)}
		}
		return ScheduleDecision{Reason: "no eligible queued items"}
	}
	sort.Slice(candidates, func(i, j int) bool {
		return domain.PriorityLess(candidates[i], candidates[j])
	})
	chosen := candidates[0]
	return ScheduleDecision{Promote: &chosen}
}

type timedSchedulingStrategy interface {
	SelectNextAt(eff domain.EffectivePolicy, repoItems []domain.QueueItem, now time.Time) ScheduleDecision
}

func (e *Engine) selectNext(eff domain.EffectivePolicy, repoItems []domain.QueueItem) ScheduleDecision {
	if timed, ok := e.strategy.(timedSchedulingStrategy); ok {
		return timed.SelectNextAt(eff, repoItems, e.now())
	}
	return e.strategy.SelectNext(eff, repoItems)
}

// reserveRunnerSlot serializes admission across repositories in this engine.
// persist must only write local state. Remote work starts after it succeeds.
func (e *Engine) reserveRunnerSlot(ctx context.Context, fullName string, persist func() bool) bool {
	e.admissionMu.Lock()
	defer e.admissionMu.Unlock()

	pools := e.policy.Pools()
	resolve := func(repo string) *domain.RunnerPool { return policy.ResolveRunnerPool(pools, repo) }
	if pool := resolve(fullName); pool != nil {
		items, err := e.store.ListOpenQueueItems(ctx)
		if err != nil {
			e.logger.Warn("read queue occupancy for admission failed", "repo", fullName, "error", err)
			return false
		}
		batches, err := e.store.ListActiveBatches(ctx)
		if err != nil {
			e.logger.Warn("read batch occupancy for admission failed", "repo", fullName, "error", err)
			return false
		}
		if CountPoolActive(items, batches, pool, resolve) >= pool.MaxActive {
			e.logger.Debug("runner pool at capacity", "repo", fullName, "pool", pool.Name)
			return false
		}
	}
	return persist()
}

// CountPoolActive counts active runner slots in the resolved pool:
// each active speculative batch counts as 1 slot, and each active serial branch
// (not already covered by an active building candidate batch) counts as 1 slot.
func CountPoolActive(allOpen []domain.QueueItem, batches []domain.QueueBatch, pool *domain.RunnerPool, resolvePool func(string) *domain.RunnerPool) int {
	if pool == nil {
		return 0
	}
	activeBatches := 0
	coveredBuildingPRs := make(map[string]struct{})
	for _, batch := range batches {
		if !batch.State.IsActive() || !itemBelongsToPool(batch.RepoFullName, pool, resolvePool) {
			continue
		}
		activeBatches++
		if batch.State == domain.BatchBuilding {
			repoKey := strings.ToLower(batch.RepoFullName)
			for _, prNum := range batch.MemberPRs {
				coveredBuildingPRs[repoKey+"\x00"+batch.BaseBranch+"\x00"+itoaInt(prNum)] = struct{}{}
			}
		}
	}
	serialBranches := make(map[string]struct{})
	for _, it := range allOpen {
		if !it.State.IsActive() || it.BatchID != "" {
			continue
		}
		if !itemBelongsToPool(it.RepoFullName, pool, resolvePool) {
			continue
		}
		repoKey := strings.ToLower(it.RepoFullName)
		if _, covered := coveredBuildingPRs[repoKey+"\x00"+it.BaseBranch+"\x00"+itoaInt(it.PRNumber)]; covered {
			continue
		}
		serialBranches[repoKey+"\x00"+it.BaseBranch+"\x00"+normalizeLane(it.Lane)] = struct{}{}
	}
	return activeBatches + len(serialBranches)
}

func itoaInt(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// CountPoolQueued counts how many queued/waiting PRs belong to pool.
func CountPoolQueued(allOpen []domain.QueueItem, pool *domain.RunnerPool, resolvePool func(string) *domain.RunnerPool) int {
	if pool == nil {
		return 0
	}
	cnt := 0
	for _, it := range allOpen {
		if it.State != domain.StateQueued && it.State != domain.StateWaitingDep {
			continue
		}
		if itemBelongsToPool(it.RepoFullName, pool, resolvePool) {
			cnt++
		}
	}
	return cnt
}

func itemBelongsToPool(repoFullName string, pool *domain.RunnerPool, resolvePool func(string) *domain.RunnerPool) bool {
	if pool == nil {
		return false
	}
	if resolvePool != nil {
		resolved := resolvePool(repoFullName)
		return resolved != nil && strings.EqualFold(resolved.Name, pool.Name)
	}
	return repoMatchesPool(repoFullName, pool)
}

func repoMatchesPool(repoFullName string, pool *domain.RunnerPool) bool {
	for _, pat := range pool.RepoPatterns {
		if domain.MatchRepoPattern(pat, repoFullName) {
			return true
		}
	}
	return false
}

func splitRepoFullName(full string) (string, string, bool) {
	parts := strings.SplitN(strings.TrimSpace(full), "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}
