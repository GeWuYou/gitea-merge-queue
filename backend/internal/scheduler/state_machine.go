package scheduler

import (
	"context"
	"fmt"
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
	ctx = withActionRunsCache(ctx)
	ctx = withBranchProtectionsCache(ctx)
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
		defer e.submitLivePRStatuses(ctx, fullName, repoInfo.DefaultBranch, eff)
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
	e.reconcileDependencies(ctx, owner, repo, eff, prByNum, itemByPR)

	if err := e.advanceActiveRepoWork(ctx, owner, repo, repoInfo, eff, prByNum); err != nil {
		return err
	}
	if eff.DryRun {
		return nil
	}
	e.maybePreemptForUrgent(ctx, owner, repo, eff)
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
	var runsCache repoActionRunsCache
	for _, pr := range openPRs {
		eligible, reason := e.isPREligible(ctx, owner, repo, defaultBranch, eff, pr)
		if !eligible {
			ineligibleReason[pr.Number] = reason
			continue
		}
		existing, alreadyTracked := itemByPR[pr.Number]
		if !alreadyTracked && eff.EffectiveEnrollmentMode() == "auto_ready" && eff.AutoReadySkipFailedCI {
			if !e.hasManualRetryBypass(fullName, pr.Number, pr.HeadSHA) {
				if failed, failReason := e.isHeadCIDefinitivelyFailed(ctx, owner, repo, pr, &runsCache); failed {
					e.logger.Debug("skipping auto-ready PR with failing head CI", "repo", fullName, "pr", pr.Number, "sha", shortSHA(pr.HeadSHA), "reason", failReason)
					ineligibleReason[pr.Number] = failReason
					continue
				}
			}
		}
		weight, prioLabel := eff.ResolvePriorityForPR(pr.LabelNames(), pr.Author)
		deps := ParseDependsOn(pr.Body, pr.Number)
		if alreadyTracked {
			e.refreshTrackedQueueItem(ctx, owner, repo, eff, existing, pr, weight, prioLabel, deps, itemByPR)
			continue
		}
		e.enqueueNewPullRequest(ctx, owner, repo, fullName, eff, pr, weight, prioLabel, deps, prByNum, itemByPR)
		e.clearManualRetryBypass(fullName, pr.Number)
	}
	return ineligibleReason
}

func (e *Engine) refreshTrackedQueueItem(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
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
	headChanged := false
	if !existing.State.IsActive() && existing.HeadSHA != pr.HeadSHA {
		existing.HeadSHA = pr.HeadSHA
		clearDryRunObservation(&existing)
		headChanged = true
		changed = true
	}
	if e.refreshItemLane(ctx, owner, repo, eff, &existing, headChanged) {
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
	eff domain.EffectivePolicy,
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
		Lane:           e.classifyPRLane(ctx, owner, repo, eff, pr.Number),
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
			} else if strings.EqualFold(fetched.State, "open") {
				prByNum[prNum] = fetched
				continue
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
		if e.shouldPauseQueuedAdmission(eff, fullName, reloaded) {
			break
		}
		batchRes, waitingBases := e.tryStartBatch(ctx, owner, repo, repoInfo, eff, reloaded, activeBatches, prByNum)
		if batchRes == batchAttemptBlocked {
			break
		}
		if batchRes == batchAttemptStarted {
			continue
		}
		reloaded = excludeBatchOwnedQueuedItems(reloaded, activeBatches)
		reloaded = excludeWaitingBases(reloaded, waitingBases)
		e.maybeScheduleFreezeWake(owner, repo, eff, reloaded)
		decision := e.selectNext(eff, reloaded)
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
		if e.shouldStopPromotionLoop(ctx, fullName, head.PRNumber) {
			break
		}
	}
	return nil
}

func (e *Engine) shouldStopPromotionLoop(ctx context.Context, fullName string, prNumber int) bool {
	after, err := e.store.GetOpenQueueItem(ctx, fullName, prNumber)
	if err != nil {
		return true
	}
	// Stop if the promoted head was immediately requeued without making progress;
	// otherwise allow other base branches (or domino merges on this branch) to advance.
	return after != nil && after.State == domain.StateQueued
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
		if ok, reason := e.isAutoReadyPREligible(ctx, owner, repo, defaultBranch, eff, pr); !ok {
			return false, reason
		}
	} else if !pr.HasLabel(eff.Labels.Queue) {
		return false, "queue label missing"
	}
	return e.checkPRApprovalGate(ctx, owner, repo, eff, pr)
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
