package scheduler

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/gitops"
)

func (e *Engine) stepMerging(
	ctx context.Context,
	owner, repo string,
	repoInfo forge.Repository,
	eff domain.EffectivePolicy,
	item domain.QueueItem,
	pr forge.PullRequest,
	baseBranch forge.Branch,
) {
	if !e.checkSerialPreMergeDrift(ctx, owner, repo, eff, &item, pr, baseBranch) {
		return
	}

	mergeMethod := resolveSerialMergeMethod(eff, repoInfo)
	if item.MergeAttemptMethod != "" && item.MergeAttemptMethod != mergeMethod {
		e.recordUnconfirmedMerge(ctx, &item, "Merge policy changed while the previous write is unconfirmed")
		return
	}
	deleteBranch := resolveDeleteBranchSetting(repoInfo, eff)

	if eff.DryRun {
		if item.MergeAttemptMethod != "" {
			e.recordUnconfirmedMerge(ctx, &item, "Dry-run enabled while the previous merge write is unconfirmed")
		}
		return
	}
	if e.usesVerifiedFastForward(eff) && !e.verifySerialFastForwardReady(ctx, owner, repo, repoInfo, eff, &item, pr) {
		return
	}

	hadPendingAttempt := item.MergeAttemptMethod != ""
	if e.usesVerifiedFastForward(eff) && !e.confirmSerialCandidate(ctx, owner, repo, repoInfo, eff, &item) {
		return
	}
	if !hadPendingAttempt && !e.recordPendingSerialMergeIntent(ctx, &item, mergeMethod) {
		return
	}
	mergeSHA, err := e.forge.MergePull(ctx, owner, repo, item.PRNumber, buildSerialMergeOptions(eff, mergeMethod, deleteBranch, item, pr))
	if err != nil {
		e.handleSerialMergeError(ctx, owner, repo, eff, item, pr, baseBranch, hadPendingAttempt, err)
		return
	}
	if e.usesVerifiedFastForward(eff) && !strings.EqualFold(mergeSHA, item.HeadSHA) {
		e.recordUnconfirmedMerge(ctx, &item, "Fast-forward did not confirm the verified SHA")
		return
	}
	e.finishSerialMerge(ctx, owner, repo, eff, item, mergeSHA, domain.QueueEventMerged)
}

func resolveSerialMergeMethod(eff domain.EffectivePolicy, repoInfo forge.Repository) string {
	mergeMethod := eff.MergeMethod
	if mergeMethod == "" || mergeMethod == "auto" {
		mergeMethod = repoInfo.DefaultMergeStyle
		if mergeMethod == "" {
			mergeMethod = "merge"
		}
	}
	return mergeMethod
}

func (e *Engine) checkSerialPreMergeDrift(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
	item *domain.QueueItem,
	pr forge.PullRequest,
	baseBranch forge.Branch,
) bool {
	// A pending write can take effect even after its response timed out.
	// Never retry against a target that has already moved.
	if item.MergeAttemptMethod != "" && !strings.EqualFold(baseBranch.CommitID, item.BaseSHA) {
		e.recordUnconfirmedMerge(ctx, item, "Base moved after the merge intent; waiting for PR readback")
		return false
	}
	if !eff.DryRun && e.usesVerifiedFastForward(eff) {
		if !strings.EqualFold(pr.HeadSHA, item.HeadSHA) && item.MergeAttemptMethod == "" {
			e.handleVerifiedPush(ctx, owner, repo, eff, *item, pr, domain.StateCheckingHead)
			return false
		}
		if !strings.EqualFold(baseBranch.CommitID, item.BaseSHA) || !strings.EqualFold(pr.HeadSHA, item.HeadSHA) {
			if item.MergeAttemptMethod != "" {
				e.recordUnconfirmedMerge(ctx, item, "PR head or base changed while the previous write is unconfirmed")
				return false
			}
			e.transitionLocalized(ctx, item, domain.StateCheckingHead, domain.QueueEventVerifiedCandidateDrifted, "Base or PR head changed before merge", "event_msg.verified_candidate_drifted", nil)
			e.NotifyRepo(owner, repo)
			return false
		}
	}
	if !eff.DryRun && item.BaseSHA != "" && !strings.EqualFold(baseBranch.CommitID, item.BaseSHA) {
		item.ConflictCheckCount = 0
		e.transitionLocalized(ctx, item, domain.StateUpdating, domain.QueueEventBaseDriftedBeforeMerge,
			fmt.Sprintf("Base branch %s advanced before merge; re-syncing", pr.BaseBranch),
			"event_msg.base_drifted_before_merge", map[string]string{"base": pr.BaseBranch})
		e.stepUpdating(ctx, owner, repo, eff, *item, pr, baseBranch)
		return false
	}
	if !strings.EqualFold(pr.HeadSHA, item.HeadSHA) {
		if item.MergeAttemptMethod != "" {
			e.recordUnconfirmedMerge(ctx, item, "PR head changed while the previous merge write remains unconfirmed")
			return false
		}
		item.HeadSHA = pr.HeadSHA
		item.CIStartedAt = e.now()
		e.transitionLocalized(ctx, item, domain.StateWaitingCI, domain.QueueEventHeadDriftedBeforeMerge,
			"PR head SHA changed before merge; returning to CI verification", "event_msg.head_drifted_before_merge", nil)
		return false
	}
	return true
}

func (e *Engine) verifySerialFastForwardReady(
	ctx context.Context,
	owner, repo string,
	repoInfo forge.Repository,
	eff domain.EffectivePolicy,
	item *domain.QueueItem,
	pr forge.PullRequest,
) bool {
	if !repoInfo.AllowFastForwardOnlyMerge || e.gitBuilder == nil {
		if item.MergeAttemptMethod == "" {
			e.eject(ctx, owner, repo, eff, *item, domain.EjectMergeRejected, "Verified fast-forward capability is unavailable", "")
		}
		return false
	}
	firstParent, err := e.gitBuilder.HasFirstParent(ctx, owner, repo, pr.BaseBranch, item.BaseSHA,
		gitops.BatchPRInput{PRNumber: pr.Number, HeadSHA: item.HeadSHA})
	if err != nil {
		e.logger.Warn("recheck fast-forward history failed", "repo", item.RepoFullName, "pr", item.PRNumber, "error", err)
		e.waitForSerialCheck(ctx, *item)
		return false
	}
	if !firstParent {
		if item.MergeAttemptMethod != "" {
			e.recordUnconfirmedMerge(ctx, item, "Fast-forward ancestry could not be confirmed for the previous merge write")
			return false
		}
		e.transitionLocalized(ctx, item, domain.StateCheckingHead, domain.QueueEventVerifiedCandidateRequiresBuild, "PR does not descend from the base on its first-parent chain", "event_msg.verified_candidate_requires_build", nil)
		e.NotifyRepo(owner, repo)
		return false
	}
	eval, err := evaluateVerifiedChecks(ctx, e.forge, owner, repo, pr.BaseBranch, item.HeadSHA, pr.Number, item.CIStartedAt, eff, e.now())
	if err != nil {
		e.logger.Warn("recheck required Actions jobs failed", "repo", item.RepoFullName, "pr", item.PRNumber, "error", err)
		e.waitForSerialCheck(ctx, *item)
		return false
	}
	if eval.Outcome != ChecksPassed {
		e.waitForSerialCheck(ctx, *item)
		return false
	}
	return true
}

func (e *Engine) recordPendingSerialMergeIntent(ctx context.Context, item *domain.QueueItem, mergeMethod string) bool {
	item.MergeAttemptMethod = mergeMethod
	setItemLastError(item, "Merge write pending PR readback", "queue_err.merge_write_pending_readback", nil)
	item.UpdatedAt = e.now()
	if err := e.store.UpdateQueueItem(ctx, *item); err != nil {
		e.logger.Warn("persist serial merge attempt failed", "repo", item.RepoFullName, "pr", item.PRNumber, "error", err)
		return false
	}
	return true
}

func (e *Engine) handleSerialMergeError(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
	item domain.QueueItem,
	pr forge.PullRequest,
	baseBranch forge.Branch,
	hadPendingAttempt bool,
	err error,
) {
	if errors.Is(err, domain.ErrMergeOutcomeUnknown) || hadPendingAttempt {
		e.recordUnconfirmedMerge(ctx, &item, err.Error())
		return
	}
	item.MergeAttemptMethod = ""
	clearItemLastError(&item)
	if e.usesVerifiedFastForward(eff) &&
		(errors.Is(err, domain.ErrHeadDrift) || errors.Is(err, domain.ErrMergeConflict)) {
		e.transitionLocalized(ctx, &item, domain.StateCheckingHead, domain.QueueEventVerifiedCandidateDrifted, "Gitea rejected fast-forward against the previous candidate", "event_msg.verified_candidate_drifted", nil)
		e.scheduleDelayedWake(owner, repo, 5*time.Second)
		return
	}
	if errors.Is(err, domain.ErrHeadDrift) {
		freshPR, fErr := e.forge.GetPull(ctx, owner, repo, item.PRNumber)
		if fErr == nil && freshPR.HeadSHA != "" {
			item.HeadSHA = freshPR.HeadSHA
		}
		item.CIStartedAt = e.now()
		e.transitionLocalized(ctx, &item, domain.StateWaitingCI, domain.QueueEventMergeHeadDrift, "Optimistic head_commit_id check rejected stale merge; re-verifying new commit", "event_msg.merge_head_drift", nil)
		return
	}
	if errors.Is(err, domain.ErrMergeConflict) {
		e.handleConflict(ctx, owner, repo, eff, item, pr, baseBranch, err.Error())
		return
	}
	e.ejectLocalized(ctx, owner, repo, eff, item, domain.EjectMergeRejected,
		fmt.Sprintf("Merge rejected by Gitea: %v", err), "queue_err.merge_rejected", rawDetailParams(err.Error()), item.LastCIURL)
}

// confirmSerialCandidate narrows the interval between CI lookup and merge.
// Gitea also verifies head_commit_id atomically with its merge operation.
func (e *Engine) waitForSerialCheck(ctx context.Context, item domain.QueueItem) {
	if item.MergeAttemptMethod != "" {
		return
	}
	e.transitionLocalized(ctx, &item, domain.StateWaitingCI, domain.QueueEventVerifiedChecksChanged, "Waiting for current verification evidence", "event_msg.verified_checks_changed", nil)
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
			e.transitionLocalized(ctx, item, domain.StateWaitingDep, domain.QueueEventDependenciesChanged, "PR dependencies changed during verification", "event_msg.dependencies_changed", nil)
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
		e.transitionLocalized(ctx, item, domain.StateCheckingHead, domain.QueueEventVerifiedCandidateDrifted, "Base or PR head moved during the final CI check", "event_msg.verified_candidate_drifted", nil)
		e.NotifyRepo(owner, repo)
	}
	return false
}

func (e *Engine) recordUnconfirmedMerge(ctx context.Context, item *domain.QueueItem, reason string) {
	e.recordUnconfirmedMergeLocalized(ctx, item, reason, "queue_err.raw_detail", rawDetailParams(reason))
}

func (e *Engine) finishSerialMerge(ctx context.Context, owner, repo string, eff domain.EffectivePolicy, item domain.QueueItem, mergeSHA string, kind domain.QueueEventKind) {
	item.MergedByQueue = true
	item.MergeAttemptMethod = ""
	clearItemLastError(&item)
	if !e.transitionLocalized(ctx, &item, domain.StateMerged, kind,
		fmt.Sprintf("Merged PR #%d (merge_sha=%s)", item.PRNumber, shortSHA(mergeSHA)),
		"event_msg.merged", map[string]string{"pr": strconv.Itoa(item.PRNumber), "sha": shortSHA(mergeSHA)}) {
		return
	}
	e.promoteSpeculativeTrain(ctx, owner, repo, item.BaseBranch, mergeSHA, nil)
	remaining, err := e.store.ListOpenQueueItemsByRepo(ctx, item.RepoFullName)
	if err == nil && len(remaining) > 0 {
		if !eff.DryRun && eff.CancelSupersededMainCI && mergeSHA != "" {
			e.startBg(func() {
				bgCtx, cancel := context.WithTimeout(e.baseCtx, 45*time.Second)
				defer cancel()
				e.cancelSupersededMainCI(bgCtx, owner, repo, item.BaseBranch, mergeSHA, item.PRNumber, eff.SupersededMainWorkflow)
			})
		}
		e.NotifyRepo(owner, repo)
	}
}

func (e *Engine) eject(ctx context.Context, owner, repo string, eff domain.EffectivePolicy, item domain.QueueItem, category domain.EjectCategory, reason, ciURL string) bool {
	return e.ejectLocalized(ctx, owner, repo, eff, item, category, reason, "queue_err.raw_detail", rawDetailParams(reason), ciURL)
}

func (e *Engine) ejectWithPreparedError(ctx context.Context, owner, repo string, eff domain.EffectivePolicy, item domain.QueueItem, category domain.EjectCategory, reason, ciURL string) bool {
	if category == "" {
		category = domain.ClassifyEjectReason(reason)
	}
	item.EjectCategory = category
	if !eff.DryRun {
		e.updateLabelsOnEject(ctx, owner, repo, eff, item.PRNumber)
		comment := fmt.Sprintf("🚫 **MergeRail Ejected** (`#%d` @ `%s`)\n\n- **Reason**: %s", item.PRNumber, shortSHA(item.HeadSHA), reason)
		if publicCIURL := e.publicForgeURL(ciURL); publicCIURL != "" {
			comment += fmt.Sprintf("\n- **Checks**: %s", publicCIURL)
		}
		comment += formatFailedJobLogsMarkdown(item.CIObservation.FailedJobs, e.publicForgeURL)
		if eff.EffectiveEnrollmentMode() == "auto_ready" {
			comment += fmt.Sprintf("\n\nPush a new commit (or remove the `%s` label) to automatically rejoin the queue.", eff.Labels.Failed)
		} else {
			comment += fmt.Sprintf("\n\nFix the issue and re-add the `%s` label to rejoin the queue.", eff.Labels.Queue)
		}
		if err := e.forge.CreateIssueComment(ctx, owner, repo, item.PRNumber, comment); err != nil {
			e.logger.Warn("post eject comment failed", "repo", item.RepoFullName, "pr", item.PRNumber, "error", err)
		}
	}
	wasActiveSerial := item.State.IsActive() && item.BatchID == ""
	if !e.transitionLocalized(ctx, &item, domain.StateEjected, domain.QueueEventEjected, reason, item.LastErrorKey, item.LastErrorParams) {
		return false
	}
	if wasActiveSerial {
		e.abortSpeculativeDescendants(ctx, owner, repo, item.BaseBranch, 0, nil,
			fmt.Sprintf("Predecessor PR #%d ejected; rebuilding speculative train", item.PRNumber))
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

func (e *Engine) removeItem(ctx context.Context, item domain.QueueItem, reason string) {
	wasActive := item.State.IsActive()
	wasActiveSerial := wasActive && item.BatchID == ""
	e.transition(ctx, &item, domain.StateRemoved, domain.QueueEventRemoved, reason)
	if wasActive {
		if owner, repo, ok := splitRepoFullName(item.RepoFullName); ok {
			if wasActiveSerial {
				e.abortSpeculativeDescendants(ctx, owner, repo, item.BaseBranch, 0, nil,
					fmt.Sprintf("Predecessor PR #%d removed; rebuilding speculative train", item.PRNumber))
			}
			e.NotifyRepo(owner, repo)
		}
		e.NotifyAllActive()
	}
}

func (e *Engine) transition(ctx context.Context, item *domain.QueueItem, next domain.QueueState, kind domain.QueueEventKind, msg string) bool {
	return e.transitionLocalized(ctx, item, next, kind, msg, "", nil)
}
