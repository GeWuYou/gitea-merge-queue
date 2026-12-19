package scheduler

import (
	"sort"
	"strings"

	"github.com/GeWuYou/mergerail/internal/domain"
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
	SelectNext(repoFullName string, eff domain.EffectivePolicy, repoItems []domain.QueueItem, allOpen []domain.QueueItem, pool *domain.RunnerPool, resolvePool func(string) *domain.RunnerPool) ScheduleDecision
}

// SerialPoolStrategy enforces strictly 1 active head per (repo, base_branch)
// and respects the shared cross-repo RunnerPool max_active quota.
type SerialPoolStrategy struct{}

func (SerialPoolStrategy) Name() string { return "serial-pool" }

func (SerialPoolStrategy) SelectNext(
	repoFullName string,
	eff domain.EffectivePolicy,
	repoItems []domain.QueueItem,
	allOpen []domain.QueueItem,
	pool *domain.RunnerPool,
	resolvePool func(string) *domain.RunnerPool,
) ScheduleDecision {
	if !eff.Enabled {
		return ScheduleDecision{Reason: "global queue disabled"}
	}
	if eff.Paused {
		return ScheduleDecision{Reason: "repository paused"}
	}

	// Track base branches that already have an active head in this repository.
	activeBase := make(map[string]bool)
	for _, it := range repoItems {
		if it.State.IsActive() {
			activeBase[it.BaseBranch] = true
		}
	}

	// Check cross-repository Runner Pool quota if this repo belongs to an enabled pool.
	if pool != nil && pool.Enabled {
		poolActive := CountPoolActive(allOpen, pool, resolvePool)
		if poolActive >= pool.MaxActive {
			return ScheduleDecision{Reason: "runner pool at capacity"}
		}
	}

	// Filter eligible QUEUED candidates whose base branch currently has no active head.
	candidates := make([]domain.QueueItem, 0)
	for _, it := range repoItems {
		if it.State != domain.StateQueued {
			continue
		}
		if activeBase[it.BaseBranch] {
			continue
		}
		candidates = append(candidates, it)
	}
	if len(candidates) == 0 {
		return ScheduleDecision{Reason: "no eligible queued items"}
	}
	sort.Slice(candidates, func(i, j int) bool {
		return domain.PriorityLess(candidates[i], candidates[j])
	})
	chosen := candidates[0]
	return ScheduleDecision{Promote: &chosen}
}

// CountPoolActive counts how many active (repo, base_branch) runner slots currently run across repos belonging to pool.
// When resolvePool is provided, only repos whose resolved pool matches pool.Name are counted (preventing catch-all "*" pools
// from double-counting or starving repos assigned to more specific pools).
// A multi-PR speculative batch on one (repo, base_branch) counts as 1 runner slot.
func CountPoolActive(allOpen []domain.QueueItem, pool *domain.RunnerPool, resolvePool func(string) *domain.RunnerPool) int {
	if pool == nil {
		return 0
	}
	slots := make(map[string]struct{})
	for _, it := range allOpen {
		if !it.State.IsActive() {
			continue
		}
		if itemBelongsToPool(it.RepoFullName, pool, resolvePool) {
			key := strings.ToLower(it.RepoFullName) + "\x00" + it.BaseBranch
			slots[key] = struct{}{}
		}
	}
	return len(slots)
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
