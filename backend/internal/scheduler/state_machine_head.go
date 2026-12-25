package scheduler

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/resolver"
)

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
	if !e.validateActiveHeadPR(ctx, owner, repo, repoInfo, eff, &item, pr) {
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

func (e *Engine) validateActiveHeadPR(
	ctx context.Context,
	owner, repo string,
	repoInfo forge.Repository,
	eff domain.EffectivePolicy,
	item *domain.QueueItem,
	pr forge.PullRequest,
) bool {
	if pr.Merged {
		e.reconcileMergedActiveHead(ctx, owner, repo, eff, item, pr)
		return false
	}
	if pr.State != "open" {
		if item.MergeAttemptMethod == "" {
			e.removeItem(ctx, *item, "PR no longer open while active")
		} else {
			e.recordUnconfirmedMerge(ctx, item, "PR closed while the previous merge write remains unconfirmed")
		}
		return false
	}
	if eligible, reason := e.isPREligible(ctx, owner, repo, repoInfo.DefaultBranch, eff, pr); !eligible {
		if item.MergeAttemptMethod == "" {
			e.removeItem(ctx, *item, "PR no longer eligible while active: "+reason)
		}
		return false
	}
	if item.BaseBranch != pr.BaseBranch {
		if item.State == domain.StateMerging && item.MergeAttemptMethod != "" {
			e.recordUnconfirmedMerge(ctx, item, "PR target moved while merge outcome was pending")
			return false
		}
		item.BaseBranch = pr.BaseBranch
		e.transitionLocalized(ctx, item, domain.StateQueued, domain.QueueEventBaseRetargeted, "PR target changed; returning to the queue", "event_msg.base_retargeted", nil)
		e.NotifyRepo(owner, repo)
		return false
	}
	if item.MergeAttemptMethod == "" {
		if deps := ParseDependsOn(pr.Body, pr.Number); len(deps) > 0 && !e.allDepsMerged(ctx, owner, repo, deps, nil) {
			item.DependsOn = deps
			e.transitionLocalized(ctx, item, domain.StateWaitingDep, domain.QueueEventDependenciesChanged,
				"PR dependencies changed while active; waiting for Depends-On pull requests", "event_msg.dependencies_changed", nil)
			if e.usesVerifiedFastForward(eff) {
				e.abortSpeculativeDescendants(ctx, owner, repo, item.BaseBranch, 0, nil,
					fmt.Sprintf("Predecessor PR #%d waiting on dependencies; rebuilding speculative train", pr.Number))
			}
			e.NotifyRepo(owner, repo)
			return false
		}
	}
	return true
}

func (e *Engine) reconcileMergedActiveHead(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
	item *domain.QueueItem,
	pr forge.PullRequest,
) {
	if item.State != domain.StateMerging || item.MergeAttemptMethod == "" {
		e.transitionLocalized(ctx, item, domain.StateMerged, domain.QueueEventMergedExternally, "PR was merged outside the merge queue", "event_msg.merged_externally", nil)
		return
	}
	if item.MergeAttemptMethod == verifiedMergeMethod &&
		(!strings.EqualFold(pr.MergeCommitSHA, item.HeadSHA) || pr.BaseBranch != item.BaseBranch) {
		e.recordUnconfirmedMerge(ctx, item, "Merged PR does not match the verified head and target")
		return
	}
	if pr.MergeCommitSHA == "" {
		e.recordUnconfirmedMerge(ctx, item, "Merged PR is missing its resulting commit SHA")
		return
	}
	e.finishSerialMerge(ctx, owner, repo, eff, *item, pr.MergeCommitSHA, domain.QueueEventMergeReconciled)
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
				e.transitionLocalized(ctx, &item, domain.StateWaitingCI, domain.QueueEventUpToDateCIRetriggered, "PR is already up to date with "+pr.BaseBranch+"; retriggered previously preempted CI", "event_msg.up_to_date_ci_retriggered", map[string]string{"base": pr.BaseBranch})
				e.scheduleDelayedWake(owner, repo, 5*time.Second)
				return
			}
		}
		e.transitionLocalized(ctx, &item, domain.StateWaitingCI, domain.QueueEventUpToDate, "PR is already up to date with "+pr.BaseBranch+"; evaluating CI", "event_msg.up_to_date", map[string]string{"base": pr.BaseBranch})
		e.stepWaitingCI(ctx, owner, repo, repoInfo, eff, item, pr, baseBranch)
		return
	}

	// Branch is behind base -> move to UPDATING.
	item.ConflictCheckCount = 0
	e.transitionLocalized(ctx, &item, domain.StateUpdating, domain.QueueEventBehindBase, fmt.Sprintf("PR is behind %s (%s); updating branch", pr.BaseBranch, shortSHA(baseBranch.CommitID)), "event_msg.behind_base", map[string]string{"base": pr.BaseBranch, "sha": shortSHA(baseBranch.CommitID)})
	e.stepUpdating(ctx, owner, repo, eff, item, pr, baseBranch)
}

const maxUpdateReadbackChecks = 5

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

	// If UpdatePullBranch already ran and we are awaiting head SHA confirmation,
	// avoid issuing duplicate branch updates while Gitea settles the new commit.
	if item.ConflictCheckCount > 0 {
		if pr.HeadSHA != "" && !strings.EqualFold(pr.HeadSHA, item.HeadSHA) {
			e.finishBotBranchUpdate(ctx, &item, pr.BaseBranch, pr.HeadSHA, baseBranch.CommitID)
			return
		}
		if pr.MergeBase != "" && strings.EqualFold(pr.MergeBase, baseBranch.CommitID) {
			e.finishBotBranchUpdate(ctx, &item, pr.BaseBranch, pr.HeadSHA, baseBranch.CommitID)
			return
		}
		item.ConflictCheckCount++
		if item.ConflictCheckCount >= maxUpdateReadbackChecks {
			e.eject(ctx, owner, repo, eff, item, domain.EjectUpdateFailed,
				fmt.Sprintf("Branch update with `%s` did not confirm a new head commit SHA", pr.BaseBranch), "")
			return
		}
		item.UpdatedAt = e.now()
		_ = e.store.UpdateQueueItem(ctx, item)
		e.scheduleDelayedWake(owner, repo, 3*time.Second)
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
	if fetchErr != nil || updatedPR.HeadSHA == "" || strings.EqualFold(updatedPR.HeadSHA, pr.HeadSHA) {
		item.BaseSHA = baseBranch.CommitID
		item.ConflictCheckCount = 1
		setItemLastError(&item, "Waiting for updated PR head SHA after branch update", "queue_err.raw_detail", rawDetailParams("Waiting for updated PR head SHA after branch update"))
		item.UpdatedAt = e.now()
		_ = e.store.UpdateQueueItem(ctx, item)
		e.scheduleDelayedWake(owner, repo, 3*time.Second)
		return
	}
	e.finishBotBranchUpdate(ctx, &item, pr.BaseBranch, updatedPR.HeadSHA, baseBranch.CommitID)
}

func (e *Engine) finishBotBranchUpdate(ctx context.Context, item *domain.QueueItem, baseName, newHeadSHA, baseSHA string) {
	if newHeadSHA != "" {
		item.HeadSHA = newHeadSHA
		item.BotUpdatedSHA = newHeadSHA
	}
	item.BaseSHA = baseSHA
	item.BranchUpdateCount++
	item.ConflictCheckCount = 0
	clearItemLastError(item)
	item.CIStartedAt = e.now()
	e.transitionLocalized(ctx, item, domain.StateWaitingCI, domain.QueueEventBranchUpdated,
		fmt.Sprintf("Updated PR branch with %s (%s); waiting for CI", baseName, shortSHA(baseSHA)),
		"event_msg.branch_updated", map[string]string{"base": baseName, "sha": shortSHA(baseSHA)})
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
			e.transitionLocalized(ctx, &item, domain.StateAutoResolve, domain.QueueEventConflictAutoResolve, "Attempting automated conflict resolution via "+e.resolver.Name(), "event_msg.conflict_auto_resolve", map[string]string{"resolver": e.resolver.Name()})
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
	if !e.handleWaitingCIDrift(ctx, owner, repo, eff, &item, pr, baseBranch, now) {
		return
	}

	// Keep the original CI deadline across pre-merge rechecks.
	observedAt := item.StateEnteredAt
	if e.usesVerifiedFastForward(eff) && !item.CIStartedAt.IsZero() {
		observedAt = item.CIStartedAt
	}
	if eff.CIQueueWaitTimeoutMin <= 0 && now.Sub(observedAt) >= time.Duration(eff.CITimeoutMin)*time.Minute {
		e.eject(ctx, owner, repo, eff, item, domain.EjectCITimeout,
			fmt.Sprintf("CI checks timed out after %d minutes for commit `%s`.", eff.CITimeoutMin, shortSHA(item.HeadSHA)),
			item.LastCIURL)
		return
	}

	eval, err := e.evaluateSerialHeadChecks(ctx, owner, repo, eff, item, pr, observedAt, now)
	if err != nil {
		item.CIObservation = observeChecks(item.CIObservation, CheckEvaluation{}, item.HeadSHA, item.BaseSHA, item.StateEnteredAt, now)
		_ = e.store.UpdateQueueItem(ctx, item)
		e.logger.Warn("evaluate checks failed", "repo", item.RepoFullName, "pr", item.PRNumber, "error", err)
		return
	}
	eval, retried := e.applyJobResilience(ctx, owner, repo, pr.BaseBranch, item.HeadSHA, pr.Number, e.usesVerifiedFastForward(eff) && !eff.DryRun, observedAt, eff, eval, now)
	if retried {
		item.StateEnteredAt = now
		item.CIStartedAt = now
		observedAt = now
	}
	item.CIObservation = observeChecks(item.CIObservation, eval, item.HeadSHA, item.BaseSHA, item.StateEnteredAt, now)
	item.LastCISummary = eval.Summary
	item.LastCISummaryKey = eval.SummaryKey
	item.LastCISummaryParams = domain.CloneMessageParams(eval.SummaryParams)
	if eval.URL != "" {
		item.LastCIURL = eval.URL
	}
	item.UpdatedAt = now
	_ = e.store.UpdateQueueItem(ctx, item)

	switch eval.Outcome {
	case ChecksPending:
		if eff.CIQueueWaitTimeoutMin > 0 {
			if timedOut, msg := checkSplitCITimeout(eval, observedAt, now, eff, fmt.Sprintf("PR #%d (`%s`)", item.PRNumber, shortSHA(item.HeadSHA))); timedOut {
				e.eject(ctx, owner, repo, eff, item, domain.EjectCITimeout, msg, item.LastCIURL)
			}
		}
		return
	case ChecksFailed:
		if e.inRetriggerGrace(item.RepoFullName, item.HeadSHA, now) && strings.Contains(strings.ToLower(eval.Summary), "cancelled") {
			e.scheduleDelayedWake(owner, repo, 5*time.Second)
			return
		}
		e.eject(ctx, owner, repo, eff, item, domain.EjectCIFailed, eval.Summary, eval.URL)
	case ChecksMissing:
		e.eject(ctx, owner, repo, eff, item, domain.EjectCIMissing, eval.Summary, eval.URL)
	case ChecksPassed:
		item.LastError = ""
		if !e.transitionLocalized(ctx, &item, domain.StateMerging, domain.QueueEventCIPassed, eval.Summary, eval.SummaryKey, eval.SummaryParams) {
			return
		}
		e.stepMerging(ctx, owner, repo, repoInfo, eff, item, pr, baseBranch)
	}
}

func (e *Engine) handleWaitingCIDrift(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
	item *domain.QueueItem,
	pr forge.PullRequest,
	baseBranch forge.Branch,
	now time.Time,
) bool {
	if !eff.DryRun && e.usesVerifiedFastForward(eff) {
		if !strings.EqualFold(pr.HeadSHA, item.HeadSHA) {
			e.handleVerifiedPush(ctx, owner, repo, eff, *item, pr, domain.StateCheckingHead)
			return false
		}
		if !strings.EqualFold(baseBranch.CommitID, item.BaseSHA) {
			e.transitionLocalized(ctx, item, domain.StateCheckingHead, domain.QueueEventVerifiedCandidateDrifted, "Base changed; verifying the new candidate", "event_msg.verified_candidate_drifted", nil)
			e.NotifyRepo(owner, repo)
			return false
		}
	}
	if pr.HeadSHA != item.HeadSHA && !strings.EqualFold(pr.HeadSHA, item.BotUpdatedSHA) {
		if !e.handleActiveHeadAuthorPush(ctx, owner, repo, eff, item, pr, baseBranch, now) {
			return false
		}
	}
	// Detect external advance on base branch while waiting for CI (only if not dry-run).
	if !eff.DryRun && item.BaseSHA != "" && !strings.EqualFold(baseBranch.CommitID, item.BaseSHA) {
		item.ConflictCheckCount = 0
		e.transition(ctx, item, domain.StateUpdating, domain.QueueEventBaseDrifted,
			fmt.Sprintf("Base branch %s advanced externally to %s; re-syncing PR", pr.BaseBranch, shortSHA(baseBranch.CommitID)))
		e.stepUpdating(ctx, owner, repo, eff, *item, pr, baseBranch)
		return false
	}
	return true
}

func (e *Engine) evaluateSerialHeadChecks(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
	item domain.QueueItem,
	pr forge.PullRequest,
	observedAt, now time.Time,
) (CheckEvaluation, error) {
	if e.usesVerifiedFastForward(eff) && !eff.DryRun {
		return evaluateVerifiedChecks(ctx, e.forge, owner, repo, pr.BaseBranch, item.HeadSHA, pr.Number, observedAt, eff, now)
	}
	return EvaluateChecks(ctx, e.forge, owner, repo, pr.BaseBranch, item.HeadSHA, item.StateEnteredAt, eff, now)
}
