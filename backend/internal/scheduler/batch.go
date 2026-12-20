package scheduler

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/gitops"
)

const (
	batchInternalLabel = "mq:batch"
	batchBranchPrefix  = "mq-batch-"
)

func isInternalBatchPR(pr forge.PullRequest) bool {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(pr.HeadBranch)), batchBranchPrefix) {
		return true
	}
	return pr.HasLabel(batchInternalLabel)
}

func evaluateBatchCompatibility(repoInfo forge.Repository, bps []forge.BranchProtection, baseBranch string) (bool, string, int) {
	maxApprovals := 0
	for _, bp := range bps {
		pattern := bp.RuleName
		if pattern == "" {
			pattern = bp.BranchName
		}
		if matchBranchRule(pattern, baseBranch) && bp.RequiredApprovals > maxApprovals {
			maxApprovals = bp.RequiredApprovals
		}
	}
	if maxApprovals > 0 {
		return false, fmt.Sprintf("branch protection requires %d approval(s); ephemeral batch PR cannot self-approve", maxApprovals), maxApprovals
	}
	if !repoInfo.AllowFastForwardOnlyMerge {
		return false, "repository has allow_fast_forward_only_merge disabled", maxApprovals
	}
	if !repoInfo.AllowManualMerge && !repoInfo.AutodetectManualMerge {
		return false, "repository has allow_manual_merge and autodetect_manual_merge disabled", maxApprovals
	}
	return true, "", maxApprovals
}

func (e *Engine) checkBatchCompatibility(ctx context.Context, owner, repo string, repoInfo forge.Repository, baseBranch string) (bool, string, int) {
	bps, err := e.forge.ListBranchProtections(ctx, owner, repo)
	if err != nil {
		// If branch protections cannot be read, treat as incompatible rather than risking stuck batch PRs.
		return false, fmt.Sprintf("unable to verify branch protections: %v", err), 0
	}
	return evaluateBatchCompatibility(repoInfo, bps, baseBranch)
}

// advanceActiveBatches advances any active speculative batches on this repository
// in two passes: slot 0 first, then re-fetching authoritative state before advancing
// trailing train slots (TrainPosition > 0) so promoted or cascade-aborted slots are
// never evaluated against a stale pre-merge snapshot.
func (e *Engine) advanceActiveBatches(
	ctx context.Context,
	owner, repo string,
	repoInfo forge.Repository,
	eff domain.EffectivePolicy,
	prByNum map[int]forge.PullRequest,
	itemByPR map[int]domain.QueueItem,
) bool {
	fullName := owner + "/" + repo
	batches, err := e.store.ListActiveBatchesByRepo(ctx, fullName)
	if err != nil || len(batches) == 0 {
		return false
	}
	for _, batch := range batches {
		if batch.TrainPosition == 0 {
			e.advanceSingleBatch(ctx, owner, repo, repoInfo, eff, batch, prByNum, itemByPR)
		}
	}

	freshBatches, err := e.store.ListActiveBatchesByRepo(ctx, fullName)
	if err != nil || len(freshBatches) == 0 {
		return true
	}
	freshItems, err := e.store.ListOpenQueueItemsByRepo(ctx, fullName)
	if err == nil {
		itemByPR = make(map[int]domain.QueueItem, len(freshItems))
		for _, it := range freshItems {
			itemByPR[it.PRNumber] = it
		}
	}
	freshByBranch := make(map[string][]domain.QueueBatch)
	var branchOrder []string
	for _, b := range freshBatches {
		if _, seen := freshByBranch[b.BaseBranch]; !seen {
			branchOrder = append(branchOrder, b.BaseBranch)
		}
		freshByBranch[b.BaseBranch] = append(freshByBranch[b.BaseBranch], b)
	}
	for _, base := range branchOrder {
		branchList := freshByBranch[base]
		for _, batch := range branchList {
			if batch.TrainPosition <= 0 {
				continue
			}
			if e.advanceTrailingBatch(ctx, owner, repo, eff, batch, branchList, prByNum, itemByPR) {
				break
			}
		}
	}
	return true
}

func (e *Engine) advanceSingleBatch(
	ctx context.Context,
	owner, repo string,
	repoInfo forge.Repository,
	eff domain.EffectivePolicy,
	batch domain.QueueBatch,
	prByNum map[int]forge.PullRequest,
	itemByPR map[int]domain.QueueItem,
) {
	if !eff.Enabled || eff.Paused {
		return
	}
	if eff.DryRun && (batch.State != domain.BatchMerging || batch.LastError == "") {
		return
	}
	if batch.State == domain.BatchBuilding {
		e.reconcileBuildingBatch(ctx, owner, repo, batch, prByNum, itemByPR)
		return
	}
	baseBranch, err := e.forge.GetBranch(ctx, owner, repo, batch.BaseBranch)
	if err != nil {
		e.logger.Warn("fetch base branch for active batch failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
		return
	}
	if batch.State == domain.BatchMerging {
		pr, err := e.forge.GetPull(ctx, owner, repo, batch.BatchPRNumber)
		if err != nil {
			e.logger.Warn("read pending candidate merge failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
			return
		}
		if pr.Merged {
			if strings.EqualFold(pr.MergeCommitSHA, batch.BatchHeadSHA) && pr.BaseBranch == batch.BaseBranch {
				if eff.DryRun {
					e.recordBatchMergeProblem(ctx, batch, "Candidate merged; member finalization is paused during dry-run")
				} else {
					e.finalizeBatch(ctx, owner, repo, repoInfo, eff, batch, itemByPR)
				}
			} else {
				e.recordBatchMergeProblem(ctx, batch, "Merged candidate does not match verified SHA and target")
			}
			return
		}
		if eff.DryRun {
			return
		}
		if pr.State != "open" {
			if batch.LastError == "" {
				e.abortBatch(ctx, owner, repo, batch, itemByPR, "Candidate PR closed before merging", false)
			} else {
				e.recordBatchMergeProblem(ctx, batch, "Candidate PR closed while the prior merge write is unconfirmed; verify its target and merge SHA")
			}
			return
		}
		if !strings.EqualFold(baseBranch.CommitID, batch.BaseSHA) && batch.LastError != "" {
			e.recordBatchMergeProblem(ctx, batch, "Base moved after merge intent; waiting for candidate PR readback")
			return
		}
		if !strings.EqualFold(pr.HeadSHA, batch.BatchHeadSHA) || pr.BaseBranch != batch.BaseBranch {
			if batch.LastError == "" {
				e.abortBatch(ctx, owner, repo, batch, itemByPR, "Candidate PR head or target changed", false)
			} else {
				e.recordBatchMergeProblem(ctx, batch, "Candidate PR head or target changed while merge write is unconfirmed")
			}
			return
		}
	}
	if batch.BaseSHA != "" && !strings.EqualFold(baseBranch.CommitID, batch.BaseSHA) {
		e.abortBatch(ctx, owner, repo, batch, itemByPR, fmt.Sprintf("Base branch %s advanced externally to %s; rebuilding batch", batch.BaseBranch, shortSHA(baseBranch.CommitID)), false)
		return
	}

	// Verify all batch members are still open, eligible, and at the exact SHA that was batched.
	for _, prNum := range batch.MemberPRs {
		it, tracked := itemByPR[prNum]
		pr, open := prByNum[prNum]
		if !tracked || !open || pr.BaseBranch != batch.BaseBranch || it.BatchID != batch.ID {
			if batch.State == domain.BatchMerging && batch.LastError != "" {
				e.recordBatchMergeProblem(ctx, batch, fmt.Sprintf("Member PR #%d left the queue while the candidate merge write is unconfirmed", prNum))
				return
			}
			e.abortBatch(ctx, owner, repo, batch, itemByPR, fmt.Sprintf("Member PR #%d left queue while %s was active; rebuilding batch", prNum, domain.FormatCandidateRef(batch.ID)), false)
			return
		}
		if !strings.EqualFold(pr.HeadSHA, it.HeadSHA) {
			if batch.State == domain.BatchMerging && batch.LastError != "" {
				e.recordBatchMergeProblem(ctx, batch, fmt.Sprintf("Member PR #%d changed while the candidate merge write is unconfirmed", prNum))
				return
			}
			e.abortChangedBatchMember(ctx, owner, repo, eff, batch, itemByPR, it, pr)
			return
		}
	}

	switch batch.State {
	case domain.BatchWaitingCI:
		e.stepBatchWaitingCI(ctx, owner, repo, repoInfo, eff, batch, itemByPR)
	case domain.BatchMerging:
		e.mergeActiveBatch(ctx, owner, repo, repoInfo, eff, batch, itemByPR)
	}
}

func (e *Engine) stepBatchWaitingCI(
	ctx context.Context,
	owner, repo string,
	repoInfo forge.Repository,
	eff domain.EffectivePolicy,
	batch domain.QueueBatch,
	itemByPR map[int]domain.QueueItem,
) {
	now := e.now()
	if now.Sub(batch.StateEnteredAt) >= time.Duration(eff.CITimeoutMin)*time.Minute {
		e.fallbackBatch(ctx, owner, repo, eff, batch, itemByPR,
			fmt.Sprintf("Candidate %s CI timed out after %d minutes on commit `%s`.", domain.FormatCandidateRef(batch.ID), eff.CITimeoutMin, shortSHA(batch.BatchHeadSHA)),
			batch.LastCIURL)
		return
	}

	var eval CheckEvaluation
	var err error
	if e.usesVerifiedFastForward(eff) || len(batch.MemberPRs) == 1 {
		eval, err = evaluateVerifiedChecks(ctx, e.forge, owner, repo, batch.BaseBranch, batch.BatchHeadSHA, batch.BatchPRNumber, batch.StateEnteredAt, eff, now)
	} else {
		eval, err = EvaluateChecks(ctx, e.forge, owner, repo, batch.BaseBranch, batch.BatchHeadSHA, batch.StateEnteredAt, eff, now)
	}
	if err != nil {
		batch.CIObservation = observeChecks(batch.CIObservation, CheckEvaluation{}, batch.BatchHeadSHA, batch.BaseSHA, batch.StateEnteredAt, now)
		_ = e.store.UpdateBatch(ctx, batch)
		e.logger.Warn("evaluate batch checks failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
		return
	}
	batch.CIObservation = observeChecks(batch.CIObservation, eval, batch.BatchHeadSHA, batch.BaseSHA, batch.StateEnteredAt, now)
	batch.LastCISummary = eval.Summary
	if eval.URL != "" {
		batch.LastCIURL = eval.URL
	}
	batch.UpdatedAt = now
	_ = e.store.UpdateBatch(ctx, batch)

	// Mirror CI summary/URL onto member queue items for dashboard visibility.
	for _, prNum := range batch.MemberPRs {
		if it, ok := itemByPR[prNum]; ok {
			it.LastCISummary = fmt.Sprintf("[%s] %s", domain.FormatCandidateRef(batch.ID), eval.Summary)
			if eval.URL != "" {
				it.LastCIURL = eval.URL
			}
			it.UpdatedAt = now
			_ = e.store.UpdateQueueItem(ctx, it)
			itemByPR[prNum] = it
		}
	}

	switch eval.Outcome {
	case ChecksPending:
		return
	case ChecksFailed, ChecksMissing:
		e.fallbackBatch(ctx, owner, repo, eff, batch, itemByPR, eval.Summary, eval.URL)
		return
	case ChecksPassed:
		batch.State = domain.BatchMerging
		batch.UpdatedAt = now
		if err := e.store.UpdateBatch(ctx, batch); err != nil {
			e.logger.Warn("persist candidate merge intent failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
			return
		}
		for _, prNum := range batch.MemberPRs {
			if it, ok := itemByPR[prNum]; ok {
				if !e.transition(ctx, &it, domain.StateMerging, domain.QueueEventBatchCIPassed, fmt.Sprintf("Candidate %s passed CI: %s", domain.FormatCandidateRef(batch.ID), eval.Summary)) {
					return
				}
				itemByPR[prNum] = it
			}
		}
		e.mergeActiveBatch(ctx, owner, repo, repoInfo, eff, batch, itemByPR)
	}
}

func (e *Engine) mergeActiveBatch(
	ctx context.Context,
	owner, repo string,
	repoInfo forge.Repository,
	eff domain.EffectivePolicy,
	batch domain.QueueBatch,
	itemByPR map[int]domain.QueueItem,
) {
	if eff.DryRun {
		return
	}
	if e.usesVerifiedFastForward(eff) || len(batch.MemberPRs) == 1 {
		eval, err := evaluateVerifiedChecks(ctx, e.forge, owner, repo, batch.BaseBranch, batch.BatchHeadSHA, batch.BatchPRNumber, batch.StateEnteredAt, eff, e.now())
		if err != nil {
			e.logger.Warn("recheck candidate Actions jobs failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
			if batch.LastError == "" {
				e.waitForCandidateCheck(ctx, batch)
			}
			return
		}
		if eval.Outcome != ChecksPassed {
			if batch.LastError == "" {
				if eval.Outcome == ChecksFailed || eval.Outcome == ChecksMissing {
					e.fallbackBatch(ctx, owner, repo, eff, batch, itemByPR, eval.Summary, eval.URL)
				} else {
					e.waitForCandidateCheck(ctx, batch)
				}
			}
			return
		}
	}

	if !e.confirmBatchCandidate(ctx, owner, repo, repoInfo, eff, batch, itemByPR) {
		return
	}
	hadPendingAttempt := batch.LastError != ""
	if !hadPendingAttempt {
		batch.LastError = "Merge write pending candidate PR readback"
		batch.UpdatedAt = e.now()
		if err := e.store.UpdateBatch(ctx, batch); err != nil {
			e.logger.Warn("persist candidate merge attempt failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
			return
		}
	}
	mergeSHA, err := e.forge.MergePull(ctx, owner, repo, batch.BatchPRNumber, forge.MergeOptions{
		Method:                 "fast-forward-only",
		HeadCommitID:           batch.BatchHeadSHA,
		DeleteBranchAfterMerge: false,
	})
	if err != nil {
		if errors.Is(err, domain.ErrMergeOutcomeUnknown) || hadPendingAttempt {
			e.recordBatchMergeProblem(ctx, batch, err.Error())
			return
		}
		if errors.Is(err, domain.ErrHeadDrift) || errors.Is(err, domain.ErrMergeConflict) {
			e.abortBatch(ctx, owner, repo, batch, itemByPR, fmt.Sprintf("Candidate %s merge conflicted or drifted (%v); rebuilding", domain.FormatCandidateRef(batch.ID), err), false)
			return
		}
		e.fallbackBatch(ctx, owner, repo, eff, batch, itemByPR, fmt.Sprintf("Candidate %s fast-forward merge rejected by Gitea: %v", domain.FormatCandidateRef(batch.ID), err), batch.LastCIURL)
		return
	}

	if !strings.EqualFold(mergeSHA, batch.BatchHeadSHA) {
		e.recordBatchMergeProblem(ctx, batch, "Fast-forward did not confirm the verified candidate SHA")
		return
	}
	e.finalizeBatch(ctx, owner, repo, repoInfo, eff, batch, itemByPR)
}

// Return to the original verification deadline if checks change before any merge write.
func (e *Engine) waitForCandidateCheck(ctx context.Context, batch domain.QueueBatch) {
	batch.State = domain.BatchWaitingCI
	batch.UpdatedAt = e.now()
	if err := e.store.UpdateBatch(ctx, batch); err != nil {
		e.logger.Warn("wait for candidate checks failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
	}
}

func (e *Engine) confirmBatchCandidate(
	ctx context.Context, owner, repo string, repoInfo forge.Repository,
	eff domain.EffectivePolicy, batch domain.QueueBatch, itemByPR map[int]domain.QueueItem,
) bool {
	pr, err := e.forge.GetPull(ctx, owner, repo, batch.BatchPRNumber)
	if err != nil {
		e.logger.Warn("read candidate PR before merge failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
		return false
	}
	if pr.Merged {
		e.NotifyRepo(owner, repo)
		return false
	}
	if pr.State != "open" || !strings.EqualFold(pr.HeadSHA, batch.BatchHeadSHA) || pr.BaseBranch != batch.BaseBranch {
		if batch.LastError == "" {
			e.abortBatch(ctx, owner, repo, batch, itemByPR, "Candidate PR changed before merge", false)
		} else {
			e.recordBatchMergeProblem(ctx, batch, "Candidate PR changed while prior write remains unconfirmed")
		}
		return false
	}
	for _, number := range batch.MemberPRs {
		it, tracked := itemByPR[number]
		member, err := e.forge.GetPull(ctx, owner, repo, number)
		if err != nil {
			e.logger.Warn("read member PR before merge failed", "repo", batch.RepoFullName, "batch", batch.ID, "pr", number, "error", err)
			return false
		}
		eligible, _ := e.isPREligible(ctx, owner, repo, repoInfo.DefaultBranch, eff, member)
		if !tracked || it.BatchID != batch.ID || member.State != "open" || !eligible ||
			member.BaseBranch != batch.BaseBranch || !strings.EqualFold(member.HeadSHA, it.HeadSHA) ||
			!e.allDepsMerged(ctx, owner, repo, ParseDependsOn(member.Body, member.Number), nil) {
			if batch.LastError == "" {
				if tracked && !strings.EqualFold(member.HeadSHA, it.HeadSHA) {
					e.abortChangedBatchMember(ctx, owner, repo, eff, batch, itemByPR, it, member)
				} else {
					e.abortBatch(ctx, owner, repo, batch, itemByPR, fmt.Sprintf("Member PR #%d changed before candidate merge", number), false)
				}
			}
			return false
		}
	}
	base, err := e.forge.GetBranch(ctx, owner, repo, batch.BaseBranch)
	if err != nil {
		e.logger.Warn("read target before candidate merge failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
		return false
	}
	if !strings.EqualFold(base.CommitID, batch.BaseSHA) {
		if batch.LastError == "" {
			e.abortBatch(ctx, owner, repo, batch, itemByPR, "Base moved during the final CI check", false)
		}
		return false
	}
	return true
}

func (e *Engine) recordBatchMergeProblem(ctx context.Context, batch domain.QueueBatch, reason string) {
	if batch.LastError == reason {
		return
	}
	batch.LastError = reason
	batch.UpdatedAt = e.now()
	if err := e.store.UpdateBatch(ctx, batch); err != nil {
		e.logger.Warn("record pending candidate failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
	}
}

func (e *Engine) finalizeBatch(
	ctx context.Context, owner, repo string, repoInfo forge.Repository,
	eff domain.EffectivePolicy, batch domain.QueueBatch, itemByPR map[int]domain.QueueItem,
) {
	deleteBranch := repoInfo.DefaultDeleteBranch
	switch eff.DeleteBranchAfterMerge {
	case "true":
		deleteBranch = true
	case "false":
		deleteBranch = false
	}
	mergeSHA := batch.BatchHeadSHA
	now := e.now()
	for _, prNum := range batch.MemberPRs {
		commitSHA := batch.MemberCommits[prNum]
		if commitSHA == "" {
			commitSHA = mergeSHA
		}
		pr, err := e.forge.GetPull(ctx, owner, repo, prNum)
		if err != nil {
			e.recordBatchMergeProblem(ctx, batch, fmt.Sprintf("Candidate landed; member PR #%d readback failed: %v", prNum, err))
			return
		}
		it, tracked := itemByPR[prNum]
		if !pr.Merged {
			// Never close an unmerged PR whose head or target changed while the
			// candidate was in flight; its new changes must follow the queue again.
			if !tracked || it.BatchID != batch.ID || !strings.EqualFold(pr.HeadSHA, it.HeadSHA) ||
				pr.BaseBranch != batch.BaseBranch || pr.State != "open" {
				if tracked && it.BatchID == batch.ID {
					it.BatchID = 0
					it.BaseBranch = pr.BaseBranch
					it.HeadSHA = pr.HeadSHA
					if !e.transition(ctx, &it, domain.StateQueued, domain.QueueEventBatchMemberChanged,
						fmt.Sprintf("Candidate %s landed before current member head or target could be confirmed", domain.FormatCandidateRef(batch.ID))) {
						return
					}
				}
				continue
			}
			if len(batch.MemberPRs) == 1 {
				e.recordBatchMergeProblem(ctx, batch, fmt.Sprintf("Candidate landed; Gitea auto-detection pending for member PR #%d", prNum))
				e.scheduleDelayedWake(owner, repo, 3*time.Second)
				return
			}
			if err := e.forge.MarkPullManuallyMerged(ctx, owner, repo, prNum, commitSHA, false); err != nil {
				e.recordBatchMergeProblem(ctx, batch, fmt.Sprintf("Candidate landed; member PR #%d finalization pending: %v", prNum, err))
				return
			}
		}
		if deleteBranch && tracked && it.BatchID == batch.ID && strings.EqualFold(pr.HeadSHA, it.HeadSHA) {
			if memberBranch, ok := batchMemberBranchToDelete(pr, it.HeadBranch, batch.RepoFullName, batch.BaseBranch, repoInfo.DefaultBranch); ok {
				if err := e.forge.DeleteBranch(ctx, owner, repo, memberBranch); err != nil {
					e.logger.Warn("delete merged batch member branch failed", "repo", batch.RepoFullName, "batch", batch.ID, "pr", prNum, "branch", memberBranch, "error", err)
				}
			}
		}
		if tracked && it.BatchID == batch.ID {
			it.ForceSerial = false
			it.MergedByQueue = true
			it.LastError = ""
			if !e.transition(ctx, &it, domain.StateMerged, domain.QueueEventMerged,
				fmt.Sprintf("Merged PR #%d via %s (batch_pr=#%d, sha=%s)", prNum, domain.FormatCandidateRef(batch.ID), batch.BatchPRNumber, shortSHA(commitSHA))) {
				return
			}
			delete(itemByPR, prNum)
		}
	}
	e.deleteCandidateBranch(ctx, owner, repo, batch)

	batch.State = domain.BatchMerged
	batch.CompletedAt = now
	batch.UpdatedAt = now
	batch.LastError = ""
	if err := e.store.UpdateBatch(ctx, batch); err != nil {
		e.logger.Warn("persist reconciled candidate failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
		return
	}
	e.setBisectCap(batch.RepoFullName, batch.BaseBranch, 0)

	_ = e.store.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName: batch.RepoFullName,
		PRNumber:     batch.BatchPRNumber,
		Kind:         string(domain.QueueEventBatchMerged),
		FromState:    string(domain.BatchMerging),
		ToState:      string(domain.BatchMerged),
		HeadSHA:      mergeSHA,
		Message:      fmt.Sprintf("Merged %s (%s) via fast-forward-only (sha=%s)", domain.FormatCandidateRef(batch.ID), formatPRList(batch.MemberPRs), shortSHA(mergeSHA)),
	})
	e.promoteSpeculativeTrain(ctx, owner, repo, batch.BaseBranch, mergeSHA, itemByPR)

	// If more PRs remain queued, optionally cancel intermediate main CI and immediately wake repo.
	remaining, err := e.store.ListOpenQueueItemsByRepo(ctx, batch.RepoFullName)
	if err == nil && len(remaining) > 0 {
		if !e.usesVerifiedFastForward(eff) && len(batch.MemberPRs) != 1 && eff.CancelSupersededMainCI && mergeSHA != "" {
			bgCtx, cancel := context.WithTimeout(e.baseCtx, 45*time.Second)
			go func() {
				defer cancel()
				e.cancelSupersededMainCI(bgCtx, owner, repo, batch.BaseBranch, mergeSHA, batch.BatchPRNumber, eff.SupersededMainWorkflow)
			}()
		}
		e.NotifyRepo(owner, repo)
	}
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
	batch.LastError = reason
	batch.CompletedAt = now
	batch.UpdatedAt = now
	for _, prNum := range batch.MemberPRs {
		if it, ok := itemByPR[prNum]; ok && it.BatchID == batch.ID {
			it.BatchID = 0
			if forceSerial {
				it.ForceSerial = true
			}
			if !e.transition(ctx, &it, domain.StateQueued, domain.QueueEventBatchAborted, reason) {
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
		RepoFullName: batch.RepoFullName,
		PRNumber:     batch.BatchPRNumber,
		Kind:         string(domain.QueueEventBatchAborted),
		Actor:        auth.ActorUsername(ctx),
		FromState:    string(previous),
		ToState:      string(domain.BatchAborted),
		HeadSHA:      batch.BatchHeadSHA,
		Message:      reason,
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
	reason, ciURL string,
) {
	e.abortSpeculativeDescendants(ctx, owner, repo, batch.BaseBranch, batch.TrainPosition, itemByPR,
		fmt.Sprintf("Predecessor %s failed CI; rebuilding speculative train", domain.FormatCandidateRef(batch.ID)))
	e.cleanupBatchRemote(ctx, owner, repo, batch)
	now := e.now()
	batch.State = domain.BatchFallback
	batch.LastError = reason
	batch.CompletedAt = now
	batch.UpdatedAt = now
	if len(batch.MemberPRs) == 1 {
		if it, ok := itemByPR[batch.MemberPRs[0]]; ok && it.BatchID == batch.ID {
			it.BatchID = 0
			if !e.eject(ctx, owner, repo, eff, it, domain.EjectCIFailed, reason, ciURL) {
				return
			}
		}
		if err := e.store.UpdateBatch(ctx, batch); err != nil {
			e.logger.Warn("persist failed single candidate", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
		}
		return
	}
	strategy := eff.EffectiveBatchFallbackStrategy()
	useBisect := strategy == "bisect" && len(batch.MemberPRs) >= 4
	if useBisect {
		half := len(batch.MemberPRs) / 2
		if half < 2 {
			half = 2
		}
		e.setBisectCap(batch.RepoFullName, batch.BaseBranch, half)
	} else {
		e.setBisectCap(batch.RepoFullName, batch.BaseBranch, 0)
	}

	for _, prNum := range batch.MemberPRs {
		it, ok := itemByPR[prNum]
		if !ok || it.BatchID != batch.ID {
			continue
		}
		{
			it.BatchID = 0
			if !useBisect {
				it.ForceSerial = true
			}
			if !e.transition(ctx, &it, domain.StateQueued, domain.QueueEventBatchFallback,
				fmt.Sprintf("Candidate %s failed CI; falling back to %s isolation (%s)", domain.FormatCandidateRef(batch.ID), strategy, reason)) {
				return
			}
			itemByPR[prNum] = it
		}
		if !eff.DryRun {
			modeDesc := "individual serial verification"
			if useBisect {
				modeDesc = fmt.Sprintf("smaller bisect sub-batches (size=%d)", len(batch.MemberPRs)/2)
			}
			comment := fmt.Sprintf("⚠️ **MergeRail Candidate %s Failed** (%s)\n\n- **Reason**: %s", domain.FormatCandidateRef(batch.ID), formatPRList(batch.MemberPRs), reason)
			if publicCIURL := e.publicForgeURL(ciURL); publicCIURL != "" {
				comment += fmt.Sprintf("\n- **Checks**: %s", publicCIURL)
			}
			comment += fmt.Sprintf("\n\nAutomatically falling back to **%s** to isolate the failing PR.", modeDesc)
			_ = e.forge.CreateIssueComment(ctx, owner, repo, prNum, comment)
		}
	}

	if err := e.store.UpdateBatch(ctx, batch); err != nil {
		e.logger.Warn("persist candidate fallback failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
		return
	}
	_ = e.store.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName: batch.RepoFullName,
		PRNumber:     batch.BatchPRNumber,
		Kind:         string(domain.QueueEventBatchFallback),
		FromState:    string(domain.BatchWaitingCI),
		ToState:      string(domain.BatchFallback),
		HeadSHA:      batch.BatchHeadSHA,
		Message:      fmt.Sprintf("Candidate %s (%s) failed (%s); falling back to %s", domain.FormatCandidateRef(batch.ID), formatPRList(batch.MemberPRs), reason, strategy),
	})
	e.notify(
		domain.NotifyEventBatchFallback,
		fmt.Sprintf("Candidate %s in %s fell back to %s (%s)", domain.FormatCandidateRef(batch.ID), batch.RepoFullName, strategy, formatPRList(batch.MemberPRs)),
		map[string]any{
			"repo":       batch.RepoFullName,
			"batch_id":   batch.ID,
			"member_prs": batch.MemberPRs,
			"strategy":   strategy,
			"reason":     reason,
		},
	)
	e.NotifyRepo(owner, repo)
}

// tryStartBatch attempts to build and launch a speculative batch for eligible queued PRs.
// Returns true if batching handled admission (started a batch or intentionally waited for batch_min_wait_sec),
// or false if caller should fall through to normal serial promotion.
func (e *Engine) tryStartBatch(
	ctx context.Context,
	owner, repo string,
	repoInfo forge.Repository,
	eff domain.EffectivePolicy,
	reloaded []domain.QueueItem,
	activeBatches []domain.QueueBatch,
	prByNum map[int]forge.PullRequest,
) bool {
	if !eff.Enabled || eff.Paused || eff.DryRun || !eff.BatchEnabled || e.gitBuilder == nil {
		return false
	}
	fullName := owner + "/" + repo

	// Group QUEUED non-force-serial items by baseBranch, skipping branches with active heads/batches.
	activeBase := make(map[string]bool)
	for _, it := range reloaded {
		if it.State.IsActive() {
			activeBase[it.BaseBranch] = true
		}
	}
	for _, b := range activeBatches {
		activeBase[b.BaseBranch] = true
	}

	byBase := make(map[string][]domain.QueueItem)
	for _, it := range reloaded {
		if it.State != domain.StateQueued || it.ForceSerial || activeBase[it.BaseBranch] {
			continue
		}
		byBase[it.BaseBranch] = append(byBase[it.BaseBranch], it)
	}
	if len(byBase) == 0 {
		return false
	}

	// Pick the base branch with highest-priority head candidate.
	var chosenBase string
	var chosenCandidates []domain.QueueItem
	for base, list := range byBase {
		sort.Slice(list, func(i, j int) bool { return domain.PriorityLess(list[i], list[j]) })
		if chosenBase == "" || domain.PriorityLess(list[0], chosenCandidates[0]) {
			chosenBase = base
			chosenCandidates = list
		}
	}
	now := e.now()
	waitForMembers, shouldWait := e.shouldWaitForBatchMembers(eff, chosenCandidates[0], prByNum, now)
	if len(chosenCandidates) == 1 && !shouldWait {
		return false
	}

	// Verify repository batch prerequisites before holding or building.
	compatible, compatReason, _ := e.checkBatchCompatibility(ctx, owner, repo, repoInfo, chosenBase)
	if !compatible {
		e.logger.Info("batch mode skipped; falling back to serial", "repo", fullName, "base", chosenBase, "reason", compatReason)
		return false
	}

	if len(chosenCandidates) < 2 {
		e.scheduleDelayedWake(owner, repo, waitForMembers+500*time.Millisecond)
		return true
	}

	maxSize := eff.EffectiveBatchMaxSize()
	if bisectCap := e.getBisectCap(fullName, chosenBase); bisectCap >= 2 && bisectCap < maxSize {
		maxSize = bisectCap
	}
	if len(chosenCandidates) > maxSize {
		chosenCandidates = chosenCandidates[:maxSize]
	}

	return e.startCandidate(ctx, owner, repo, eff, chosenCandidates, chosenBase, false)
}

// startCandidate uses the same build, review, and CI lifecycle for combined and
// single-PR candidates. A single-PR candidate is only created after serial admission.
func (e *Engine) startCandidate(
	ctx context.Context, owner, repo string,
	eff domain.EffectivePolicy,
	chosenCandidates []domain.QueueItem,
	chosenBase string,
	single bool,
) bool {
	return e.startCandidateWithOpts(ctx, owner, repo, eff, chosenCandidates, candidateOpts{
		BaseBranch:  chosenBase,
		Single:      single,
		ReserveSlot: !single,
	})
}

func (e *Engine) startCandidateWithOpts(
	ctx context.Context, owner, repo string,
	eff domain.EffectivePolicy,
	chosenCandidates []domain.QueueItem,
	opts candidateOpts,
) bool {
	fullName := owner + "/" + repo
	chosenBase := opts.BaseBranch
	now := e.now()
	baseSHA := opts.BaseSHA
	if baseSHA == "" {
		baseBranchInfo, err := e.forge.GetBranch(ctx, owner, repo, chosenBase)
		if err != nil {
			e.logger.Warn("fetch base branch for batch build failed", "repo", fullName, "base", chosenBase, "error", err)
			return false
		}
		baseSHA = baseBranchInfo.CommitID
	}

	reservation := domain.QueueBatch{
		RepoFullName:   fullName,
		BaseBranch:     chosenBase,
		BaseSHA:        baseSHA,
		ParentBatchID:  opts.ParentBatchID,
		TrainPosition:  opts.TrainPosition,
		State:          domain.BatchBuilding,
		MemberPRs:      extractPRNumbers(chosenCandidates),
		CreatedAt:      now,
		StateEnteredAt: now,
		UpdatedAt:      now,
	}
	var batchRow domain.QueueBatch
	persist := func() bool {
		var createErr error
		batchRow, createErr = e.store.CreateBatch(ctx, reservation)
		if createErr != nil {
			e.logger.Warn("create batch record failed", "repo", fullName, "error", createErr)
			return false
		}
		return true
	}
	if !opts.ReserveSlot {
		if !persist() {
			return false
		}
	} else if !e.reserveRunnerSlot(ctx, fullName, persist) {
		return opts.TrainPosition == 0
	}

	batchBranch := fmt.Sprintf("%s%d", batchBranchPrefix, batchRow.ID)
	batchRow.BatchBranch = batchBranch
	if err := e.store.UpdateBatch(ctx, batchRow); err != nil {
		e.logger.Warn("persist candidate identity failed", "repo", fullName, "batch", batchRow.ID, "error", err)
		return true
	}
	commitStyle := eff.EffectiveBatchCommitStyle()
	if opts.Single || opts.TrainPosition > 0 {
		commitStyle = "merge"
	}
	botLogin := "merge-queue-bot"
	if u, ok := e.BotUser(); ok && u.Login != "" {
		botLogin = u.Login
	}
	inputs := make([]gitops.BatchPRInput, 0, len(chosenCandidates))
	candByPR := make(map[int]domain.QueueItem, len(chosenCandidates))
	for _, c := range chosenCandidates {
		candByPR[c.PRNumber] = c
		inputs = append(inputs, gitops.BatchPRInput{
			PRNumber:   c.PRNumber,
			BaseBranch: chosenBase,
			HeadBranch: c.HeadBranch,
			HeadSHA:    c.HeadSHA,
			Title:      c.Title,
		})
	}

	persistCandidate := func(result gitops.BuildBatchResult) error {
		candidate := batchRow
		candidate.BatchHeadSHA = result.BatchHeadSHA
		candidate.MemberPRs = make([]int, 0, len(result.Included))
		candidate.MemberCommits = make(map[int]string, len(result.Included))
		for _, member := range result.Included {
			candidate.MemberPRs = append(candidate.MemberPRs, member.PRNumber)
			candidate.MemberCommits[member.PRNumber] = member.CommitSHA
		}
		candidate.UpdatedAt = e.now()
		if err := e.store.UpdateBatch(ctx, candidate); err != nil {
			return err
		}
		batchRow = candidate
		return nil
	}
	candidateKind := deriveCandidateKind(opts, len(chosenCandidates))
	buildRes, err := e.gitBuilder.BuildBatchBranch(ctx, gitops.BuildBatchRequest{
		Owner:                  owner,
		Repo:                   repo,
		BaseBranch:             chosenBase,
		BaseRef:                opts.BaseRef,
		BaseSHA:                baseSHA,
		BatchBranch:            batchBranch,
		CommitStyle:            commitStyle,
		SingleCandidate:        opts.Single || opts.TrainPosition > 0,
		AllowBaseConflictDefer: opts.AllowBaseConflictDefer,
		AuthorName:             botLogin,
		AuthorEmail:            botLogin + "@noreply.localhost",
		Items:                  inputs,
		MessageFor:             buildCandidateCommitMessageFunc(eff, batchRow.ID, candidateKind, chosenBase),
		BeforePush:             persistCandidate,
	})
	if err != nil {
		if batchRow.BatchHeadSHA != "" {
			e.recordBatchMergeProblem(ctx, batchRow, fmt.Sprintf("Candidate push outcome unconfirmed: %v", err))
			e.scheduleDelayedWake(owner, repo, 5*time.Second)
			return true
		}
		e.logger.Warn("git batch build failed; falling back to serial", "repo", fullName, "batch", batchRow.ID, "error", err)
		return !e.finishBatchAbort(ctx, owner, repo, batchRow, candByPR, err.Error(), false)
	}

	// Immediately eject ONLY direct base-conflicting PRs; defer inter-PR conflicts safely in queue.
	for _, conf := range buildRes.Conflicted {
		if it, ok := candByPR[conf.PRNumber]; ok {
			_ = e.store.AppendEvent(ctx, domain.AuditEvent{
				RepoFullName: fullName,
				PRNumber:     conf.PRNumber,
				Kind:         string(domain.QueueEventBatchConflictEjected),
				HeadSHA:      conf.HeadSHA,
				Message:      fmt.Sprintf("Ejected PR #%d during %s construction due to Git conflict: %s", conf.PRNumber, domain.FormatCandidateRef(batchRow.ID), conf.Reason),
			})
			e.eject(ctx, owner, repo, eff, it, domain.EjectConflict,
				fmt.Sprintf("Merge conflict during %s against `%s`: %s. Please rebase/merge `%s` locally.", domain.FormatCandidateRef(batchRow.ID), chosenBase, conf.Reason, chosenBase), "")
		}
	}
	if len(buildRes.Deferred) > 0 {
		e.recordDeferredMembers(ctx, fullName, chosenBase, baseSHA, batchRow.ID, buildRes.Deferred)
	}

	minIncluded := 2
	if opts.Single || opts.TrainPosition > 0 {
		minIncluded = 1
	}
	if len(buildRes.Included) < minIncluded {
		if opts.TrainPosition > 0 {
			_ = e.finishBatchAbort(ctx, owner, repo, batchRow, candByPR, "not enough non-conflicting PRs for speculative slot", false)
			return false
		}
		return !e.finishBatchAbort(ctx, owner, repo, batchRow, candByPR, "not enough non-conflicting PRs for this candidate", false)
	}

	// Ensure internal mq:batch label exists and open ephemeral Batch PR to trigger pull_request CI natively.
	batchLabelID := e.ensureLabelID(ctx, owner, repo, batchInternalLabel, "#5319e7", "Internal ephemeral merge-queue batch PR")
	var labelIDs []int64
	if batchLabelID > 0 {
		labelIDs = []int64{batchLabelID}
	}
	if batchRow.BatchHeadSHA == "" {
		if err := persistCandidate(buildRes); err != nil {
			e.logger.Warn("persist tested candidate head failed", "repo", fullName, "batch", batchRow.ID, "error", err)
			return true
		}
	}
	includedPRs := batchRow.MemberPRs
	finalKind := deriveCandidateKind(opts, len(buildRes.Included))
	prTitle, prBody := buildCandidatePRTitleAndBody(eff, batchRow, finalKind, chosenBase, baseSHA, buildRes.Included, candByPR)
	batchPR, err := e.forge.CreatePull(ctx, owner, repo, prTitle, prBody, batchBranch, chosenBase, labelIDs)
	if err != nil {
		// Keep BUILDING so the next reconciliation can locate a PR whose
		// create request was applied but whose response was interrupted.
		e.logger.Warn("create ephemeral candidate PR failed", "repo", fullName, "batch", batchRow.ID, "error", err)
		e.recordBatchMergeProblem(ctx, batchRow, fmt.Sprintf("Candidate PR creation outcome unconfirmed: %v", err))
		e.scheduleDelayedWake(owner, repo, 5*time.Second)
		return true
	}

	startedAt := e.now()
	batchRow.BatchBranch = batchBranch
	batchRow.BatchPRNumber = batchPR.Number
	batchRow.BatchPRURL = batchPR.HTMLURL
	batchRow.BatchHeadSHA = buildRes.BatchHeadSHA
	batchRow.State = domain.BatchWaitingCI
	batchRow.MemberPRs = includedPRs
	batchRow.LastError = ""
	batchRow.StateEnteredAt = startedAt
	batchRow.UpdatedAt = startedAt
	if err := e.store.UpdateBatch(ctx, batchRow); err != nil {
		e.logger.Warn("persist created candidate PR failed", "repo", fullName, "batch", batchRow.ID, "error", err)
		return true
	}

	for _, prNum := range includedPRs {
		if it, ok := candByPR[prNum]; ok {
			it.BatchID = batchRow.ID
			it.BaseSHA = baseSHA
			if it.PromotedAt.IsZero() {
				it.PromotedAt = startedAt
			}
			it.CIStartedAt = startedAt
			it.LastCISummary = fmt.Sprintf("[%s] Waiting for batch PR #%d CI", domain.FormatCandidateRef(batchRow.ID), batchPR.Number)
			it.LastCIURL = batchPR.HTMLURL
			e.transition(ctx, &it, domain.StateWaitingCI, domain.QueueEventBatchCreated,
				fmt.Sprintf("Included in %s (PR #%d @ %s)", domain.FormatCandidateRef(batchRow.ID), batchPR.Number, shortSHA(buildRes.BatchHeadSHA)))
		}
	}

	_ = e.store.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName: fullName,
		PRNumber:     batchPR.Number,
		Kind:         string(domain.QueueEventBatchCreated),
		FromState:    string(domain.BatchBuilding),
		ToState:      string(domain.BatchWaitingCI),
		HeadSHA:      buildRes.BatchHeadSHA,
		Message:      fmt.Sprintf("Created %s (%s) via PR #%d on %s", domain.FormatCandidateRef(batchRow.ID), formatPRList(includedPRs), batchPR.Number, batchBranch),
	})
	return true
}
