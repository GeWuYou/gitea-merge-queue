package scheduler

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/store"
)

const maxConflictChecks = 3

// reconcileRepoLocked synchronizes open labeled PRs with SQLite and advances the active head state machine.
// Caller must hold the per-repo mutex.
func (e *Engine) reconcileRepoLocked(ctx context.Context, owner, repo string) error {
	fullName := owner + "/" + repo
	if !e.policy.Global().IsRepoAllowed(fullName) {
		return nil
	}

	repoInfo, err := e.forge.GetRepo(ctx, owner, repo)
	if err != nil {
		return fmt.Errorf("get repo %s: %w", fullName, err)
	}
	_ = e.store.UpsertKnownRepo(ctx, domain.KnownRepo{
		FullName:          repoInfo.FullName,
		DefaultBranch:     repoInfo.DefaultBranch,
		DefaultMergeStyle: repoInfo.DefaultMergeStyle,
		HTMLURL:           repoInfo.HTMLURL,
		LastSeenAt:        e.now(),
	})

	eff := e.policy.Effective(ctx, owner, repo, repoInfo.DefaultBranch)
	if e.prStatusEnabledForRepo(eff, fullName) {
		defer e.submitLivePRStatuses(ctx, fullName, repoInfo.DefaultBranch, eff.ReconcileActiveSec)
	}
	openPRs, err := e.forge.ListOpenPulls(ctx, owner, repo)
	if err != nil {
		return fmt.Errorf("list open pulls %s: %w", fullName, err)
	}
	prByNum := indexPullRequests(openPRs)

	existingItems, err := e.store.ListOpenQueueItemsByRepo(ctx, fullName)
	if err != nil {
		return fmt.Errorf("list open queue items %s: %w", fullName, err)
	}
	itemByPR := indexQueueItems(existingItems)

	ineligibleReason := e.syncEligiblePRs(ctx, owner, repo, repoInfo.DefaultBranch, eff, openPRs, prByNum, itemByPR)
	e.cleanupTrackedItems(ctx, owner, repo, prByNum, itemByPR, ineligibleReason)
	e.promoteSatisfiedDependencies(ctx, owner, repo, prByNum, itemByPR)

	if err := e.advanceActiveRepoWork(ctx, owner, repo, repoInfo, eff, prByNum); err != nil {
		return err
	}
	if eff.DryRun {
		return nil
	}
	if err := e.runPromotionLoop(ctx, owner, repo, repoInfo, eff, prByNum); err != nil {
		return err
	}
	if err := e.runSpeculativeTrainLoop(ctx, owner, repo, repoInfo, eff); err != nil {
		return err
	}
	if eff.CancelQueuedPRCI {
		e.cancelPreemptedRepoQueuedCI(ctx, owner, repo)
	}
	return nil
}

func indexPullRequests(openPRs []forge.PullRequest) map[int]forge.PullRequest {
	prByNum := make(map[int]forge.PullRequest, len(openPRs))
	for _, pr := range openPRs {
		prByNum[pr.Number] = pr
	}
	return prByNum
}

func indexQueueItems(items []domain.QueueItem) map[int]domain.QueueItem {
	itemByPR := make(map[int]domain.QueueItem, len(items))
	for _, it := range items {
		itemByPR[it.PRNumber] = it
	}
	return itemByPR
}

func (e *Engine) syncEligiblePRs(
	ctx context.Context,
	owner, repo, defaultBranch string,
	eff domain.EffectivePolicy,
	openPRs []forge.PullRequest,
	prByNum map[int]forge.PullRequest,
	itemByPR map[int]domain.QueueItem,
) map[int]string {
	fullName := owner + "/" + repo
	ineligibleReason := make(map[int]string)
	for _, pr := range openPRs {
		eligible, reason := e.isPREligible(ctx, owner, repo, defaultBranch, eff, pr)
		if !eligible {
			ineligibleReason[pr.Number] = reason
			continue
		}
		weight, prioLabel := eff.ResolvePriority(pr.LabelNames())
		deps := ParseDependsOn(pr.Body, pr.Number)
		if existing, ok := itemByPR[pr.Number]; ok {
			e.refreshTrackedQueueItem(ctx, existing, pr, weight, prioLabel, deps, itemByPR)
			continue
		}
		e.enqueueNewPullRequest(ctx, owner, repo, fullName, pr, weight, prioLabel, deps, prByNum, itemByPR)
	}
	return ineligibleReason
}

func (e *Engine) refreshTrackedQueueItem(
	ctx context.Context,
	existing domain.QueueItem,
	pr forge.PullRequest,
	weight int,
	prioLabel string,
	deps []int,
	itemByPR map[int]domain.QueueItem,
) {
	changed := false
	if existing.Title != pr.Title || existing.HeadBranch != pr.HeadBranch {
		existing.Title = pr.Title
		existing.HeadBranch = pr.HeadBranch
		changed = true
	}
	// Keep the target of any active merge intent stable until reconciled.
	if !existing.State.IsActive() && existing.BaseBranch != pr.BaseBranch {
		existing.BaseBranch = pr.BaseBranch
		clearDryRunObservation(&existing)
		changed = true
	}
	// Preserve manual promote (weight < 0) unless explicitly overridden.
	if existing.PriorityWeight >= 0 && (existing.PriorityWeight != weight || existing.PriorityLabel != prioLabel) {
		existing.PriorityWeight = weight
		existing.PriorityLabel = prioLabel
		changed = true
	}
	if !sameIntSlice(existing.DependsOn, deps) {
		existing.DependsOn = deps
		changed = true
	}
	// Non-active queued PRs absorb new pushes cleanly without resetting queue order.
	if !existing.State.IsActive() && existing.HeadSHA != pr.HeadSHA {
		existing.HeadSHA = pr.HeadSHA
		clearDryRunObservation(&existing)
		changed = true
	}
	if !changed {
		return
	}
	existing.UpdatedAt = e.now()
	_ = e.store.UpdateQueueItem(ctx, existing)
	itemByPR[pr.Number] = existing
}

func (e *Engine) enqueueNewPullRequest(
	ctx context.Context,
	owner, repo, fullName string,
	pr forge.PullRequest,
	weight int,
	prioLabel string,
	deps []int,
	prByNum map[int]forge.PullRequest,
	itemByPR map[int]domain.QueueItem,
) {
	initialState := domain.StateQueued
	if len(deps) > 0 && !e.allDepsMerged(ctx, owner, repo, deps, prByNum) {
		initialState = domain.StateWaitingDep
	}
	now := e.now()
	created, err := e.store.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName:   fullName,
		PRNumber:       pr.Number,
		BaseBranch:     pr.BaseBranch,
		HeadBranch:     pr.HeadBranch,
		HeadSHA:        pr.HeadSHA,
		BaseSHA:        pr.BaseSHA,
		Title:          pr.Title,
		Author:         pr.Author,
		HTMLURL:        pr.HTMLURL,
		State:          initialState,
		PriorityWeight: weight,
		PriorityLabel:  prioLabel,
		DependsOn:      deps,
		EnqueuedAt:     now,
		StateEnteredAt: now,
		UpdatedAt:      now,
	})
	if err != nil {
		e.logger.Error("enqueue item failed", "repo", fullName, "pr", pr.Number, "error", err)
		return
	}
	itemByPR[pr.Number] = created
	_ = e.store.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName: fullName, PRNumber: pr.Number, Kind: string(domain.QueueEventEnqueued),
		ToState: string(initialState), HeadSHA: pr.HeadSHA,
		Message:    fmt.Sprintf("Enqueued PR #%d (%s) with priority %d", pr.Number, pr.Title, weight),
		MessageKey: "event_msg.enqueued", MessageParams: map[string]string{"pr": strconv.Itoa(pr.Number), "title": pr.Title, "priority": strconv.Itoa(weight)},
	})
}

func (e *Engine) cleanupTrackedItems(
	ctx context.Context,
	owner, repo string,
	prByNum map[int]forge.PullRequest,
	itemByPR map[int]domain.QueueItem,
	ineligibleReason map[int]string,
) {
	fullName := owner + "/" + repo
	for prNum, it := range itemByPR {
		// A pending merge must see authoritative PR readback before removing it,
		// including members whose temporary PR has already advanced the base.
		if it.State == domain.StateMerging {
			continue
		}
		if _, stillOpen := prByNum[prNum]; !stillOpen {
			fetched, err := e.forge.GetPull(ctx, owner, repo, prNum)
			if err != nil {
				e.logger.Warn("read missing pull request failed", "repo", fullName, "pr", prNum, "error", err)
				continue
			}
			if fetched.Merged {
				e.transitionLocalized(ctx, &it, domain.StateMerged, domain.QueueEventMergedExternally, "PR was merged outside the merge queue", "event_msg.merged_externally", nil)
			} else {
				e.removeItem(ctx, it, "PR closed")
			}
			delete(itemByPR, prNum)
			continue
		}
		if reason, ineligible := ineligibleReason[prNum]; ineligible {
			e.removeItem(ctx, it, reason)
			delete(itemByPR, prNum)
		}
	}
}

func (e *Engine) promoteSatisfiedDependencies(
	ctx context.Context,
	owner, repo string,
	prByNum map[int]forge.PullRequest,
	itemByPR map[int]domain.QueueItem,
) {
	for prNum, it := range itemByPR {
		if it.State != domain.StateWaitingDep {
			continue
		}
		if e.allDepsMerged(ctx, owner, repo, it.DependsOn, prByNum) {
			e.transitionLocalized(ctx, &it, domain.StateQueued, domain.QueueEventDependenciesSatisfied, "All Depends-On pull requests merged", "event_msg.dependencies_satisfied", nil)
			itemByPR[prNum] = it
		}
	}
}

func (e *Engine) advanceActiveRepoWork(
	ctx context.Context,
	owner, repo string,
	repoInfo forge.Repository,
	eff domain.EffectivePolicy,
	prByNum map[int]forge.PullRequest,
) error {
	fullName := owner + "/" + repo
	reloaded, err := e.store.ListOpenQueueItemsByRepo(ctx, fullName)
	if err != nil {
		return err
	}
	e.advanceActiveBatches(ctx, owner, repo, repoInfo, eff, prByNum, indexQueueItems(reloaded))

	reloaded, err = e.store.ListOpenQueueItemsByRepo(ctx, fullName)
	if err != nil {
		return err
	}
	for i := range reloaded {
		if !reloaded[i].State.IsActive() || reloaded[i].BatchID != "" {
			continue
		}
		if eff.DryRun && reloaded[i].MergeAttemptMethod == "" {
			e.transitionLocalized(ctx, &reloaded[i], domain.StateQueued, domain.QueueEventDryRunRequeued, "Released the serial slot for dry-run observation", "event_msg.dry_run_requeued", nil)
			continue
		}
		e.advanceActiveHead(ctx, owner, repo, repoInfo, eff, reloaded[i])
	}
	if eff.DryRun {
		e.observeDryRun(ctx, owner, repo, eff, reloaded, prByNum)
	}
	return nil
}

func (e *Engine) runPromotionLoop(
	ctx context.Context,
	owner, repo string,
	repoInfo forge.Repository,
	eff domain.EffectivePolicy,
	prByNum map[int]forge.PullRequest,
) error {
	fullName := owner + "/" + repo
	// Promote eligible queued PRs via speculative batching (when enabled & compatible)
	// or bounded serial domino loop.
	const maxDominoIterations = 16
	for range maxDominoIterations {
		reloaded, err := e.store.ListOpenQueueItemsByRepo(ctx, fullName)
		if err != nil {
			return err
		}
		activeBatches, err := e.store.ListActiveBatchesByRepo(ctx, fullName)
		if err != nil {
			return err
		}
		if e.tryStartBatch(ctx, owner, repo, repoInfo, eff, reloaded, activeBatches, prByNum) {
			break
		}
		for _, batch := range activeBatches {
			// An interrupted terminal transition may have detached some members
			// already. The active batch still owns its branch until it is closed.
			reloaded = slices.DeleteFunc(reloaded, func(item domain.QueueItem) bool {
				return item.State == domain.StateQueued && item.BaseBranch == batch.BaseBranch
			})
		}
		decision := e.strategy.SelectNext(eff, reloaded)
		if decision.Promote == nil {
			break
		}
		head := *decision.Promote
		if head.PromotedAt.IsZero() {
			head.PromotedAt = e.now()
		}
		if !e.reserveRunnerSlot(ctx, fullName, func() bool {
			clearDryRunObservation(&head)
			return e.transitionLocalized(ctx, &head, domain.StateCheckingHead, domain.QueueEventPromotedToHead, "Promoted to active queue head", "event_msg.promoted_to_head", nil)
		}) {
			break
		}
		e.advanceActiveHead(ctx, owner, repo, repoInfo, eff, head)
		// Stop looping if the newly promoted head is still active (e.g., waiting for CI).
		if e.shouldStopPromotionLoop(ctx, fullName, head.PRNumber) {
			break
		}
	}
	return nil
}

func (e *Engine) shouldStopPromotionLoop(ctx context.Context, fullName string, prNumber int) bool {
	after, err := e.store.GetOpenQueueItem(ctx, fullName, prNumber)
	return err != nil || (after != nil && after.State.IsActive())
}

func (e *Engine) runSpeculativeTrainLoop(
	ctx context.Context,
	owner, repo string,
	repoInfo forge.Repository,
	eff domain.EffectivePolicy,
) error {
	if !e.usesSpeculativeTrain(eff) {
		return nil
	}
	fullName := owner + "/" + repo
	for range eff.EffectiveSpeculativeDepth() {
		reloaded, err := e.store.ListOpenQueueItemsByRepo(ctx, fullName)
		if err != nil {
			return err
		}
		activeBatches, err := e.store.ListActiveBatchesByRepo(ctx, fullName)
		if err != nil {
			return err
		}
		if !e.tryStartSpeculativeTrainSlot(ctx, owner, repo, repoInfo, eff, reloaded, activeBatches) {
			break
		}
	}
	return nil
}

func (e *Engine) cancelPreemptedRepoQueuedCI(ctx context.Context, owner, repo string) {
	fullName := owner + "/" + repo
	latest, err := e.store.ListOpenQueueItemsByRepo(ctx, fullName)
	if err != nil {
		return
	}
	activeByBranch := make(map[string]map[string]bool)
	activeBatchIDs := make(map[string]bool)
	if activeBatches, bErr := e.store.ListActiveBatchesByRepo(ctx, fullName); bErr == nil {
		for _, b := range activeBatches {
			activeBatchIDs[b.ID] = true
			recordBranchActiveSHA(activeByBranch, b.BaseBranch, b.BatchHeadSHA)
		}
	}
	queuedByBranch := make(map[string][]domain.QueueItem)
	for _, it := range latest {
		if it.State.IsActive() && it.BatchID == "" {
			recordBranchActiveSHA(activeByBranch, it.BaseBranch, it.HeadSHA)
		} else if it.State == domain.StateQueued || it.State == domain.StateWaitingDep || (it.State.IsActive() && it.BatchID != "" && activeBatchIDs[it.BatchID]) {
			queuedByBranch[it.BaseBranch] = append(queuedByBranch[it.BaseBranch], it)
		}
	}
	for branch, activeSHAs := range activeByBranch {
		if queued := queuedByBranch[branch]; len(queued) > 0 {
			e.cancelQueuedPRCI(ctx, owner, repo, branch, activeSHAs, queued)
		}
	}
}

func recordBranchActiveSHA(activeByBranch map[string]map[string]bool, baseBranch, sha string) {
	if activeByBranch[baseBranch] == nil {
		activeByBranch[baseBranch] = make(map[string]bool)
	}
	if sha != "" {
		activeByBranch[baseBranch][strings.ToLower(sha)] = true
	}
}

func (e *Engine) isPREligible(
	ctx context.Context,
	owner, repo, defaultBranch string,
	eff domain.EffectivePolicy,
	pr forge.PullRequest,
) (bool, string) {
	if isInternalBatchPR(pr) {
		return false, "internal merge-queue batch PR"
	}
	if pr.Draft {
		return false, "PR is draft"
	}
	if holdLbl, hasHold := eff.HasHoldLabel(pr.LabelNames()); hasHold {
		return false, fmt.Sprintf("PR has hold label %q", holdLbl)
	}
	if eff.EffectiveEnrollmentMode() == "auto_ready" {
		return e.isAutoReadyPREligible(ctx, owner, repo, defaultBranch, eff, pr)
	}
	if !pr.HasLabel(eff.Labels.Queue) {
		return false, "queue label missing"
	}
	return true, ""
}

func (e *Engine) isAutoReadyPREligible(
	ctx context.Context,
	owner, repo, defaultBranch string,
	eff domain.EffectivePolicy,
	pr forge.PullRequest,
) (bool, string) {
	if isWIPTitle(pr.Title) {
		return false, "PR title indicates WIP/Draft"
	}
	if defaultBranch != "" && !strings.EqualFold(pr.BaseBranch, defaultBranch) && !pr.HasLabel(eff.Labels.Queue) {
		return false, fmt.Sprintf("PR targets non-default branch %q", pr.BaseBranch)
	}
	fullName := owner + "/" + repo
	if eff.Labels.Failed != "" && pr.HasLabel(eff.Labels.Failed) {
		lastSHA, ok := e.lastEjectedHeadSHA(ctx, fullName, pr.Number)
		if ok && lastSHA != "" && !strings.EqualFold(lastSHA, pr.HeadSHA) {
			if !eff.DryRun {
				e.removeLabelByName(ctx, owner, repo, pr.Number, eff.Labels.Failed)
			}
			return true, ""
		}
		return false, fmt.Sprintf("PR has %q label on current commit", eff.Labels.Failed)
	}
	if eff.DryRun {
		if lastSHA, ok := e.lastEjectedHeadSHA(ctx, fullName, pr.Number); ok && strings.EqualFold(lastSHA, pr.HeadSHA) {
			return false, "PR was already ejected on current commit"
		}
	}
	return true, ""
}

func (e *Engine) lastEjectedHeadSHA(ctx context.Context, fullName string, prNumber int) (string, bool) {
	events, _, err := e.store.ListEvents(ctx, store.EventFilter{
		RepoFullName: fullName,
		PRNumber:     prNumber,
		Kind:         string(domain.QueueEventEjected),
		Limit:        1,
	})
	if err != nil || len(events) == 0 {
		return "", false
	}
	return events[0].HeadSHA, true
}

func (e *Engine) allDepsMerged(ctx context.Context, owner, repo string, deps []int, openPRs map[int]forge.PullRequest) bool {
	for _, depNum := range deps {
		if _, isOpen := openPRs[depNum]; isOpen {
			return false
		}
		pr, err := e.forge.GetPull(ctx, owner, repo, depNum)
		if err != nil || !pr.Merged {
			return false
		}
	}
	return true
}
