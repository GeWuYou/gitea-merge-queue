package scheduler

import (
	"context"
	"fmt"
	"sort"
	"strconv"

	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

type candidateOpts struct {
	BaseBranch             string
	Lane                   string
	BaseSHA                string
	BaseRef                string
	ParentBatchID          string
	TrainPosition          int
	CandidateKind          domain.CandidateKind
	BisectParentID         string
	BisectSide             string
	BisectDepth            int
	Single                 bool
	AllowManualMerge       bool
	AllowBaseConflictDefer bool
	ReserveSlot            bool
}

type baseBatchGroup struct {
	base       string
	lane       string
	candidates []domain.QueueItem
	urgent     bool
}

// isUrgentQueueItem reports whether a queue item belongs to the urgent priority lane
// (e.g. priority/urgent=0 or manual promote=-10).
func isUrgentQueueItem(it domain.QueueItem) bool {
	return it.PriorityWeight <= domain.PriorityUrgent
}

// isolatePriorityLaneCandidates isolates urgent PRs from normal PRs so urgent items form
// dedicated CandidateKindPriority candidates and are never diluted behind normal PRs.
// Input candidates must already be sorted by domain.PriorityLess.
func isolatePriorityLaneCandidates(candidates []domain.QueueItem) ([]domain.QueueItem, bool) {
	if len(candidates) == 0 {
		return nil, false
	}
	if !isUrgentQueueItem(candidates[0]) {
		return candidates, false
	}
	urgent := make([]domain.QueueItem, 0, len(candidates))
	for _, cand := range candidates {
		if isUrgentQueueItem(cand) {
			urgent = append(urgent, cand)
		}
	}
	return urgent, true
}

func selectBatchCandidatesByBase(eff domain.EffectivePolicy, reloaded []domain.QueueItem, activeBatches []domain.QueueBatch) (string, []domain.QueueItem) {
	groups := selectOrderedBatchBaseGroups(eff, reloaded, activeBatches)
	if len(groups) == 0 {
		return "", nil
	}
	return groups[0].base, groups[0].candidates
}

func selectOrderedBatchBaseGroups(eff domain.EffectivePolicy, reloaded []domain.QueueItem, activeBatches []domain.QueueBatch) []baseBatchGroup {
	// Group QUEUED non-force-serial items by (baseBranch, lane), skipping slots blocked by active heads/batches.
	activeLanes := collectActiveBranchLanes(reloaded, activeBatches)

	bySlot := make(map[string][]domain.QueueItem)
	for _, it := range reloaded {
		if it.State != domain.StateQueued || it.ForceSerial || activeLanes.blocks(it.BaseBranch, it.Lane) {
			continue
		}
		key := branchLaneKey(it.BaseBranch, it.Lane)
		bySlot[key] = append(bySlot[key], it)
	}
	if len(bySlot) == 0 {
		return nil
	}

	groups := make([]baseBatchGroup, 0, len(bySlot))
	for _, list := range bySlot {
		sort.Slice(list, func(i, j int) bool { return domain.PriorityLess(list[i], list[j]) })
		laneList, urgent := isolatePriorityLaneCandidates(list)
		isolated := isolateBatchCandidatesByAuthorClass(eff, laneList)
		if len(isolated) > 0 {
			groups = append(groups, baseBatchGroup{
				base:       isolated[0].BaseBranch,
				lane:       normalizeLane(isolated[0].Lane),
				candidates: isolated,
				urgent:     urgent,
			})
		}
	}
	sort.Slice(groups, func(i, j int) bool {
		if domain.PriorityLess(groups[i].candidates[0], groups[j].candidates[0]) {
			return true
		}
		if domain.PriorityLess(groups[j].candidates[0], groups[i].candidates[0]) {
			return false
		}
		if groups[i].base != groups[j].base {
			return groups[i].base < groups[j].base
		}
		return groups[i].lane < groups[j].lane
	})
	return groups
}

func (e *Engine) tryStartUrgentPriorityBatch(
	ctx context.Context,
	owner, repo, fullName string,
	repoInfo forge.Repository,
	eff domain.EffectivePolicy,
	g baseBatchGroup,
	activeBatches []domain.QueueBatch,
	commitStyle string,
) (batchAttemptResult, bool) {
	chosenBase, chosenCandidates := g.base, g.candidates
	compatible, compatReason, _ := e.checkBatchCompatibility(ctx, owner, repo, repoInfo, chosenBase, commitStyle)
	if !compatible {
		e.logger.Info("priority batch mode skipped; falling back to serial", "repo", fullName, "base", chosenBase, "reason", compatReason)
		return batchAttemptNone, false
	}
	maxSize := eff.EffectiveBatchMaxSize()
	if len(chosenCandidates) > maxSize {
		chosenCandidates = chosenCandidates[:maxSize]
	}
	if !e.startCandidateWithOpts(ctx, owner, repo, eff, chosenCandidates, candidateOpts{
		BaseBranch:       chosenBase,
		Lane:             g.lane,
		CandidateKind:    domain.CandidateKindPriority,
		Single:           len(chosenCandidates) == 1,
		AllowManualMerge: repoInfo.AllowManualMerge,
		ReserveSlot:      true,
	}) {
		return batchAttemptNone, false
	}
	if afterBatches, err := e.store.ListActiveBatchesByRepo(ctx, fullName); err == nil && len(afterBatches) > len(activeBatches) {
		return batchAttemptStarted, false
	}
	return batchAttemptBlocked, false
}

// maybePreemptForUrgent aborts non-urgent WAITING_CI batches on base branches where an
// urgent QUEUED PR is waiting, when eff.PreemptOnUrgent is enabled.
// It NEVER preempts BUILDING, MERGING, or already-urgent (CandidateKindPriority) batches.
func (e *Engine) maybePreemptForUrgent(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
) {
	if !eff.Enabled || eff.Paused || eff.DryRun || !eff.PreemptOnUrgent {
		return
	}
	fullName := owner + "/" + repo
	if e.shouldPauseForOfflineRunners(eff, fullName) {
		return
	}
	if fw, frozen := eff.ActiveFreezeWindow(e.now()); frozen && !fw.AllowUrgentBypass {
		return
	}

	items, err := e.store.ListOpenQueueItemsByRepo(ctx, fullName)
	if err != nil {
		return
	}
	activeBatches, err := e.store.ListActiveBatchesByRepo(ctx, fullName)
	if err != nil || len(activeBatches) == 0 {
		return
	}

	urgentByBase := indexUrgentQueuedByBase(items)
	if len(urgentByBase) == 0 {
		return
	}

	itemByPR := indexQueueItems(items)
	byBranch, branchOrder := groupBatchesByBranch(activeBatches)
	for _, base := range branchOrder {
		urgentItem, hasUrgent := urgentByBase[base]
		if !hasUrgent {
			continue
		}
		branchBatches := filterConflictingLaneBatches(byBranch[base], urgentItem.Lane)
		if !canPreemptBranchBatches(branchBatches, itemByPR) {
			continue
		}
		sort.Slice(branchBatches, func(i, j int) bool {
			return branchBatches[i].TrainPosition > branchBatches[j].TrainPosition
		})
		for _, batch := range branchBatches {
			e.preemptWaitingCIBatch(ctx, owner, repo, batch, urgentItem, itemByPR)
		}
	}
}

func filterConflictingLaneBatches(batches []domain.QueueBatch, lane string) []domain.QueueBatch {
	out := make([]domain.QueueBatch, 0, len(batches))
	for _, b := range batches {
		if lanesConflict(b.Lane, lane) {
			out = append(out, b)
		}
	}
	return out
}

func indexUrgentQueuedByBase(items []domain.QueueItem) map[string]domain.QueueItem {
	urgentByBase := make(map[string]domain.QueueItem)
	for _, it := range items {
		if it.State != domain.StateQueued || !isUrgentQueueItem(it) {
			continue
		}
		if cur, exists := urgentByBase[it.BaseBranch]; !exists || domain.PriorityLess(it, cur) {
			urgentByBase[it.BaseBranch] = it
		}
	}
	return urgentByBase
}

func canPreemptBranchBatches(branchBatches []domain.QueueBatch, itemByPR map[int]domain.QueueItem) bool {
	if len(branchBatches) == 0 {
		return false
	}
	for _, b := range branchBatches {
		if b.State != domain.BatchWaitingCI {
			return false
		}
		if isBatchUrgent(b, itemByPR) {
			return false
		}
	}
	return true
}

func isBatchUrgent(batch domain.QueueBatch, itemByPR map[int]domain.QueueItem) bool {
	if batch.CandidateKind == domain.CandidateKindPriority {
		return true
	}
	for _, prNum := range batch.MemberPRs {
		if it, ok := itemByPR[prNum]; ok && isUrgentQueueItem(it) {
			return true
		}
	}
	return false
}

func (e *Engine) preemptWaitingCIBatch(
	ctx context.Context,
	owner, repo string,
	batch domain.QueueBatch,
	urgentItem domain.QueueItem,
	itemByPR map[int]domain.QueueItem,
) {
	ref := domain.FormatCandidateRef(batch.ID)
	reason := fmt.Sprintf("Preempted %s for urgent PR #%d", ref, urgentItem.PRNumber)
	params := map[string]string{
		"ref":    ref,
		"pr":     strconv.Itoa(urgentItem.PRNumber),
		"reason": reason,
	}

	e.cleanupBatchRemote(ctx, owner, repo, batch)

	now := e.now()
	previous := batch.State
	batch.State = domain.BatchAborted
	setBatchLastError(&batch, reason, "queue_err.raw_detail", rawDetailParams(reason))
	batch.CompletedAt = now
	batch.UpdatedAt = now
	for _, prNum := range batch.MemberPRs {
		if it, ok := itemByPR[prNum]; ok && it.BatchID == batch.ID {
			it.BatchID = ""
			if !e.transitionLocalized(ctx, &it, domain.StateQueued, domain.QueueEventBatchPreempted, reason, "event_msg.batch_preempted", params) {
				return
			}
			itemByPR[prNum] = it
		}
	}
	if err := e.store.UpdateBatch(ctx, batch); err != nil {
		e.logger.Warn("persist preempted batch failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
		return
	}
	_ = e.store.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName:  batch.RepoFullName,
		PRNumber:      batch.BatchPRNumber,
		Kind:          string(domain.QueueEventBatchPreempted),
		Actor:         auth.ActorUsername(ctx),
		FromState:     string(previous),
		ToState:       string(domain.BatchAborted),
		HeadSHA:       batch.BatchHeadSHA,
		Message:       reason,
		MessageKey:    "event_msg.batch_preempted",
		MessageParams: params,
	})
}
