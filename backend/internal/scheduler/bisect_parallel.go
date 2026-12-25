package scheduler

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

type serialBisectMeta struct {
	parentID string
	depth    int
}

func (e *Engine) getSerialBisectMeta(fullName, baseBranch string) (serialBisectMeta, bool) {
	ts := e.ensureTrainState()
	key := strings.ToLower(fullName) + "\x00" + baseBranch
	ts.mu.Lock()
	defer ts.mu.Unlock()
	m, ok := ts.bisectMeta[key]
	return m, ok
}

func (e *Engine) setSerialBisectMeta(fullName, baseBranch string, meta *serialBisectMeta) {
	ts := e.ensureTrainState()
	key := strings.ToLower(fullName) + "\x00" + baseBranch
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.bisectMeta == nil {
		ts.bisectMeta = make(map[string]serialBisectMeta)
	}
	if meta == nil {
		delete(ts.bisectMeta, key)
	} else {
		ts.bisectMeta[key] = *meta
	}
}

func (e *Engine) poolMaxActive(fullName string) int {
	if e.policy == nil {
		return 1
	}
	pool := e.policy.ResolvePool(fullName)
	if pool == nil {
		return 1
	}
	return pool.MaxActive
}

func (e *Engine) shouldApplyRunnerBackpressure(eff domain.EffectivePolicy, fullName string) bool {
	return e.shouldPauseForOfflineRunners(eff, fullName) || e.isSpeculativeBackpressured(eff, fullName)
}

func (e *Engine) canParallelBisect(eff domain.EffectivePolicy, fullName string) bool {
	return e.gitBuilder != nil && !eff.DryRun &&
		e.poolMaxActive(fullName) >= 2 &&
		!e.shouldApplyRunnerBackpressure(eff, fullName)
}

func (e *Engine) usesVerifiedBatchChecks(eff domain.EffectivePolicy, batch domain.QueueBatch) bool {
	if e.usesVerifiedFastForward(eff) {
		return true
	}
	return len(batch.MemberPRs) == 1 &&
		batch.CandidateKind != domain.CandidateKindPriority &&
		batch.CandidateKind != domain.CandidateKindBisect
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

func (e *Engine) dispatchBisectFallback(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
	batch domain.QueueBatch,
	itemByPR map[int]domain.QueueItem,
) bool {
	if e.launchParallelBisect(ctx, owner, repo, eff, batch, itemByPR) {
		return true
	}
	e.setSerialBisectMeta(batch.RepoFullName, batch.BaseBranch, &serialBisectMeta{
		parentID: batch.ID,
		depth:    batch.BisectDepth + 1,
	})
	return false
}

// launchParallelBisect splits a failed >=4 PR batch into concurrent left and right bisect
// sub-batches against the same baseSHA when runner pool capacity allows (MaxActive >= 2).
// Returns true if parallel bisect took ownership of scheduling; false falls back to serial bisectCap.
func (e *Engine) launchParallelBisect(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
	failedBatch domain.QueueBatch,
	itemByPR map[int]domain.QueueItem,
) bool {
	fullName := owner + "/" + repo
	if !e.canParallelBisect(eff, fullName) {
		return false
	}

	members := make([]domain.QueueItem, 0, len(failedBatch.MemberPRs))
	for _, prNum := range failedBatch.MemberPRs {
		it, ok := itemByPR[prNum]
		if !ok || it.State != domain.StateQueued || it.ForceSerial || it.BatchID != "" {
			continue
		}
		members = append(members, it)
	}
	if len(members) < 4 {
		return false
	}

	baseBranchInfo, err := e.forge.GetBranch(ctx, owner, repo, failedBatch.BaseBranch)
	if err != nil || strings.TrimSpace(baseBranchInfo.CommitID) == "" {
		e.logger.Warn("fetch base branch for parallel bisect failed; falling back to serial bisect",
			"repo", fullName, "base", failedBatch.BaseBranch, "error", err)
		return false
	}
	allowManualMerge := false
	if repoInfo, repoErr := e.forge.GetRepo(ctx, owner, repo); repoErr == nil {
		allowManualMerge = repoInfo.AllowManualMerge
	}

	leftPos, rightPos := e.allocateParallelBisectPositions(ctx, fullName, failedBatch.BaseBranch)
	mid := len(members) / 2
	leftMembers := members[:mid]
	rightMembers := members[mid:]
	nextDepth := failedBatch.BisectDepth + 1
	baseSHA := baseBranchInfo.CommitID

	leftStarted := e.startCandidateWithOpts(ctx, owner, repo, eff, leftMembers, candidateOpts{
		BaseBranch:       failedBatch.BaseBranch,
		BaseSHA:          baseSHA,
		TrainPosition:    leftPos,
		CandidateKind:    domain.CandidateKindBisect,
		BisectParentID:   failedBatch.ID,
		BisectSide:       "left",
		BisectDepth:      nextDepth,
		AllowManualMerge: allowManualMerge,
		ReserveSlot:      true,
	})
	rightStarted := e.startCandidateWithOpts(ctx, owner, repo, eff, rightMembers, candidateOpts{
		BaseBranch:       failedBatch.BaseBranch,
		BaseSHA:          baseSHA,
		TrainPosition:    rightPos,
		CandidateKind:    domain.CandidateKindBisect,
		BisectParentID:   failedBatch.ID,
		BisectSide:       "right",
		BisectDepth:      nextDepth,
		AllowManualMerge: allowManualMerge,
		ReserveSlot:      true,
	})

	if leftStarted && rightStarted {
		e.setBisectCap(fullName, failedBatch.BaseBranch, 0)
		return true
	}
	if leftStarted || rightStarted {
		// One half launched and the other hit pool capacity; keep bisectCap so the waiting half stays halved.
		e.setBisectCap(fullName, failedBatch.BaseBranch, max(mid, 2))
		e.setSerialBisectMeta(fullName, failedBatch.BaseBranch, &serialBisectMeta{
			parentID: failedBatch.ID,
			depth:    nextDepth,
		})
		return true
	}
	return false
}

func (e *Engine) allocateParallelBisectPositions(ctx context.Context, fullName, baseBranch string) (int, int) {
	used := make(map[int]bool)
	if batches, err := e.store.ListActiveBatchesByRepo(ctx, fullName); err == nil {
		for _, b := range batches {
			if b.BaseBranch == baseBranch {
				used[b.TrainPosition] = true
			}
		}
	}
	var free []int
	for pos := 0; len(free) < 2; pos++ {
		if !used[pos] {
			free = append(free, pos)
		}
	}
	return free[0], free[1]
}

// advanceParallelBisectBatch advances an independent bisect sibling at TrainPosition > 0.
// Unlike speculative train slots, parallel bisect siblings share the same baseSHA and run
// CI independently; they only defer transitioning into MERGING while a lower-position
// bisect sibling is actively MERGING.
func (e *Engine) advanceParallelBisectBatch(
	ctx context.Context,
	owner, repo string,
	repoInfo forge.Repository,
	eff domain.EffectivePolicy,
	batch domain.QueueBatch,
	branchBatches []domain.QueueBatch,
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
		e.logger.Warn("fetch base branch for bisect batch failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
		return
	}
	if batch.State == domain.BatchMerging {
		if !e.reconcileMergingBatchPR(ctx, owner, repo, repoInfo, eff, batch, baseBranch, itemByPR) {
			return
		}
	}
	if batch.BaseSHA != "" && !strings.EqualFold(baseBranch.CommitID, batch.BaseSHA) {
		e.abortBatch(ctx, owner, repo, batch, itemByPR,
			fmt.Sprintf("Base branch %s advanced to %s; rebuilding bisect %s", batch.BaseBranch, shortSHA(baseBranch.CommitID), domain.FormatCandidateRef(batch.ID)),
			false)
		return
	}
	if !e.verifyBatchMembersActive(ctx, owner, repo, eff, batch, prByNum, itemByPR) {
		return
	}

	switch batch.State {
	case domain.BatchWaitingCI:
		e.stepBisectWaitingCI(ctx, owner, repo, repoInfo, eff, batch, branchBatches, itemByPR)
	case domain.BatchMerging:
		e.mergeActiveBatch(ctx, owner, repo, repoInfo, eff, batch, itemByPR)
	}
}

func (e *Engine) stepBisectWaitingCI(
	ctx context.Context,
	owner, repo string,
	repoInfo forge.Repository,
	eff domain.EffectivePolicy,
	batch domain.QueueBatch,
	branchBatches []domain.QueueBatch,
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
		e.logger.Warn("evaluate bisect batch checks failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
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
	case ChecksFailed:
		e.fallbackBatch(ctx, owner, repo, eff, batch, itemByPR, domain.EjectCIFailed, eval.Summary, eval.URL)
	case ChecksMissing:
		e.fallbackBatch(ctx, owner, repo, eff, batch, itemByPR, domain.EjectCIMissing, eval.Summary, eval.URL)
	case ChecksPassed:
		if hasActiveMergingBisectSibling(branchBatches, batch) {
			return
		}
		e.transitionBatchToMerging(ctx, owner, repo, repoInfo, eff, batch, eval.Summary, itemByPR, now)
	}
}

func hasActiveMergingBisectSibling(branchBatches []domain.QueueBatch, current domain.QueueBatch) bool {
	for _, b := range branchBatches {
		if b.ID == current.ID {
			continue
		}
		if b.CandidateKind == domain.CandidateKindBisect && b.TrainPosition == 0 && b.State == domain.BatchMerging {
			return true
		}
	}
	return false
}

// abortStaleBisectSiblings aborts other active bisect siblings on (repo, baseBranch) after
// one bisect sibling lands on baseBranch, so remaining members rebuild cleanly against mergeSHA.
func (e *Engine) abortStaleBisectSiblings(
	ctx context.Context,
	owner, repo string,
	mergedBatch domain.QueueBatch,
	mergeSHA string,
	itemByPR map[int]domain.QueueItem,
) {
	if mergedBatch.CandidateKind != domain.CandidateKindBisect {
		return
	}
	fullName := owner + "/" + repo
	batches, err := e.store.ListActiveBatchesByRepo(ctx, fullName)
	if err != nil || len(batches) == 0 {
		return
	}
	itemByPR = e.ensureRepoItemMap(ctx, fullName, itemByPR)
	for _, b := range batches {
		if b.ID == mergedBatch.ID || b.BaseBranch != mergedBatch.BaseBranch || b.CandidateKind != domain.CandidateKindBisect {
			continue
		}
		if mergeSHA != "" && strings.EqualFold(b.BaseSHA, mergeSHA) {
			continue
		}
		reason := fmt.Sprintf("Bisect sibling %s merged (%s); rebuilding %s against updated %s",
			domain.FormatCandidateRef(mergedBatch.ID), shortSHA(mergeSHA), domain.FormatCandidateRef(b.ID), b.BaseBranch)
		e.cleanupBatchRemote(ctx, owner, repo, b)
		e.finishBatchAbort(ctx, owner, repo, b, itemByPR, reason, false)
	}
}
