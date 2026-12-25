package scheduler

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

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
	if !e.recheckCandidateBeforeMerge(ctx, owner, repo, eff, batch, itemByPR) {
		return
	}
	if !e.confirmBatchCandidate(ctx, owner, repo, repoInfo, eff, batch, itemByPR) {
		return
	}
	hadPendingAttempt := batch.LastError != ""
	if !hadPendingAttempt && !e.recordPendingBatchMergeIntent(ctx, &batch) {
		return
	}
	mergeSHA, err := e.forge.MergePull(ctx, owner, repo, batch.BatchPRNumber, forge.MergeOptions{
		Method:                 "fast-forward-only",
		HeadCommitID:           batch.BatchHeadSHA,
		DeleteBranchAfterMerge: false,
	})
	if err != nil {
		e.handleBatchMergeError(ctx, owner, repo, eff, batch, itemByPR, hadPendingAttempt, err)
		return
	}
	if !strings.EqualFold(mergeSHA, batch.BatchHeadSHA) {
		e.recordBatchMergeProblem(ctx, batch, "Fast-forward did not confirm the verified candidate SHA")
		return
	}
	e.finalizeBatch(ctx, owner, repo, repoInfo, eff, batch, itemByPR)
}

func (e *Engine) recheckCandidateBeforeMerge(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
	batch domain.QueueBatch,
	itemByPR map[int]domain.QueueItem,
) bool {
	if !e.usesVerifiedFastForward(eff) && len(batch.MemberPRs) != 1 {
		return true
	}
	eval, err := evaluateVerifiedChecks(ctx, e.forge, owner, repo, batch.BaseBranch, batch.BatchHeadSHA, batch.BatchPRNumber, batch.StateEnteredAt, eff, e.now())
	if err != nil {
		e.logger.Warn("recheck candidate Actions jobs failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
		if batch.LastError == "" {
			e.waitForCandidateCheck(ctx, batch)
		}
		return false
	}
	if eval.Outcome == ChecksPassed {
		return true
	}
	if batch.LastError != "" {
		return false
	}
	switch eval.Outcome {
	case ChecksFailed:
		e.fallbackBatch(ctx, owner, repo, eff, batch, itemByPR, domain.EjectCIFailed, eval.Summary, eval.URL)
	case ChecksMissing:
		e.fallbackBatch(ctx, owner, repo, eff, batch, itemByPR, domain.EjectCIMissing, eval.Summary, eval.URL)
	default:
		e.waitForCandidateCheck(ctx, batch)
	}
	return false
}

func (e *Engine) recordPendingBatchMergeIntent(ctx context.Context, batch *domain.QueueBatch) bool {
	setBatchLastError(batch, "Merge write pending candidate PR readback", "queue_err.merge_write_pending_candidate_readback", nil)
	batch.UpdatedAt = e.now()
	if err := e.store.UpdateBatch(ctx, *batch); err != nil {
		e.logger.Warn("persist candidate merge attempt failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
		return false
	}
	return true
}

func (e *Engine) handleBatchMergeError(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
	batch domain.QueueBatch,
	itemByPR map[int]domain.QueueItem,
	hadPendingAttempt bool,
	err error,
) {
	if errors.Is(err, domain.ErrMergeOutcomeUnknown) || hadPendingAttempt {
		e.recordBatchMergeProblem(ctx, batch, err.Error())
		return
	}
	if errors.Is(err, domain.ErrHeadDrift) || errors.Is(err, domain.ErrMergeConflict) {
		e.abortBatch(ctx, owner, repo, batch, itemByPR, fmt.Sprintf("Candidate %s merge conflicted or drifted (%v); rebuilding", domain.FormatCandidateRef(batch.ID), err), false)
		return
	}
	e.fallbackBatch(ctx, owner, repo, eff, batch, itemByPR, domain.EjectCIFailed, fmt.Sprintf("Candidate %s fast-forward merge rejected by Gitea: %v", domain.FormatCandidateRef(batch.ID), err), batch.LastCIURL)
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
		e.abortOrRecordPendingBatch(ctx, owner, repo, batch, itemByPR,
			"Candidate PR changed before merge",
			"Candidate PR changed while prior write remains unconfirmed")
		return false
	}
	for _, number := range batch.MemberPRs {
		if !e.confirmBatchMemberPR(ctx, owner, repo, repoInfo, eff, batch, itemByPR, number) {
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

func (e *Engine) confirmBatchMemberPR(
	ctx context.Context, owner, repo string, repoInfo forge.Repository,
	eff domain.EffectivePolicy, batch domain.QueueBatch, itemByPR map[int]domain.QueueItem,
	number int,
) bool {
	it, tracked := itemByPR[number]
	member, err := e.forge.GetPull(ctx, owner, repo, number)
	if err != nil {
		e.logger.Warn("read member PR before merge failed", "repo", batch.RepoFullName, "batch", batch.ID, "pr", number, "error", err)
		return false
	}
	eligible, _ := e.isPREligible(ctx, owner, repo, repoInfo.DefaultBranch, eff, member)
	deps := ParseDependsOn(member.Body, member.Number)
	depsOK := e.allDepsMerged(ctx, owner, repo, deps, nil)
	stillValid := tracked && it.BatchID == batch.ID && member.State == "open" && eligible &&
		member.BaseBranch == batch.BaseBranch && strings.EqualFold(member.HeadSHA, it.HeadSHA) &&
		depsOK
	if stillValid {
		return true
	}
	if batch.LastError != "" {
		return false
	}
	if tracked && !strings.EqualFold(member.HeadSHA, it.HeadSHA) {
		e.abortChangedBatchMember(ctx, owner, repo, eff, batch, itemByPR, it, member)
		return false
	}
	aborted := e.abortBatch(ctx, owner, repo, batch, itemByPR, fmt.Sprintf("Member PR #%d changed before candidate merge", number), false)
	if aborted && tracked && !depsOK {
		if updated, ok := itemByPR[number]; ok && updated.State == domain.StateQueued {
			updated.DependsOn = deps
			e.transitionLocalized(ctx, &updated, domain.StateWaitingDep, domain.QueueEventDependenciesChanged,
				"PR dependencies changed; waiting for Depends-On pull requests", "event_msg.dependencies_changed", nil)
			itemByPR[number] = updated
		}
	}
	return false
}

func (e *Engine) recordBatchMergeProblem(ctx context.Context, batch domain.QueueBatch, reason string) {
	if batch.LastError == reason && batch.LastErrorKey == "queue_err.raw_detail" {
		return
	}
	setBatchLastError(&batch, reason, "queue_err.raw_detail", rawDetailParams(reason))
	batch.UpdatedAt = e.now()
	if err := e.store.UpdateBatch(ctx, batch); err != nil {
		e.logger.Warn("record pending candidate failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
	}
}
