package scheduler

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/gitops"
)

const (
	singlePRAutodetectGrace = 15 * time.Second
	batchTimeoutRetryDelay  = 30 * time.Second
)

func resolveDeleteBranchSetting(repoInfo forge.Repository, eff domain.EffectivePolicy) bool {
	deleteBranch := repoInfo.DefaultDeleteBranch
	switch eff.DeleteBranchAfterMerge {
	case "true":
		return true
	case "false":
		return false
	default:
		return deleteBranch
	}
}

func (e *Engine) finalizeBatch(
	ctx context.Context, owner, repo string, repoInfo forge.Repository,
	eff domain.EffectivePolicy, batch domain.QueueBatch, itemByPR map[int]domain.QueueItem,
) {
	deleteBranch := resolveDeleteBranchSetting(repoInfo, eff)
	mergeSHA := batch.BatchHeadSHA
	now := e.now()
	for _, prNum := range batch.MemberPRs {
		if !e.finalizeBatchMember(ctx, owner, repo, repoInfo, batch, itemByPR, prNum, mergeSHA, deleteBranch) {
			return
		}
	}
	e.deleteCandidateBranch(ctx, owner, repo, batch)

	batch.State = domain.BatchMerged
	batch.CompletedAt = now
	batch.UpdatedAt = now
	clearBatchLastError(&batch)
	if err := e.store.UpdateBatch(ctx, batch); err != nil {
		e.logger.Warn("persist reconciled candidate failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
		return
	}
	e.setBisectCap(batch.RepoFullName, batch.BaseBranch, 0)

	_ = e.store.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName:  batch.RepoFullName,
		PRNumber:      batch.BatchPRNumber,
		Kind:          string(domain.QueueEventBatchMerged),
		FromState:     string(domain.BatchMerging),
		ToState:       string(domain.BatchMerged),
		HeadSHA:       mergeSHA,
		Message:       fmt.Sprintf("Merged %s (%s) via fast-forward-only (sha=%s)", domain.FormatCandidateRef(batch.ID), formatPRList(batch.MemberPRs), shortSHA(mergeSHA)),
		MessageKey:    "event_msg.batch_merged",
		MessageParams: map[string]string{"ref": domain.FormatCandidateRef(batch.ID), "prs": formatPRList(batch.MemberPRs), "sha": shortSHA(mergeSHA)},
	})
	e.promoteSpeculativeTrain(ctx, owner, repo, batch.BaseBranch, mergeSHA, itemByPR)
	e.wakeRemainingAfterBatchMerge(ctx, owner, repo, eff, batch, mergeSHA)
}

func (e *Engine) finalizeBatchMember(
	ctx context.Context, owner, repo string, repoInfo forge.Repository,
	batch domain.QueueBatch, itemByPR map[int]domain.QueueItem,
	prNum int, mergeSHA string, deleteBranch bool,
) bool {
	commitSHA := batch.MemberCommits[prNum]
	if commitSHA == "" {
		commitSHA = mergeSHA
	}
	pr, err := e.forge.GetPull(ctx, owner, repo, prNum)
	if err != nil {
		e.recordBatchMergeProblem(ctx, batch, fmt.Sprintf("Candidate landed; member PR #%d readback failed: %v", prNum, err))
		return false
	}
	it, tracked := itemByPR[prNum]
	if !pr.Merged {
		proceed, ok := e.handleUnmergedBatchMember(ctx, owner, repo, repoInfo, batch, pr, it, tracked, prNum, commitSHA)
		if !ok || !proceed {
			return ok
		}
	}
	if deleteBranch && tracked && it.BatchID == batch.ID && strings.EqualFold(pr.HeadSHA, it.HeadSHA) {
		e.deleteMergedBatchMemberBranch(ctx, owner, repo, repoInfo, batch, pr, it.HeadBranch, prNum)
	}
	if tracked && it.BatchID == batch.ID {
		it.ForceSerial = false
		it.MergedByQueue = true
		clearItemLastError(&it)
		if !e.transitionLocalized(ctx, &it, domain.StateMerged, domain.QueueEventMerged,
			fmt.Sprintf("Merged PR #%d via %s (batch_pr=#%d, sha=%s)", prNum, domain.FormatCandidateRef(batch.ID), batch.BatchPRNumber, shortSHA(commitSHA)),
			"event_msg.merged", map[string]string{"pr": strconv.Itoa(prNum), "sha": shortSHA(commitSHA)}) {
			return false
		}
		delete(itemByPR, prNum)
	}
	return true
}

func (e *Engine) handleUnmergedBatchMember(
	ctx context.Context, owner, repo string, repoInfo forge.Repository,
	batch domain.QueueBatch, pr forge.PullRequest, it domain.QueueItem,
	tracked bool, prNum int, commitSHA string,
) (proceed bool, ok bool) {
	// Never close an unmerged PR whose head or target changed while the
	// candidate was in flight; its new changes must follow the queue again.
	changed := !tracked || it.BatchID != batch.ID || !strings.EqualFold(pr.HeadSHA, it.HeadSHA) ||
		pr.BaseBranch != batch.BaseBranch || pr.State != "open"
	if changed {
		if tracked && it.BatchID == batch.ID {
			it.BatchID = ""
			it.BaseBranch = pr.BaseBranch
			it.HeadSHA = pr.HeadSHA
			if !e.transitionLocalized(ctx, &it, domain.StateQueued, domain.QueueEventBatchMemberChanged,
				fmt.Sprintf("Candidate %s landed before current member head or target could be confirmed", domain.FormatCandidateRef(batch.ID)),
				"event_msg.batch_member_changed", map[string]string{"ref": domain.FormatCandidateRef(batch.ID)}) {
				return false, false
			}
		}
		return false, true
	}
	if len(batch.MemberPRs) == 1 {
		pendingMsg := fmt.Sprintf("Candidate landed; Gitea auto-detection pending for member PR #%d", prNum)
		alreadyWaiting := batch.LastError == pendingMsg && !batch.UpdatedAt.IsZero()
		if !alreadyWaiting || !repoInfo.AllowManualMerge || e.now().Sub(batch.UpdatedAt) < singlePRAutodetectGrace {
			e.recordBatchMergeProblem(ctx, batch, pendingMsg)
			e.scheduleDelayedWake(owner, repo, 3*time.Second)
			return false, false
		}
	}
	if err := e.forge.MarkPullManuallyMerged(ctx, owner, repo, prNum, commitSHA, false); err != nil {
		e.recordBatchMergeProblem(ctx, batch, fmt.Sprintf("Candidate landed; member PR #%d finalization pending: %v", prNum, err))
		return false, false
	}
	return true, true
}

func (e *Engine) deleteMergedBatchMemberBranch(
	ctx context.Context, owner, repo string, repoInfo forge.Repository,
	batch domain.QueueBatch, pr forge.PullRequest, fallbackBranch string, prNum int,
) {
	memberBranch, ok := batchMemberBranchToDelete(pr, fallbackBranch, batch.RepoFullName, batch.BaseBranch, repoInfo.DefaultBranch)
	if !ok {
		return
	}
	if err := e.forge.DeleteBranch(ctx, owner, repo, memberBranch); err != nil {
		e.logger.Warn("delete merged batch member branch failed", "repo", batch.RepoFullName, "batch", batch.ID, "pr", prNum, "branch", memberBranch, "error", err)
	}
}

func (e *Engine) wakeRemainingAfterBatchMerge(ctx context.Context, owner, repo string, eff domain.EffectivePolicy, batch domain.QueueBatch, mergeSHA string) {
	// If more PRs remain queued, optionally cancel intermediate main CI and immediately wake repo.
	remaining, err := e.store.ListOpenQueueItemsByRepo(ctx, batch.RepoFullName)
	if err != nil || len(remaining) == 0 {
		return
	}
	if !eff.DryRun && eff.CancelSupersededMainCI && mergeSHA != "" {
		bgCtx, cancel := context.WithTimeout(e.baseCtx, 45*time.Second)
		go func() {
			defer cancel()
			e.cancelSupersededMainCI(bgCtx, owner, repo, batch.BaseBranch, mergeSHA, batch.BatchPRNumber, eff.SupersededMainWorkflow)
		}()
	}
	e.NotifyRepo(owner, repo)
}

func batchMemberBranchToDelete(pr forge.PullRequest, fallbackBranch, repoFullName, baseBranch, defaultBranch string) (string, bool) {
	if pr.HeadRepoFullName != "" && !strings.EqualFold(pr.HeadRepoFullName, repoFullName) {
		return "", false
	}
	if pr.HeadRepoFullName != "" && pr.BaseRepoFullName != "" && !strings.EqualFold(pr.HeadRepoFullName, pr.BaseRepoFullName) {
		return "", false
	}
	branch := strings.TrimSpace(pr.HeadBranch)
	if strings.HasPrefix(branch, "refs/") {
		return "", false
	}
	if branch == "" {
		branch = strings.TrimSpace(fallbackBranch)
	}
	if branch == "" || strings.HasPrefix(branch, "refs/") {
		return "", false
	}
	if branch == baseBranch || (defaultBranch != "" && branch == defaultBranch) {
		return "", false
	}
	return branch, true
}

func (e *Engine) abortChangedBatchMember(
	ctx context.Context, owner, repo string, eff domain.EffectivePolicy,
	batch domain.QueueBatch, items map[int]domain.QueueItem, item domain.QueueItem, pr forge.PullRequest,
) {
	reason := fmt.Sprintf("Member PR #%d changed to %s; invalidating %s", pr.Number, shortSHA(pr.HeadSHA), domain.FormatCandidateRef(batch.ID))
	if len(batch.MemberPRs) == 1 {
		if e.abortBatch(ctx, owner, repo, batch, items, reason, false) {
			e.handleVerifiedPush(ctx, owner, repo, eff, items[pr.Number], pr, domain.StateQueued)
		}
		return
	}
	item.HeadSHA = pr.HeadSHA
	item.UpdatedAt = e.now()
	_ = e.store.UpdateQueueItem(ctx, item)
	items[pr.Number] = item
	e.abortBatch(ctx, owner, repo, batch, items, reason, false)
}

func (e *Engine) removeVerifiedCandidateBranch(ctx context.Context, owner, repo string, batch domain.QueueBatch) error {
	if batch.BatchHeadSHA == "" || !strings.HasPrefix(batch.BatchBranch, batchBranchPrefix) {
		return nil
	}
	branch, err := e.forge.GetBranch(ctx, owner, repo, batch.BatchBranch)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if !strings.EqualFold(branch.CommitID, batch.BatchHeadSHA) {
		return errors.New("candidate branch no longer has the recorded head")
	}
	if cleaner, ok := e.gitBuilder.(gitops.CandidateBranchCleaner); ok {
		return cleaner.DeleteCandidateBranch(ctx, owner, repo, batch.BatchBranch, batch.BatchHeadSHA)
	}
	return e.forge.DeleteBranch(ctx, owner, repo, batch.BatchBranch)
}

func (e *Engine) deleteCandidateBranch(ctx context.Context, owner, repo string, batch domain.QueueBatch) {
	if err := e.removeVerifiedCandidateBranch(ctx, owner, repo, batch); err != nil {
		e.logger.Warn("delete verified candidate branch failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
	}
}

func (e *Engine) reconcileBuildingBatch(ctx context.Context, owner, repo string, batch domain.QueueBatch, pulls map[int]forge.PullRequest, items map[int]domain.QueueItem) {
	for _, pr := range pulls {
		if batch.BatchHeadSHA == "" || pr.HeadBranch != batch.BatchBranch || !strings.EqualFold(pr.HeadRepoFullName, batch.RepoFullName) {
			continue
		}
		if pr.BaseBranch != batch.BaseBranch || !strings.EqualFold(pr.HeadSHA, batch.BatchHeadSHA) {
			e.recordBatchMergeProblem(ctx, batch, "Interrupted candidate no longer matches the recorded target or head")
			return
		}
		if err := e.forge.ClosePull(ctx, owner, repo, pr.Number); err != nil && !errors.Is(err, domain.ErrNotFound) {
			e.recordBatchMergeProblem(ctx, batch, fmt.Sprintf("Interrupted candidate close not confirmed: %v", err))
			return
		}
		batch.BatchPRNumber = pr.Number
		e.cancelCandidateRuns(ctx, owner, repo, batch)
	}
	if err := e.removeVerifiedCandidateBranch(ctx, owner, repo, batch); err != nil {
		e.recordBatchMergeProblem(ctx, batch, fmt.Sprintf("Interrupted candidate branch cleanup not confirmed: %v", err))
		return
	}
	e.finishBatchAbort(ctx, owner, repo, batch, items, fmt.Sprintf("Candidate %s interrupted during build; re-queuing members", domain.FormatCandidateRef(batch.ID)), false)
}

func (e *Engine) cleanupBatchRemote(ctx context.Context, owner, repo string, batch domain.QueueBatch) {
	if batch.BatchPRNumber > 0 {
		_ = e.forge.ClosePull(ctx, owner, repo, batch.BatchPRNumber)
		e.cancelCandidateRuns(ctx, owner, repo, batch)
	}
	e.deleteCandidateBranch(ctx, owner, repo, batch)
}

func (e *Engine) abortBatch(
	ctx context.Context,
	owner, repo string,
	batch domain.QueueBatch,
	itemByPR map[int]domain.QueueItem,
	reason string,
	forceSerial bool,
) bool {
	e.abortSpeculativeDescendants(ctx, owner, repo, batch.BaseBranch, batch.TrainPosition, itemByPR, reason)
	e.cleanupBatchRemote(ctx, owner, repo, batch)
	return e.finishBatchAbort(ctx, owner, repo, batch, itemByPR, reason, forceSerial)
}

func (e *Engine) finishBatchAbort(ctx context.Context, owner, repo string, batch domain.QueueBatch, itemByPR map[int]domain.QueueItem, reason string, forceSerial bool) bool {
	now := e.now()
	previous := batch.State
	batch.State = domain.BatchAborted
	setBatchLastError(&batch, reason, "queue_err.raw_detail", rawDetailParams(reason))
	batch.CompletedAt = now
	batch.UpdatedAt = now
	for _, prNum := range batch.MemberPRs {
		if it, ok := itemByPR[prNum]; ok && it.BatchID == batch.ID {
			it.BatchID = ""
			if forceSerial {
				it.ForceSerial = true
			}
			if !e.transitionLocalized(ctx, &it, domain.StateQueued, domain.QueueEventBatchAborted, reason, "event_msg.batch_aborted", map[string]string{"reason": reason}) {
				return false
			}
			itemByPR[prNum] = it
		}
	}
	if err := e.store.UpdateBatch(ctx, batch); err != nil {
		e.logger.Warn("persist aborted candidate failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
		return false
	}
	_ = e.store.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName:  batch.RepoFullName,
		PRNumber:      batch.BatchPRNumber,
		Kind:          string(domain.QueueEventBatchAborted),
		Actor:         auth.ActorUsername(ctx),
		FromState:     string(previous),
		ToState:       string(domain.BatchAborted),
		HeadSHA:       batch.BatchHeadSHA,
		Message:       reason,
		MessageKey:    "event_msg.batch_aborted",
		MessageParams: map[string]string{"reason": reason},
	})
	e.NotifyRepo(owner, repo)
	return true
}

func (e *Engine) fallbackBatch(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
	batch domain.QueueBatch,
	itemByPR map[int]domain.QueueItem,
	category domain.EjectCategory,
	reason, ciURL string,
) {
	if category == "" {
		category = domain.EjectCIFailed
	}
	isTimeout := category == domain.EjectCITimeout
	descendantReason := fmt.Sprintf("Predecessor %s failed CI; rebuilding speculative train", domain.FormatCandidateRef(batch.ID))
	if isTimeout {
		descendantReason = fmt.Sprintf("Predecessor %s CI timed out; rebuilding speculative train", domain.FormatCandidateRef(batch.ID))
	}
	e.abortSpeculativeDescendants(ctx, owner, repo, batch.BaseBranch, batch.TrainPosition, itemByPR, descendantReason)
	e.cleanupBatchRemote(ctx, owner, repo, batch)
	now := e.now()
	batch.State = domain.BatchFallback
	setBatchLastError(&batch, reason, "queue_err.raw_detail", rawDetailParams(reason))
	batch.CompletedAt = now
	batch.UpdatedAt = now
	if len(batch.MemberPRs) == 1 {
		e.fallbackSingleMemberBatch(ctx, owner, repo, eff, batch, itemByPR, category, reason, ciURL)
		return
	}
	strategy := eff.EffectiveBatchFallbackStrategy()
	useBisect := false
	if isTimeout {
		strategy = "retry"
		e.setBisectCap(batch.RepoFullName, batch.BaseBranch, 0)
	} else {
		useBisect = e.applyFallbackBisectCap(batch, strategy)
	}
	if !e.requeueFallbackMembers(ctx, owner, repo, eff, batch, itemByPR, category, strategy, useBisect, reason, ciURL) {
		return
	}
	if err := e.store.UpdateBatch(ctx, batch); err != nil {
		e.logger.Warn("persist candidate fallback failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
		return
	}
	ref := domain.FormatCandidateRef(batch.ID)
	prs := formatPRList(batch.MemberPRs)
	evMsg := fmt.Sprintf("Candidate %s (%s) failed (%s); falling back to %s", ref, prs, reason, strategy)
	evKey := "event_msg.batch_fallback"
	evParams := map[string]string{"ref": ref, "prs": prs, "reason": reason, "strategy": strategy}
	if isTimeout {
		evMsg = fmt.Sprintf("Candidate %s (%s) CI timed out (%s); requeuing for retry without bisecting", ref, prs, reason)
		evKey = "event_msg.batch_timeout_retry"
		evParams = map[string]string{"ref": ref, "prs": prs, "reason": reason}
	}
	_ = e.store.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName:  batch.RepoFullName,
		PRNumber:      batch.BatchPRNumber,
		Kind:          string(domain.QueueEventBatchFallback),
		FromState:     string(domain.BatchWaitingCI),
		ToState:       string(domain.BatchFallback),
		HeadSHA:       batch.BatchHeadSHA,
		Message:       evMsg,
		MessageKey:    evKey,
		MessageParams: evParams,
	})
	e.notify(
		domain.NotifyEventBatchFallback,
		fmt.Sprintf("Candidate %s in %s fell back to %s (%s)", ref, batch.RepoFullName, strategy, prs),
		map[string]any{
			"repo":       batch.RepoFullName,
			"batch_id":   batch.ID,
			"member_prs": batch.MemberPRs,
			"strategy":   strategy,
			"reason":     reason,
		},
	)
	if isTimeout {
		e.setBatchRetryBackoff(batch.RepoFullName, batch.BaseBranch, now.Add(batchTimeoutRetryDelay))
		e.scheduleDelayedWake(owner, repo, batchTimeoutRetryDelay)
		return
	}
	e.NotifyRepo(owner, repo)
}

func (e *Engine) fallbackSingleMemberBatch(
	ctx context.Context, owner, repo string,
	eff domain.EffectivePolicy, batch domain.QueueBatch,
	itemByPR map[int]domain.QueueItem, category domain.EjectCategory, reason, ciURL string,
) {
	if category == "" {
		category = domain.EjectCIFailed
	}
	if it, ok := itemByPR[batch.MemberPRs[0]]; ok && it.BatchID == batch.ID {
		it.BatchID = ""
		if !e.eject(ctx, owner, repo, eff, it, category, reason, ciURL) {
			return
		}
	}
	if err := e.store.UpdateBatch(ctx, batch); err != nil {
		e.logger.Warn("persist failed single candidate", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
	}
}

func (e *Engine) applyFallbackBisectCap(batch domain.QueueBatch, strategy string) bool {
	if strategy == "bisect" && len(batch.MemberPRs) >= 4 {
		half := max(len(batch.MemberPRs)/2, 2)
		e.setBisectCap(batch.RepoFullName, batch.BaseBranch, half)
		return true
	}
	e.setBisectCap(batch.RepoFullName, batch.BaseBranch, 0)
	return false
}

func (e *Engine) requeueFallbackMembers(
	ctx context.Context, owner, repo string,
	eff domain.EffectivePolicy, batch domain.QueueBatch,
	itemByPR map[int]domain.QueueItem,
	category domain.EjectCategory,
	strategy string, useBisect bool, reason, ciURL string,
) bool {
	isTimeout := category == domain.EjectCITimeout
	ref := domain.FormatCandidateRef(batch.ID)
	prs := formatPRList(batch.MemberPRs)
	for _, prNum := range batch.MemberPRs {
		it, ok := itemByPR[prNum]
		if !ok || it.BatchID != batch.ID {
			continue
		}
		it.BatchID = ""
		if !useBisect && !isTimeout {
			it.ForceSerial = true
		}
		msg := fmt.Sprintf("Candidate %s failed CI; falling back to %s isolation (%s)", ref, strategy, reason)
		msgKey := "event_msg.batch_fallback"
		msgParams := map[string]string{"ref": ref, "prs": prs, "reason": reason, "strategy": strategy}
		if isTimeout {
			msg = fmt.Sprintf("Candidate %s (%s) CI timed out (%s); requeuing for retry without bisecting", ref, prs, reason)
			msgKey = "event_msg.batch_timeout_retry"
			msgParams = map[string]string{"ref": ref, "prs": prs, "reason": reason}
		}
		if !e.transitionLocalized(ctx, &it, domain.StateQueued, domain.QueueEventBatchFallback, msg, msgKey, msgParams) {
			return false
		}
		itemByPR[prNum] = it
		e.postBatchFallbackComment(ctx, owner, repo, eff, batch, prNum, isTimeout, useBisect, reason, ciURL)
	}
	return true
}

func (e *Engine) postBatchFallbackComment(
	ctx context.Context, owner, repo string,
	eff domain.EffectivePolicy, batch domain.QueueBatch,
	prNum int, isTimeout, useBisect bool, reason, ciURL string,
) {
	if eff.DryRun {
		return
	}
	ref, prs := domain.FormatCandidateRef(batch.ID), formatPRList(batch.MemberPRs)
	header := fmt.Sprintf("⚠️ **MergeRail Candidate %s Failed** (%s)\n\n- **Reason**: %s", ref, prs, reason)
	footer := "\n\nAutomatically falling back to **individual serial verification** to isolate the failing PR."
	if isTimeout {
		header = fmt.Sprintf("⏱️ **MergeRail Candidate %s Timed Out** (%s)\n\n- **Reason**: %s", ref, prs, reason)
		footer = "\n\nRequeuing members for a fresh batch retry without bisecting."
	} else if useBisect {
		footer = fmt.Sprintf("\n\nAutomatically falling back to **smaller bisect sub-batches (size=%d)** to isolate the failing PR.", len(batch.MemberPRs)/2)
	}
	if publicCIURL := e.publicForgeURL(ciURL); publicCIURL != "" {
		header += fmt.Sprintf("\n- **Checks**: %s", publicCIURL)
	}
	_ = e.forge.CreateIssueComment(ctx, owner, repo, prNum, header+footer)
}
