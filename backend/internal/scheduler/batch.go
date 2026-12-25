package scheduler

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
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

func evaluateBatchCompatibilityDetails(repoInfo forge.Repository, bps []forge.BranchProtection, baseBranch, batchCommitStyle string) (bool, string, string, map[string]string, int) {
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
		return false,
			fmt.Sprintf("branch protection requires %d approval(s); ephemeral batch PR cannot self-approve", maxApprovals),
			domain.BatchIncompatApprovalsRequired,
			map[string]string{"count": strconv.Itoa(maxApprovals)},
			maxApprovals
	}
	if !repoInfo.AllowFastForwardOnlyMerge {
		return false, "repository has allow_fast_forward_only_merge disabled", domain.BatchIncompatFastForwardDisabled, nil, maxApprovals
	}
	if strings.EqualFold(strings.TrimSpace(batchCommitStyle), "squash") {
		if !repoInfo.AllowManualMerge {
			return false, "repository has allow_manual_merge disabled (required for squash batch_commit_style)", domain.BatchIncompatManualMergeDisabled, nil, maxApprovals
		}
		return true, "", "", nil, maxApprovals
	}
	if !repoInfo.AllowManualMerge && !repoInfo.AutodetectManualMerge {
		return false, "repository has allow_manual_merge and autodetect_manual_merge disabled", domain.BatchIncompatManualMergeDisabled, nil, maxApprovals
	}
	return true, "", "", nil, maxApprovals
}

func evaluateBatchCompatibility(repoInfo forge.Repository, bps []forge.BranchProtection, baseBranch, batchCommitStyle string) (bool, string, int) {
	ok, reason, _, _, maxApprovals := evaluateBatchCompatibilityDetails(repoInfo, bps, baseBranch, batchCommitStyle)
	return ok, reason, maxApprovals
}

func (e *Engine) checkBatchCompatibility(ctx context.Context, owner, repo string, repoInfo forge.Repository, baseBranch, batchCommitStyle string) (bool, string, int) {
	bps, err := e.forge.ListBranchProtections(ctx, owner, repo)
	if err != nil {
		// If branch protections cannot be read, treat as incompatible rather than risking stuck batch PRs.
		return false, fmt.Sprintf("unable to verify branch protections: %v", err), 0
	}
	return evaluateBatchCompatibility(repoInfo, bps, baseBranch, batchCommitStyle)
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
	e.advanceTrailingBatches(ctx, owner, repo, repoInfo, eff, prByNum, itemByPR)
	return true
}

func (e *Engine) advanceTrailingBatches(
	ctx context.Context,
	owner, repo string,
	repoInfo forge.Repository,
	eff domain.EffectivePolicy,
	prByNum map[int]forge.PullRequest,
	itemByPR map[int]domain.QueueItem,
) {
	fullName := owner + "/" + repo
	freshBatches, err := e.store.ListActiveBatchesByRepo(ctx, fullName)
	if err != nil || len(freshBatches) == 0 {
		return
	}
	if freshItems, err := e.store.ListOpenQueueItemsByRepo(ctx, fullName); err == nil {
		itemByPR = make(map[int]domain.QueueItem, len(freshItems))
		for _, it := range freshItems {
			itemByPR[it.PRNumber] = it
		}
	}
	freshByBranch, branchOrder := groupBatchesByBranch(freshBatches)
	for _, base := range branchOrder {
		branchList := freshByBranch[base]
		for _, batch := range branchList {
			if batch.TrainPosition <= 0 {
				continue
			}
			if batch.CandidateKind == domain.CandidateKindBisect {
				e.advanceParallelBisectBatch(ctx, owner, repo, repoInfo, eff, batch, branchList, prByNum, itemByPR)
				continue
			}
			if e.advanceTrailingBatch(ctx, owner, repo, eff, batch, branchList, prByNum, itemByPR) {
				break
			}
		}
	}
}

func groupBatchesByBranch(batches []domain.QueueBatch) (map[string][]domain.QueueBatch, []string) {
	byBranch := make(map[string][]domain.QueueBatch)
	var order []string
	for _, b := range batches {
		if _, seen := byBranch[b.BaseBranch]; !seen {
			order = append(order, b.BaseBranch)
		}
		byBranch[b.BaseBranch] = append(byBranch[b.BaseBranch], b)
	}
	return byBranch, order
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
		if !e.reconcileMergingBatchPR(ctx, owner, repo, repoInfo, eff, batch, baseBranch, itemByPR) {
			return
		}
	}
	if batch.BaseSHA != "" && !strings.EqualFold(baseBranch.CommitID, batch.BaseSHA) {
		e.abortBatch(ctx, owner, repo, batch, itemByPR, fmt.Sprintf("Base branch %s advanced externally to %s; rebuilding batch", batch.BaseBranch, shortSHA(baseBranch.CommitID)), false)
		return
	}
	if !e.verifyBatchMembersActive(ctx, owner, repo, eff, batch, prByNum, itemByPR) {
		return
	}

	switch batch.State {
	case domain.BatchWaitingCI:
		e.stepBatchWaitingCI(ctx, owner, repo, repoInfo, eff, batch, itemByPR)
	case domain.BatchMerging:
		e.mergeActiveBatch(ctx, owner, repo, repoInfo, eff, batch, itemByPR)
	}
}

func (e *Engine) reconcileMergingBatchPR(
	ctx context.Context,
	owner, repo string,
	repoInfo forge.Repository,
	eff domain.EffectivePolicy,
	batch domain.QueueBatch,
	baseBranch forge.Branch,
	itemByPR map[int]domain.QueueItem,
) bool {
	pr, err := e.forge.GetPull(ctx, owner, repo, batch.BatchPRNumber)
	if err != nil {
		e.logger.Warn("read pending candidate merge failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
		return false
	}
	if pr.Merged {
		e.handleAlreadyMergedCandidatePR(ctx, owner, repo, repoInfo, eff, batch, pr, itemByPR)
		return false
	}
	if eff.DryRun {
		return false
	}
	if pr.State != "open" {
		e.abortOrRecordPendingBatch(ctx, owner, repo, batch, itemByPR,
			"Candidate PR closed before merging",
			"Candidate PR closed while the prior merge write is unconfirmed; verify its target and merge SHA")
		return false
	}
	if !strings.EqualFold(baseBranch.CommitID, batch.BaseSHA) && batch.LastError != "" {
		e.recordBatchMergeProblem(ctx, batch, "Base moved after merge intent; waiting for candidate PR readback")
		return false
	}
	if !strings.EqualFold(pr.HeadSHA, batch.BatchHeadSHA) || pr.BaseBranch != batch.BaseBranch {
		e.abortOrRecordPendingBatch(ctx, owner, repo, batch, itemByPR,
			"Candidate PR head or target changed",
			"Candidate PR head or target changed while merge write is unconfirmed")
		return false
	}
	return true
}

func (e *Engine) handleAlreadyMergedCandidatePR(
	ctx context.Context,
	owner, repo string,
	repoInfo forge.Repository,
	eff domain.EffectivePolicy,
	batch domain.QueueBatch,
	pr forge.PullRequest,
	itemByPR map[int]domain.QueueItem,
) {
	if !strings.EqualFold(pr.MergeCommitSHA, batch.BatchHeadSHA) || pr.BaseBranch != batch.BaseBranch {
		e.recordBatchMergeProblem(ctx, batch, "Merged candidate does not match verified SHA and target")
		return
	}
	if eff.DryRun {
		e.recordBatchMergeProblem(ctx, batch, "Candidate merged; member finalization is paused during dry-run")
		return
	}
	e.finalizeBatch(ctx, owner, repo, repoInfo, eff, batch, itemByPR)
}

func (e *Engine) abortOrRecordPendingBatch(
	ctx context.Context,
	owner, repo string,
	batch domain.QueueBatch,
	itemByPR map[int]domain.QueueItem,
	abortReason, pendingReason string,
) {
	if batch.LastError == "" {
		e.abortBatch(ctx, owner, repo, batch, itemByPR, abortReason, false)
		return
	}
	e.recordBatchMergeProblem(ctx, batch, pendingReason)
}

func (e *Engine) verifyBatchMembersActive(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
	batch domain.QueueBatch,
	prByNum map[int]forge.PullRequest,
	itemByPR map[int]domain.QueueItem,
) bool {
	for _, prNum := range batch.MemberPRs {
		it, tracked := itemByPR[prNum]
		pr, open := prByNum[prNum]
		if !tracked || !open || pr.BaseBranch != batch.BaseBranch || it.BatchID != batch.ID {
			if batch.State == domain.BatchMerging && batch.LastError != "" {
				e.recordBatchMergeProblem(ctx, batch, fmt.Sprintf("Member PR #%d left the queue while the candidate merge write is unconfirmed", prNum))
				return false
			}
			e.abortBatch(ctx, owner, repo, batch, itemByPR, fmt.Sprintf("Member PR #%d left queue while %s was active; rebuilding batch", prNum, domain.FormatCandidateRef(batch.ID)), false)
			return false
		}
		if !strings.EqualFold(pr.HeadSHA, it.HeadSHA) {
			if batch.State == domain.BatchMerging && batch.LastError != "" {
				e.recordBatchMergeProblem(ctx, batch, fmt.Sprintf("Member PR #%d changed while the candidate merge write is unconfirmed", prNum))
				return false
			}
			e.abortChangedBatchMember(ctx, owner, repo, eff, batch, itemByPR, it, pr)
			return false
		}
	}
	return true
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
	if eff.CIQueueWaitTimeoutMin <= 0 && now.Sub(batch.StateEnteredAt) >= time.Duration(eff.CITimeoutMin)*time.Minute {
		e.fallbackBatch(ctx, owner, repo, eff, batch, itemByPR, domain.EjectCITimeout,
			fmt.Sprintf("Candidate %s CI timed out after %d minutes on commit `%s`.", domain.FormatCandidateRef(batch.ID), eff.CITimeoutMin, shortSHA(batch.BatchHeadSHA)),
			batch.LastCIURL)
		return
	}

	eval, err := e.evaluateBatchChecks(ctx, owner, repo, eff, batch, now)
	if err != nil {
		batch.CIObservation = observeChecks(batch.CIObservation, CheckEvaluation{}, batch.BatchHeadSHA, batch.BaseSHA, batch.StateEnteredAt, now)
		_ = e.store.UpdateBatch(ctx, batch)
		e.logger.Warn("evaluate batch checks failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
		return
	}
	verifiedOnly := e.usesVerifiedBatchChecks(eff, batch)
	eval, retried := e.applyJobResilience(ctx, owner, repo, batch.BaseBranch, batch.BatchHeadSHA, batch.BatchPRNumber, verifiedOnly, batch.StateEnteredAt, eff, eval, now)
	if retried {
		batch.StateEnteredAt = now
	}
	batch.CIObservation = observeChecks(batch.CIObservation, eval, batch.BatchHeadSHA, batch.BaseSHA, batch.StateEnteredAt, now)
	batch.LastCISummary = eval.Summary
	batch.LastCISummaryKey = eval.SummaryKey
	batch.LastCISummaryParams = domain.CloneMessageParams(eval.SummaryParams)
	if eval.URL != "" {
		batch.LastCIURL = eval.URL
	}
	batch.UpdatedAt = now
	_ = e.store.UpdateBatch(ctx, batch)
	e.mirrorBatchCISummary(ctx, batch, eval, itemByPR, now)

	switch eval.Outcome {
	case ChecksPending:
		if eff.CIQueueWaitTimeoutMin > 0 {
			label := fmt.Sprintf("Candidate %s (`%s`)", domain.FormatCandidateRef(batch.ID), shortSHA(batch.BatchHeadSHA))
			if timedOut, msg := checkSplitCITimeout(eval, batch.StateEnteredAt, now, eff, label); timedOut {
				e.fallbackBatch(ctx, owner, repo, eff, batch, itemByPR, domain.EjectCITimeout, msg, batch.LastCIURL)
			}
		}
		return
	case ChecksFailed:
		e.fallbackBatch(ctx, owner, repo, eff, batch, itemByPR, domain.EjectCIFailed, eval.Summary, eval.URL)
	case ChecksMissing:
		e.fallbackBatch(ctx, owner, repo, eff, batch, itemByPR, domain.EjectCIMissing, eval.Summary, eval.URL)
	case ChecksPassed:
		e.transitionBatchToMerging(ctx, owner, repo, repoInfo, eff, batch, eval.Summary, itemByPR, now)
	}
}

func (e *Engine) evaluateBatchChecks(ctx context.Context, owner, repo string, eff domain.EffectivePolicy, batch domain.QueueBatch, now time.Time) (CheckEvaluation, error) {
	if e.usesVerifiedBatchChecks(eff, batch) {
		return evaluateVerifiedChecks(ctx, e.forge, owner, repo, batch.BaseBranch, batch.BatchHeadSHA, batch.BatchPRNumber, batch.StateEnteredAt, eff, now)
	}
	return EvaluateChecks(ctx, e.forge, owner, repo, batch.BaseBranch, batch.BatchHeadSHA, batch.StateEnteredAt, eff, now)
}

func (e *Engine) mirrorBatchCISummary(ctx context.Context, batch domain.QueueBatch, eval CheckEvaluation, itemByPR map[int]domain.QueueItem, now time.Time) {
	ref := domain.FormatCandidateRef(batch.ID)
	for _, prNum := range batch.MemberPRs {
		it, ok := itemByPR[prNum]
		if !ok {
			continue
		}
		it.LastCISummary = fmt.Sprintf("[%s] %s", ref, eval.Summary)
		if eval.SummaryKey != "" {
			it.LastCISummaryKey = "ci.prefixed_summary"
			it.LastCISummaryParams = map[string]string{
				"ref":         ref,
				"summary_key": eval.SummaryKey,
				"summary":     eval.Summary,
			}
			for k, v := range eval.SummaryParams {
				it.LastCISummaryParams[k] = v
			}
		} else {
			it.LastCISummaryKey = ""
			it.LastCISummaryParams = nil
		}
		if eval.URL != "" {
			it.LastCIURL = eval.URL
		}
		it.UpdatedAt = now
		_ = e.store.UpdateQueueItem(ctx, it)
		itemByPR[prNum] = it
	}
}

func (e *Engine) transitionBatchToMerging(
	ctx context.Context,
	owner, repo string,
	repoInfo forge.Repository,
	eff domain.EffectivePolicy,
	batch domain.QueueBatch,
	summary string,
	itemByPR map[int]domain.QueueItem,
	now time.Time,
) {
	batch.State = domain.BatchMerging
	batch.UpdatedAt = now
	if err := e.store.UpdateBatch(ctx, batch); err != nil {
		e.logger.Warn("persist candidate merge intent failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
		return
	}
	for _, prNum := range batch.MemberPRs {
		if it, ok := itemByPR[prNum]; ok {
			if !e.transitionLocalized(ctx, &it, domain.StateMerging, domain.QueueEventBatchCIPassed,
				fmt.Sprintf("Candidate %s passed CI: %s", domain.FormatCandidateRef(batch.ID), summary),
				"event_msg.batch_ci_passed", map[string]string{"ref": domain.FormatCandidateRef(batch.ID), "summary": summary}) {
				return
			}
			itemByPR[prNum] = it
		}
	}
	e.mergeActiveBatch(ctx, owner, repo, repoInfo, eff, batch, itemByPR)
}
