package scheduler

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/gitops"
	"github.com/GeWuYou/mergerail/internal/resolver"
	"github.com/GeWuYou/mergerail/internal/store"
)

const maxConflictChecks = 3

// reconcileRepoLocked synchronizes open labeled PRs with SQLite and advances the active head state machine.
// Caller must hold the per-repo mutex.
func (e *Engine) reconcileRepoLocked(ctx context.Context, owner, repo string) error {
	fullName := owner + "/" + repo
	gp := e.policy.Global()
	if !gp.IsRepoAllowed(fullName) {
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
	prByNum := make(map[int]forge.PullRequest, len(openPRs))
	for _, pr := range openPRs {
		prByNum[pr.Number] = pr
	}

	existingItems, err := e.store.ListOpenQueueItemsByRepo(ctx, fullName)
	if err != nil {
		return fmt.Errorf("list open queue items %s: %w", fullName, err)
	}
	itemByPR := make(map[int]domain.QueueItem, len(existingItems))
	for _, it := range existingItems {
		itemByPR[it.PRNumber] = it
	}

	// 1. Sync eligible PRs into the queue and refresh metadata for existing queued PRs.
	ineligibleReason := make(map[int]string)
	for _, pr := range openPRs {
		eligible, reason := e.isPREligible(ctx, owner, repo, repoInfo.DefaultBranch, eff, pr)
		if !eligible {
			ineligibleReason[pr.Number] = reason
			continue
		}
		weight, prioLabel := eff.ResolvePriority(pr.LabelNames())
		deps := ParseDependsOn(pr.Body, pr.Number)
		if existing, ok := itemByPR[pr.Number]; ok {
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
			if existing.PriorityWeight != weight || existing.PriorityLabel != prioLabel {
				// Preserve manual promote (weight < 0) unless explicitly overridden.
				if existing.PriorityWeight >= 0 {
					existing.PriorityWeight = weight
					existing.PriorityLabel = prioLabel
					changed = true
				}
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
			if changed {
				existing.UpdatedAt = e.now()
				_ = e.store.UpdateQueueItem(ctx, existing)
				itemByPR[pr.Number] = existing
			}
			continue
		}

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
			continue
		}
		itemByPR[pr.Number] = created
		_ = e.store.AppendEvent(ctx, domain.AuditEvent{
			RepoFullName: fullName,
			PRNumber:     pr.Number,
			Kind:         string(domain.QueueEventEnqueued),
			ToState:      string(initialState),
			HeadSHA:      pr.HeadSHA,
			Message:      fmt.Sprintf("Enqueued PR #%d (%s) with priority %d", pr.Number, pr.Title, weight),
		})
	}

	// 2. Clean up tracked items whose PR closed, merged externally, or became ineligible.
	for prNum, it := range itemByPR {
		// A pending merge must see authoritative PR readback before removing it,
		// including members whose temporary PR has already advanced the base.
		if it.State == domain.StateMerging {
			continue
		}
		_, stillOpen := prByNum[prNum]
		if !stillOpen {
			// Check whether PR was externally merged vs closed.
			fetched, err := e.forge.GetPull(ctx, owner, repo, prNum)
			if err != nil {
				e.logger.Warn("read missing pull request failed", "repo", fullName, "pr", prNum, "error", err)
				continue
			}
			if fetched.Merged {
				e.transition(ctx, &it, domain.StateMerged, domain.QueueEventMergedExternally, "PR was merged outside the merge queue")
			} else {
				e.removeItem(ctx, it, "PR closed")
			}
			delete(itemByPR, prNum)
			continue
		}
		if reason, ineligible := ineligibleReason[prNum]; ineligible {
			e.removeItem(ctx, it, reason)
			delete(itemByPR, prNum)
			continue
		}
	}

	// 3. Re-evaluate WAITING_DEP -> QUEUED transitions.
	for prNum, it := range itemByPR {
		if it.State != domain.StateWaitingDep {
			continue
		}
		if e.allDepsMerged(ctx, owner, repo, it.DependsOn, prByNum) {
			e.transition(ctx, &it, domain.StateQueued, domain.QueueEventDependenciesSatisfied, "All Depends-On pull requests merged")
			itemByPR[prNum] = it
		}
	}

	// 4. Advance any existing active speculative batch first, then any serial active head PR.
	reloaded, err := e.store.ListOpenQueueItemsByRepo(ctx, fullName)
	if err != nil {
		return err
	}
	reloadedByPR := make(map[int]domain.QueueItem, len(reloaded))
	for _, it := range reloaded {
		reloadedByPR[it.PRNumber] = it
	}
	e.advanceActiveBatches(ctx, owner, repo, repoInfo, eff, prByNum, reloadedByPR)

	reloaded, err = e.store.ListOpenQueueItemsByRepo(ctx, fullName)
	if err != nil {
		return err
	}
	for i := range reloaded {
		if !reloaded[i].State.IsActive() || reloaded[i].BatchID > 0 {
			continue
		}
		if eff.DryRun && reloaded[i].MergeAttemptMethod == "" {
			e.transition(ctx, &reloaded[i], domain.StateQueued, domain.QueueEventDryRunRequeued, "Released the serial slot for dry-run observation")
			continue
		}
		e.advanceActiveHead(ctx, owner, repo, repoInfo, eff, reloaded[i])
	}
	if eff.DryRun {
		e.observeDryRun(ctx, owner, repo, eff, reloaded, prByNum)
		return nil
	}

	// 5. Promote eligible queued PRs via speculative batching (when enabled & compatible)
	// or bounded serial domino loop.
	const maxDominoIterations = 16
	for range maxDominoIterations {
		reloaded, err = e.store.ListOpenQueueItemsByRepo(ctx, fullName)
		if err != nil {
			return err
		}
		activeBatches, err := e.store.ListActiveBatchesByRepo(ctx, fullName)
		if err != nil {
			return err
		}
		if e.tryStartBatch(ctx, owner, repo, repoInfo, eff, reloaded, activeBatches) {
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
			return e.transition(ctx, &head, domain.StateCheckingHead, domain.QueueEventPromotedToHead, "Promoted to active queue head")
		}) {
			break
		}
		e.advanceActiveHead(ctx, owner, repo, repoInfo, eff, head)
		// Stop looping if the newly promoted head is still active (e.g., waiting for CI).
		after, err := e.store.GetOpenQueueItem(ctx, fullName, head.PRNumber)
		if err != nil || (after != nil && after.State.IsActive()) {
			break
		}
	}

	// 6. Optionally cancel preempted CI runs on waiting queued PRs and active batch members
	// while an active serial head or speculative batch holds the branch.
	if eff.CancelQueuedPRCI && !eff.DryRun {
		if latest, lErr := e.store.ListOpenQueueItemsByRepo(ctx, fullName); lErr == nil {
			activeByBranch := make(map[string]map[string]bool)
			queuedByBranch := make(map[string][]domain.QueueItem)
			activeBatchIDs := make(map[int64]bool)
			if activeBatches, bErr := e.store.ListActiveBatchesByRepo(ctx, fullName); bErr == nil {
				for _, b := range activeBatches {
					activeBatchIDs[b.ID] = true
					if activeByBranch[b.BaseBranch] == nil {
						activeByBranch[b.BaseBranch] = make(map[string]bool)
					}
					if b.BatchHeadSHA != "" {
						activeByBranch[b.BaseBranch][strings.ToLower(b.BatchHeadSHA)] = true
					}
				}
			}
			for _, it := range latest {
				if it.State.IsActive() && it.BatchID == 0 {
					if activeByBranch[it.BaseBranch] == nil {
						activeByBranch[it.BaseBranch] = make(map[string]bool)
					}
					if it.HeadSHA != "" {
						activeByBranch[it.BaseBranch][strings.ToLower(it.HeadSHA)] = true
					}
				} else if it.State == domain.StateQueued || it.State == domain.StateWaitingDep || (it.State.IsActive() && it.BatchID > 0 && activeBatchIDs[it.BatchID]) {
					queuedByBranch[it.BaseBranch] = append(queuedByBranch[it.BaseBranch], it)
				}
			}
			for branch, activeSHAs := range activeByBranch {
				if queued := queuedByBranch[branch]; len(queued) > 0 {
					e.cancelQueuedPRCI(ctx, owner, repo, branch, activeSHAs, queued)
				}
			}
		}
	}
	return nil
}

func (e *Engine) advanceActiveHead(
	ctx context.Context,
	owner, repo string,
	repoInfo forge.Repository,
	eff domain.EffectivePolicy,
	item domain.QueueItem,
) {
	if !eff.Enabled || eff.Paused {
		return
	}
	pr, err := e.forge.GetPull(ctx, owner, repo, item.PRNumber)
	if err != nil {
		e.logger.Warn("fetch active head PR failed", "repo", item.RepoFullName, "pr", item.PRNumber, "error", err)
		return
	}
	if pr.Merged {
		if item.State == domain.StateMerging && item.MergeAttemptMethod != "" {
			if item.MergeAttemptMethod == verifiedMergeMethod &&
				(!strings.EqualFold(pr.MergeCommitSHA, item.HeadSHA) || pr.BaseBranch != item.BaseBranch) {
				e.recordUnconfirmedMerge(ctx, &item, "Merged PR does not match the verified head and target")
				return
			}
			if pr.MergeCommitSHA == "" {
				e.recordUnconfirmedMerge(ctx, &item, "Merged PR is missing its resulting commit SHA")
				return
			}
			e.finishSerialMerge(ctx, owner, repo, eff, item, pr.MergeCommitSHA, domain.QueueEventMergeReconciled)
			return
		}
		e.transition(ctx, &item, domain.StateMerged, domain.QueueEventMergedExternally, "PR was merged outside the merge queue")
		return
	}
	if pr.State != "open" {
		if item.MergeAttemptMethod == "" {
			e.removeItem(ctx, item, "PR no longer open while active")
		} else {
			e.recordUnconfirmedMerge(ctx, &item, "PR closed while the previous merge write remains unconfirmed")
		}
		return
	}
	if eligible, reason := e.isPREligible(ctx, owner, repo, repoInfo.DefaultBranch, eff, pr); !eligible {
		if item.MergeAttemptMethod == "" {
			e.removeItem(ctx, item, "PR no longer eligible while active: "+reason)
		}
		return
	}

	if item.BaseBranch != pr.BaseBranch {
		if item.State == domain.StateMerging && item.MergeAttemptMethod != "" {
			e.recordUnconfirmedMerge(ctx, &item, "PR target moved while merge outcome was pending")
			return
		}
		item.BaseBranch = pr.BaseBranch
		e.transition(ctx, &item, domain.StateQueued, domain.QueueEventBaseRetargeted, "PR target changed; returning to the queue")
		e.NotifyRepo(owner, repo)
		return
	}

	baseBranch, err := e.forge.GetBranch(ctx, owner, repo, pr.BaseBranch)
	if err != nil {
		e.logger.Warn("fetch base branch failed", "repo", item.RepoFullName, "branch", pr.BaseBranch, "error", err)
		return
	}

	switch item.State {
	case domain.StateCheckingHead:
		if !eff.DryRun && e.usesVerifiedFastForward(eff) {
			e.handleVerifiedHead(ctx, owner, repo, repoInfo, eff, item, pr, baseBranch)
			return
		}
		e.stepCheckingHead(ctx, owner, repo, repoInfo, eff, item, pr, baseBranch)
	case domain.StateUpdating:
		if !eff.DryRun && e.usesVerifiedFastForward(eff) {
			e.handleVerifiedHead(ctx, owner, repo, repoInfo, eff, item, pr, baseBranch)
			return
		}
		e.stepUpdating(ctx, owner, repo, eff, item, pr, baseBranch)
	case domain.StateAutoResolve:
		e.stepAutoResolve(ctx, owner, repo, eff, item, pr, baseBranch)
	case domain.StateWaitingCI:
		e.stepWaitingCI(ctx, owner, repo, repoInfo, eff, item, pr, baseBranch)
	case domain.StateMerging:
		e.stepMerging(ctx, owner, repo, repoInfo, eff, item, pr, baseBranch)
	}
}

func (e *Engine) stepCheckingHead(
	ctx context.Context,
	owner, repo string,
	repoInfo forge.Repository,
	eff domain.EffectivePolicy,
	item domain.QueueItem,
	pr forge.PullRequest,
	baseBranch forge.Branch,
) {
	item.HeadSHA = pr.HeadSHA
	item.BaseSHA = baseBranch.CommitID

	// Up-to-date check: if PR's merge_base already equals current base head SHA, skip /update!
	if pr.MergeBase != "" && strings.EqualFold(pr.MergeBase, baseBranch.CommitID) {
		if !pr.Mergeable {
			item.ConflictCheckCount++
			item.UpdatedAt = e.now()
			_ = e.store.UpdateQueueItem(ctx, item)
			if item.ConflictCheckCount < maxConflictChecks {
				e.scheduleDelayedWake(owner, repo, 5*time.Second)
				return
			}
			e.handleConflict(ctx, owner, repo, eff, item, pr, baseBranch, "PR is marked unmergeable by Gitea")
			return
		}
		item.ConflictCheckCount = 0
		item.CIStartedAt = e.now()
		if !eff.DryRun {
			switch e.retriggerPreemptedCI(ctx, owner, repo, item.PRNumber, pr.HeadSHA) {
			case preemptedStopping:
				item.UpdatedAt = e.now()
				_ = e.store.UpdateQueueItem(ctx, item)
				e.scheduleDelayedWake(owner, repo, 5*time.Second)
				return
			case preemptedRetriggered:
				e.transition(ctx, &item, domain.StateWaitingCI, domain.QueueEventUpToDateCIRetriggered, "PR is already up to date with "+pr.BaseBranch+"; retriggered previously preempted CI")
				e.scheduleDelayedWake(owner, repo, 5*time.Second)
				return
			}
		}
		e.transition(ctx, &item, domain.StateWaitingCI, domain.QueueEventUpToDate, "PR is already up to date with "+pr.BaseBranch+"; evaluating CI")
		e.stepWaitingCI(ctx, owner, repo, repoInfo, eff, item, pr, baseBranch)
		return
	}

	// Branch is behind base -> move to UPDATING.
	item.ConflictCheckCount = 0
	e.transition(ctx, &item, domain.StateUpdating, domain.QueueEventBehindBase, fmt.Sprintf("PR is behind %s (%s); updating branch", pr.BaseBranch, shortSHA(baseBranch.CommitID)))
	e.stepUpdating(ctx, owner, repo, eff, item, pr, baseBranch)
}

func (e *Engine) stepUpdating(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
	item domain.QueueItem,
	pr forge.PullRequest,
	baseBranch forge.Branch,
) {
	if eff.DryRun {
		return
	}

	err := e.forge.UpdatePullBranch(ctx, owner, repo, item.PRNumber, eff.UpdateStyle)
	if err != nil {
		if errors.Is(err, domain.ErrMergeConflict) {
			e.handleConflict(ctx, owner, repo, eff, item, pr, baseBranch, err.Error())
			return
		}
		e.eject(ctx, owner, repo, eff, item, domain.EjectUpdateFailed, fmt.Sprintf("Failed to update branch with `%s`: %v", pr.BaseBranch, err), "")
		return
	}

	// Re-fetch PR head SHA produced by our bot update so it is not treated as an author push.
	updatedPR, fetchErr := e.forge.GetPull(ctx, owner, repo, item.PRNumber)
	if fetchErr == nil && updatedPR.HeadSHA != "" {
		item.HeadSHA = updatedPR.HeadSHA
		item.BotUpdatedSHA = updatedPR.HeadSHA
	}
	item.BaseSHA = baseBranch.CommitID
	item.BranchUpdateCount++
	item.CIStartedAt = e.now()
	e.transition(ctx, &item, domain.StateWaitingCI, domain.QueueEventBranchUpdated, fmt.Sprintf("Updated PR branch with %s (%s); waiting for CI", pr.BaseBranch, shortSHA(baseBranch.CommitID)))
}

func (e *Engine) handleConflict(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
	item domain.QueueItem,
	pr forge.PullRequest,
	baseBranch forge.Branch,
	reason string,
) {
	req := resolver.Request{
		RepoFullName: item.RepoFullName,
		PRNumber:     item.PRNumber,
		BaseBranch:   pr.BaseBranch,
		HeadBranch:   pr.HeadBranch,
		BaseSHA:      baseBranch.CommitID,
		HeadSHA:      pr.HeadSHA,
	}
	if e.resolver != nil {
		if ok, _ := e.resolver.CanResolve(ctx, req); ok {
			e.transition(ctx, &item, domain.StateAutoResolve, domain.QueueEventConflictAutoResolve, "Attempting automated conflict resolution via "+e.resolver.Name())
			e.stepAutoResolve(ctx, owner, repo, eff, item, pr, baseBranch)
			return
		}
	}
	e.eject(ctx, owner, repo, eff, item, domain.EjectConflict,
		fmt.Sprintf("Merge conflict against `%s`: %s. Please resolve conflicts locally (`git merge origin/%s`).", pr.BaseBranch, reason, pr.BaseBranch),
		"")
}

func (e *Engine) stepAutoResolve(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
	item domain.QueueItem,
	pr forge.PullRequest,
	baseBranch forge.Branch,
) {
	if e.resolver == nil {
		e.eject(ctx, owner, repo, eff, item, domain.EjectConflict, "Conflict resolver unavailable", "")
		return
	}
	res, err := e.resolver.Resolve(ctx, resolver.Request{
		RepoFullName: item.RepoFullName,
		PRNumber:     item.PRNumber,
		BaseBranch:   pr.BaseBranch,
		HeadBranch:   pr.HeadBranch,
		BaseSHA:      baseBranch.CommitID,
		HeadSHA:      pr.HeadSHA,
	})
	if err != nil || !res.Resolved {
		e.eject(ctx, owner, repo, eff, item, domain.EjectConflict, fmt.Sprintf("Automated conflict resolution could not resolve conflict: %s", res.Summary), "")
		return
	}
	if res.NewHead != "" {
		item.HeadSHA = res.NewHead
		item.BotUpdatedSHA = res.NewHead
	}
	item.BaseSHA = baseBranch.CommitID
	item.CIStartedAt = e.now()
	e.transition(ctx, &item, domain.StateWaitingCI, domain.QueueEventConflictResolved, "Automated conflict resolution pushed "+shortSHA(item.HeadSHA)+"; waiting for CI")
}

func (e *Engine) stepWaitingCI(
	ctx context.Context,
	owner, repo string,
	repoInfo forge.Repository,
	eff domain.EffectivePolicy,
	item domain.QueueItem,
	pr forge.PullRequest,
	baseBranch forge.Branch,
) {
	now := e.now()
	if !eff.DryRun && e.usesVerifiedFastForward(eff) {
		if !strings.EqualFold(pr.HeadSHA, item.HeadSHA) {
			e.handleVerifiedPush(ctx, owner, repo, eff, item, pr, domain.StateCheckingHead)
			return
		}
		if !strings.EqualFold(baseBranch.CommitID, item.BaseSHA) {
			e.transition(ctx, &item, domain.StateCheckingHead, domain.QueueEventVerifiedCandidateDrifted, "Base changed; verifying the new candidate")
			e.NotifyRepo(owner, repo)
			return
		}
	}

	// Detect external push to PR head while waiting for CI.
	if pr.HeadSHA != item.HeadSHA && !strings.EqualFold(pr.HeadSHA, item.BotUpdatedSHA) {
		switch eff.OnActivePush {
		case "eject":
			e.eject(ctx, owner, repo, eff, item, domain.EjectActivePush, fmt.Sprintf("New commit `%s` pushed while PR was active in merge queue.", shortSHA(pr.HeadSHA)), "")
			return
		case "requeue_tail":
			item.HeadSHA = pr.HeadSHA
			item.EnqueuedAt = now
			e.transition(ctx, &item, domain.StateQueued, domain.QueueEventAuthorPushRequeued, "Author pushed new commit "+shortSHA(pr.HeadSHA)+"; moved to queue tail")
			return
		default: // "reverify"
			item.AuthorPushCount++
			item.HeadSHA = pr.HeadSHA
			if item.AuthorPushCount > eff.MaxActivePushRetries {
				item.EnqueuedAt = now
				e.transition(ctx, &item, domain.StateQueued, domain.QueueEventAuthorPushLimitRequeued,
					fmt.Sprintf("Author pushed %d times while active (limit %d); moved to queue tail", item.AuthorPushCount, eff.MaxActivePushRetries))
				return
			}
			item.CIStartedAt = now
			item.StateEnteredAt = now
			item.UpdatedAt = now
			_ = e.store.UpdateQueueItem(ctx, item)
			_ = e.store.AppendEvent(ctx, domain.AuditEvent{
				RepoFullName: item.RepoFullName,
				PRNumber:     item.PRNumber,
				Kind:         string(domain.QueueEventAuthorPushReverify),
				FromState:    string(domain.StateWaitingCI),
				ToState:      string(domain.StateWaitingCI),
				HeadSHA:      pr.HeadSHA,
				Message:      fmt.Sprintf("Detected new commit %s (%d/%d); resetting CI wait", shortSHA(pr.HeadSHA), item.AuthorPushCount, eff.MaxActivePushRetries),
			})
		}
	}

	// Detect external advance on base branch while waiting for CI (only if not dry-run).
	if !eff.DryRun && item.BaseSHA != "" && !strings.EqualFold(baseBranch.CommitID, item.BaseSHA) {
		e.transition(ctx, &item, domain.StateUpdating, domain.QueueEventBaseDrifted,
			fmt.Sprintf("Base branch %s advanced externally to %s; re-syncing PR", pr.BaseBranch, shortSHA(baseBranch.CommitID)))
		e.stepUpdating(ctx, owner, repo, eff, item, pr, baseBranch)
		return
	}

	// Keep the original CI deadline across pre-merge rechecks.
	observedAt := item.StateEnteredAt
	if e.usesVerifiedFastForward(eff) && !item.CIStartedAt.IsZero() {
		observedAt = item.CIStartedAt
	}
	if now.Sub(observedAt) >= time.Duration(eff.CITimeoutMin)*time.Minute {
		e.eject(ctx, owner, repo, eff, item, domain.EjectCITimeout,
			fmt.Sprintf("CI checks timed out after %d minutes for commit `%s`.", eff.CITimeoutMin, shortSHA(item.HeadSHA)),
			item.LastCIURL)
		return
	}

	var eval CheckEvaluation
	var err error
	if e.usesVerifiedFastForward(eff) && !eff.DryRun {
		eval, err = evaluateVerifiedChecks(ctx, e.forge, owner, repo, pr.BaseBranch, item.HeadSHA, pr.Number, observedAt, eff, now)
	} else {
		eval, err = EvaluateChecks(ctx, e.forge, owner, repo, pr.BaseBranch, item.HeadSHA, item.StateEnteredAt, eff, now)
	}
	if err != nil {
		item.CIObservation = observeChecks(item.CIObservation, CheckEvaluation{}, item.HeadSHA, item.BaseSHA, item.StateEnteredAt, now)
		_ = e.store.UpdateQueueItem(ctx, item)
		e.logger.Warn("evaluate checks failed", "repo", item.RepoFullName, "pr", item.PRNumber, "error", err)
		return
	}
	item.CIObservation = observeChecks(item.CIObservation, eval, item.HeadSHA, item.BaseSHA, item.StateEnteredAt, now)
	item.LastCISummary = eval.Summary
	if eval.URL != "" {
		item.LastCIURL = eval.URL
	}
	item.UpdatedAt = now
	_ = e.store.UpdateQueueItem(ctx, item)

	switch eval.Outcome {
	case ChecksPending:
		return
	case ChecksFailed:
		if e.inRetriggerGrace(item.RepoFullName, item.HeadSHA, now) && strings.Contains(strings.ToLower(eval.Summary), "cancelled") {
			e.scheduleDelayedWake(owner, repo, 5*time.Second)
			return
		}
		e.eject(ctx, owner, repo, eff, item, domain.EjectCIFailed, eval.Summary, eval.URL)
		return
	case ChecksMissing:
		e.eject(ctx, owner, repo, eff, item, domain.EjectCIMissing, eval.Summary, eval.URL)
		return
	case ChecksPassed:
		item.LastError = ""
		if !e.transition(ctx, &item, domain.StateMerging, domain.QueueEventCIPassed, eval.Summary) {
			return
		}
		e.stepMerging(ctx, owner, repo, repoInfo, eff, item, pr, baseBranch)
	}
}

func (e *Engine) stepMerging(
	ctx context.Context,
	owner, repo string,
	repoInfo forge.Repository,
	eff domain.EffectivePolicy,
	item domain.QueueItem,
	pr forge.PullRequest,
	baseBranch forge.Branch,
) {
	// A pending write can take effect even after its response timed out.
	// Never retry against a target that has already moved.
	if item.MergeAttemptMethod != "" && !strings.EqualFold(baseBranch.CommitID, item.BaseSHA) {
		e.recordUnconfirmedMerge(ctx, &item, "Base moved after the merge intent; waiting for PR readback")
		return
	}
	if !eff.DryRun && e.usesVerifiedFastForward(eff) &&
		!strings.EqualFold(pr.HeadSHA, item.HeadSHA) && item.MergeAttemptMethod == "" {
		e.handleVerifiedPush(ctx, owner, repo, eff, item, pr, domain.StateCheckingHead)
		return
	}
	if !eff.DryRun && e.usesVerifiedFastForward(eff) &&
		(!strings.EqualFold(baseBranch.CommitID, item.BaseSHA) || !strings.EqualFold(pr.HeadSHA, item.HeadSHA)) {
		if item.MergeAttemptMethod != "" {
			e.recordUnconfirmedMerge(ctx, &item, "PR head or base changed while the previous write is unconfirmed")
			return
		}
		e.transition(ctx, &item, domain.StateCheckingHead, domain.QueueEventVerifiedCandidateDrifted, "Base or PR head changed before merge")
		e.NotifyRepo(owner, repo)
		return
	}

	// Final pre-merge double check for base drift or head drift.
	if !eff.DryRun && item.BaseSHA != "" && !strings.EqualFold(baseBranch.CommitID, item.BaseSHA) {
		e.transition(ctx, &item, domain.StateUpdating, domain.QueueEventBaseDriftedBeforeMerge,
			fmt.Sprintf("Base branch %s advanced before merge; re-syncing", pr.BaseBranch))
		e.stepUpdating(ctx, owner, repo, eff, item, pr, baseBranch)
		return
	}
	if !strings.EqualFold(pr.HeadSHA, item.HeadSHA) {
		if item.MergeAttemptMethod != "" {
			e.recordUnconfirmedMerge(ctx, &item, "PR head changed while the previous merge write remains unconfirmed")
			return
		}
		item.HeadSHA = pr.HeadSHA
		item.CIStartedAt = e.now()
		e.transition(ctx, &item, domain.StateWaitingCI, domain.QueueEventHeadDriftedBeforeMerge,
			"PR head SHA changed before merge; returning to CI verification")
		return
	}

	mergeMethod := eff.MergeMethod
	if mergeMethod == "" || mergeMethod == "auto" {
		mergeMethod = repoInfo.DefaultMergeStyle
		if mergeMethod == "" {
			mergeMethod = "merge"
		}
	}
	if item.MergeAttemptMethod != "" && item.MergeAttemptMethod != mergeMethod {
		e.recordUnconfirmedMerge(ctx, &item, "Merge policy changed while the previous write is unconfirmed")
		return
	}
	deleteBranch := repoInfo.DefaultDeleteBranch
	switch eff.DeleteBranchAfterMerge {
	case "true":
		deleteBranch = true
	case "false":
		deleteBranch = false
	}

	if eff.DryRun {
		if item.MergeAttemptMethod != "" {
			e.recordUnconfirmedMerge(ctx, &item, "Dry-run enabled while the previous merge write is unconfirmed")
		}
		return
	}

	if e.usesVerifiedFastForward(eff) {
		if !repoInfo.AllowFastForwardOnlyMerge || e.gitBuilder == nil {
			if item.MergeAttemptMethod == "" {
				e.eject(ctx, owner, repo, eff, item, domain.EjectMergeRejected, "Verified fast-forward capability is unavailable", "")
			}
			return
		}
		firstParent, err := e.gitBuilder.HasFirstParent(ctx, owner, repo, pr.BaseBranch, item.BaseSHA,
			gitops.BatchPRInput{PRNumber: pr.Number, HeadSHA: item.HeadSHA})
		if err != nil {
			e.logger.Warn("recheck fast-forward history failed", "repo", item.RepoFullName, "pr", item.PRNumber, "error", err)
			e.waitForSerialCheck(ctx, item)
			return
		}
		if !firstParent {
			if item.MergeAttemptMethod != "" {
				e.recordUnconfirmedMerge(ctx, &item, "Fast-forward ancestry could not be confirmed for the previous merge write")
				return
			}
			e.transition(ctx, &item, domain.StateCheckingHead, domain.QueueEventVerifiedCandidateRequiresBuild, "PR does not descend from the base on its first-parent chain")
			e.NotifyRepo(owner, repo)
			return
		}
		eval, err := evaluateVerifiedChecks(ctx, e.forge, owner, repo, pr.BaseBranch, item.HeadSHA, pr.Number, item.CIStartedAt, eff, e.now())
		if err != nil {
			e.logger.Warn("recheck required Actions jobs failed", "repo", item.RepoFullName, "pr", item.PRNumber, "error", err)
			e.waitForSerialCheck(ctx, item)
			return
		}
		if eval.Outcome != ChecksPassed {
			e.waitForSerialCheck(ctx, item)
			return
		}
	}

	hadPendingAttempt := item.MergeAttemptMethod != ""
	if e.usesVerifiedFastForward(eff) && !e.confirmSerialCandidate(ctx, owner, repo, repoInfo, eff, &item) {
		return
	}
	if !hadPendingAttempt {
		item.MergeAttemptMethod = mergeMethod
		item.LastError = "Merge write pending PR readback"
		item.UpdatedAt = e.now()
		if err := e.store.UpdateQueueItem(ctx, item); err != nil {
			e.logger.Warn("persist serial merge attempt failed", "repo", item.RepoFullName, "pr", item.PRNumber, "error", err)
			return
		}
	}
	mergeSHA, err := e.forge.MergePull(ctx, owner, repo, item.PRNumber, forge.MergeOptions{
		Method:                 mergeMethod,
		HeadCommitID:           item.HeadSHA,
		DeleteBranchAfterMerge: deleteBranch,
	})
	if err != nil {
		if errors.Is(err, domain.ErrMergeOutcomeUnknown) || hadPendingAttempt {
			e.recordUnconfirmedMerge(ctx, &item, err.Error())
			return
		}
		item.MergeAttemptMethod = ""
		item.LastError = ""
		if e.usesVerifiedFastForward(eff) &&
			(errors.Is(err, domain.ErrHeadDrift) || errors.Is(err, domain.ErrMergeConflict)) {
			e.transition(ctx, &item, domain.StateCheckingHead, domain.QueueEventVerifiedCandidateDrifted, "Gitea rejected fast-forward against the previous candidate")
			e.scheduleDelayedWake(owner, repo, 5*time.Second)
			return
		}
		if errors.Is(err, domain.ErrHeadDrift) {
			freshPR, fErr := e.forge.GetPull(ctx, owner, repo, item.PRNumber)
			if fErr == nil && freshPR.HeadSHA != "" {
				item.HeadSHA = freshPR.HeadSHA
			}
			item.CIStartedAt = e.now()
			e.transition(ctx, &item, domain.StateWaitingCI, domain.QueueEventMergeHeadDrift, "Optimistic head_commit_id check rejected stale merge; re-verifying new commit")
			return
		}
		if errors.Is(err, domain.ErrMergeConflict) {
			e.handleConflict(ctx, owner, repo, eff, item, pr, baseBranch, err.Error())
			return
		}
		e.eject(ctx, owner, repo, eff, item, domain.EjectMergeRejected, fmt.Sprintf("Merge rejected by Gitea: %v", err), item.LastCIURL)
		return
	}

	if e.usesVerifiedFastForward(eff) && !strings.EqualFold(mergeSHA, item.HeadSHA) {
		e.recordUnconfirmedMerge(ctx, &item, "Fast-forward did not confirm the verified SHA")
		return
	}
	e.finishSerialMerge(ctx, owner, repo, eff, item, mergeSHA, domain.QueueEventMerged)
}

// confirmSerialCandidate narrows the interval between CI lookup and merge.
// Gitea also verifies head_commit_id atomically with its merge operation.
func (e *Engine) waitForSerialCheck(ctx context.Context, item domain.QueueItem) {
	if item.MergeAttemptMethod != "" {
		return
	}
	e.transition(ctx, &item, domain.StateWaitingCI, domain.QueueEventVerifiedChecksChanged, "Waiting for current verification evidence")
}

func (e *Engine) confirmSerialCandidate(ctx context.Context, owner, repo string, repoInfo forge.Repository, eff domain.EffectivePolicy, item *domain.QueueItem) bool {
	pr, err := e.forge.GetPull(ctx, owner, repo, item.PRNumber)
	if err != nil {
		e.logger.Warn("read original PR before verified merge failed", "repo", item.RepoFullName, "pr", item.PRNumber, "error", err)
		e.waitForSerialCheck(ctx, *item)
		return false
	}
	if pr.State != "open" || pr.Merged {
		e.NotifyRepo(owner, repo)
		return false
	}
	eligible, reason := e.isPREligible(ctx, owner, repo, repoInfo.DefaultBranch, eff, pr)
	if !eligible {
		if item.MergeAttemptMethod == "" {
			e.removeItem(ctx, *item, reason)
		}
		return false
	}
	dependencies := ParseDependsOn(pr.Body, pr.Number)
	if !e.allDepsMerged(ctx, owner, repo, dependencies, nil) {
		if item.MergeAttemptMethod == "" {
			item.DependsOn = dependencies
			e.transition(ctx, item, domain.StateWaitingDep, domain.QueueEventDependenciesChanged, "PR dependencies changed during verification")
		}
		return false
	}
	base, err := e.forge.GetBranch(ctx, owner, repo, item.BaseBranch)
	if err != nil {
		e.logger.Warn("read target before verified merge failed", "repo", item.RepoFullName, "pr", item.PRNumber, "error", err)
		e.waitForSerialCheck(ctx, *item)
		return false
	}
	if pr.BaseBranch == item.BaseBranch && strings.EqualFold(pr.HeadSHA, item.HeadSHA) &&
		strings.EqualFold(base.CommitID, item.BaseSHA) {
		return true
	}
	if item.MergeAttemptMethod == "" {
		if !strings.EqualFold(pr.HeadSHA, item.HeadSHA) {
			e.handleVerifiedPush(ctx, owner, repo, eff, *item, pr, domain.StateCheckingHead)
			return false
		}
		e.transition(ctx, item, domain.StateCheckingHead, domain.QueueEventVerifiedCandidateDrifted, "Base or PR head moved during the final CI check")
		e.NotifyRepo(owner, repo)
	}
	return false
}

func (e *Engine) recordUnconfirmedMerge(ctx context.Context, item *domain.QueueItem, reason string) {
	if item.LastError == reason {
		return
	}
	item.LastError = reason
	item.UpdatedAt = e.now()
	if err := e.store.UpdateQueueItem(ctx, *item); err != nil {
		e.logger.Warn("record unconfirmed merge failed", "repo", item.RepoFullName, "pr", item.PRNumber, "error", err)
	}
}

func (e *Engine) finishSerialMerge(ctx context.Context, owner, repo string, eff domain.EffectivePolicy, item domain.QueueItem, mergeSHA string, kind domain.QueueEventKind) {
	item.MergedByQueue = true
	item.MergeAttemptMethod = ""
	item.LastError = ""
	if !e.transition(ctx, &item, domain.StateMerged, kind, fmt.Sprintf("Merged PR #%d (merge_sha=%s)", item.PRNumber, shortSHA(mergeSHA))) {
		return
	}
	remaining, err := e.store.ListOpenQueueItemsByRepo(ctx, item.RepoFullName)
	if err == nil && len(remaining) > 0 {
		if !eff.DryRun && !e.usesVerifiedFastForward(eff) && eff.CancelSupersededMainCI && mergeSHA != "" {
			bgCtx, cancel := context.WithTimeout(e.baseCtx, 45*time.Second)
			go func() {
				defer cancel()
				e.cancelSupersededMainCI(bgCtx, owner, repo, item.BaseBranch, mergeSHA, item.PRNumber, eff.SupersededMainWorkflow)
			}()
		}
		e.NotifyRepo(owner, repo)
	}
}

func (e *Engine) eject(ctx context.Context, owner, repo string, eff domain.EffectivePolicy, item domain.QueueItem, category domain.EjectCategory, reason, ciURL string) bool {
	item.LastError = reason
	if category == "" {
		category = domain.ClassifyEjectReason(reason)
	}
	item.EjectCategory = category
	if !eff.DryRun {
		e.updateLabelsOnEject(ctx, owner, repo, eff, item.PRNumber)
		comment := fmt.Sprintf("🚫 **Merge Queue Ejected** (`#%d` @ `%s`)\n\n- **Reason**: %s", item.PRNumber, shortSHA(item.HeadSHA), reason)
		if publicCIURL := e.publicForgeURL(ciURL); publicCIURL != "" {
			comment += fmt.Sprintf("\n- **Checks**: %s", publicCIURL)
		}
		if eff.EffectiveEnrollmentMode() == "auto_ready" {
			comment += fmt.Sprintf("\n\nPush a new commit (or remove the `%s` label) to automatically rejoin the queue.", eff.Labels.Failed)
		} else {
			comment += fmt.Sprintf("\n\nFix the issue and re-add the `%s` label to rejoin the queue.", eff.Labels.Queue)
		}
		if err := e.forge.CreateIssueComment(ctx, owner, repo, item.PRNumber, comment); err != nil {
			e.logger.Warn("post eject comment failed", "repo", item.RepoFullName, "pr", item.PRNumber, "error", err)
		}
	}
	if !e.transition(ctx, &item, domain.StateEjected, domain.QueueEventEjected, reason) {
		return false
	}
	e.notify(
		domain.NotifyEventPREjected,
		fmt.Sprintf("PR #%d ejected from %s (%s)", item.PRNumber, item.RepoFullName, item.EjectCategory),
		map[string]any{
			"repo":      item.RepoFullName,
			"pr_number": item.PRNumber,
			"category":  string(item.EjectCategory),
			"reason":    reason,
			"head_sha":  item.HeadSHA,
		},
	)
	// Immediately advance next PR in this repo and notify sibling repos in the same pool.
	e.NotifyRepo(owner, repo)
	e.NotifyAllActive()
	return true
}

func (e *Engine) updateLabelsOnEject(ctx context.Context, owner, repo string, eff domain.EffectivePolicy, prNumber int) {
	labels, err := e.forge.ListLabels(ctx, owner, repo)
	if err != nil {
		return
	}
	var queueID, failedID int64
	for _, l := range labels {
		if strings.EqualFold(l.Name, eff.Labels.Queue) {
			queueID = l.ID
		}
		if strings.EqualFold(l.Name, eff.Labels.Failed) {
			failedID = l.ID
		}
	}
	if queueID > 0 {
		_ = e.forge.RemoveIssueLabel(ctx, owner, repo, prNumber, queueID)
	}
	if eff.Labels.Failed != "" {
		if failedID == 0 {
			created, cErr := e.forge.CreateLabel(ctx, owner, repo, eff.Labels.Failed, "#d93f0b", "Ejected from merge queue")
			if cErr == nil {
				failedID = created.ID
			}
		}
		if failedID > 0 {
			_ = e.forge.AddIssueLabels(ctx, owner, repo, prNumber, []int64{failedID})
		}
	}
}

func (e *Engine) removeLabelByName(ctx context.Context, owner, repo string, prNumber int, name string) {
	if strings.TrimSpace(name) == "" {
		return
	}
	labels, err := e.forge.ListLabels(ctx, owner, repo)
	if err != nil {
		return
	}
	for _, l := range labels {
		if strings.EqualFold(l.Name, name) && l.ID > 0 {
			_ = e.forge.RemoveIssueLabel(ctx, owner, repo, prNumber, l.ID)
			return
		}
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
		if isWIPTitle(pr.Title) {
			return false, "PR title indicates WIP/Draft"
		}
		if defaultBranch != "" && !strings.EqualFold(pr.BaseBranch, defaultBranch) && !pr.HasLabel(eff.Labels.Queue) {
			return false, fmt.Sprintf("PR targets non-default branch %q", pr.BaseBranch)
		}
		fullName := owner + "/" + repo
		if eff.Labels.Failed != "" && pr.HasLabel(eff.Labels.Failed) {
			events, _, err := e.store.ListEvents(ctx, store.EventFilter{
				RepoFullName: fullName,
				PRNumber:     pr.Number,
				Kind:         string(domain.QueueEventEjected),
				Limit:        1,
			})
			if err == nil && len(events) > 0 && events[0].HeadSHA != "" && !strings.EqualFold(events[0].HeadSHA, pr.HeadSHA) {
				if !eff.DryRun {
					e.removeLabelByName(ctx, owner, repo, pr.Number, eff.Labels.Failed)
				}
				return true, ""
			}
			return false, fmt.Sprintf("PR has %q label on current commit", eff.Labels.Failed)
		}
		if eff.DryRun {
			events, _, err := e.store.ListEvents(ctx, store.EventFilter{
				RepoFullName: fullName,
				PRNumber:     pr.Number,
				Kind:         string(domain.QueueEventEjected),
				Limit:        1,
			})
			if err == nil && len(events) > 0 && strings.EqualFold(events[0].HeadSHA, pr.HeadSHA) {
				return false, "PR was already ejected on current commit"
			}
		}
		return true, ""
	}
	if !pr.HasLabel(eff.Labels.Queue) {
		return false, "queue label missing"
	}
	return true, ""
}

func isWIPTitle(title string) bool {
	t := strings.ToLower(strings.TrimSpace(title))
	if t == "" {
		return false
	}
	for _, prefix := range []string{"wip:", "wip ", "[wip]", "draft:", "[draft]"} {
		if strings.HasPrefix(t, prefix) {
			return true
		}
	}
	return t == "wip" || t == "draft"
}

func (e *Engine) removeItem(ctx context.Context, item domain.QueueItem, reason string) {
	wasActive := item.State.IsActive()
	e.transition(ctx, &item, domain.StateRemoved, domain.QueueEventRemoved, reason)
	if wasActive {
		if owner, repo, ok := splitRepoFullName(item.RepoFullName); ok {
			e.NotifyRepo(owner, repo)
		}
		e.NotifyAllActive()
	}
}

func (e *Engine) transition(ctx context.Context, item *domain.QueueItem, next domain.QueueState, kind domain.QueueEventKind, msg string) bool {
	prev := item.State
	now := e.now()
	item.State = next
	item.StateEnteredAt = now
	item.UpdatedAt = now
	if next.IsTerminal() {
		item.CompletedAt = now
	}
	if err := e.store.UpdateQueueItem(ctx, *item); err != nil {
		e.logger.Error("update queue item transition failed", "repo", item.RepoFullName, "pr", item.PRNumber, "next", next, "error", err)
		return false
	}
	_ = e.store.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName: item.RepoFullName,
		PRNumber:     item.PRNumber,
		Kind:         string(kind),
		FromState:    string(prev),
		ToState:      string(next),
		HeadSHA:      item.HeadSHA,
		Actor:        auth.ActorUsername(ctx),
		Message:      msg,
		CreatedAt:    now,
	})
	if next.IsTerminal() && e.prStatuses != nil {
		if owner, repo, ok := splitRepoFullName(item.RepoFullName); ok {
			eff := e.policy.EffectiveLocal(owner, repo, item.BaseBranch)
			if e.prStatusEnabledForRepo(eff, item.RepoFullName) {
				e.prStatuses.submit(*item, nil, "", now, 0)
			}
		}
	}
	return true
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

func sameIntSlice(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
