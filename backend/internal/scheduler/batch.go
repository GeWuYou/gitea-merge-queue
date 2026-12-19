package scheduler

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/GeWuYou/gitea-merge-queue/internal/auth"
	"github.com/GeWuYou/gitea-merge-queue/internal/domain"
	"github.com/GeWuYou/gitea-merge-queue/internal/forge"
	"github.com/GeWuYou/gitea-merge-queue/internal/gitops"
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

func (e *Engine) getBisectCap(fullName, baseBranch string) int {
	key := strings.ToLower(fullName) + "\x00" + baseBranch
	e.bisectMu.Lock()
	defer e.bisectMu.Unlock()
	return e.bisectCaps[key]
}

func (e *Engine) setBisectCap(fullName, baseBranch string, capSize int) {
	key := strings.ToLower(fullName) + "\x00" + baseBranch
	e.bisectMu.Lock()
	defer e.bisectMu.Unlock()
	if capSize <= 0 {
		delete(e.bisectCaps, key)
	} else {
		e.bisectCaps[key] = capSize
	}
}

// advanceActiveBatches advances any active speculative batch on this repository.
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
		e.advanceSingleBatch(ctx, owner, repo, repoInfo, eff, batch, prByNum, itemByPR)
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
	baseBranch, err := e.forge.GetBranch(ctx, owner, repo, batch.BaseBranch)
	if err != nil {
		e.logger.Warn("fetch base branch for active batch failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
		return
	}
	if batch.BaseSHA != "" && !strings.EqualFold(baseBranch.CommitID, batch.BaseSHA) {
		e.abortBatch(ctx, owner, repo, batch, itemByPR, fmt.Sprintf("Base branch %s advanced externally to %s; rebuilding batch", batch.BaseBranch, shortSHA(baseBranch.CommitID)), false)
		return
	}

	// Verify all batch members are still open, eligible, and at the exact SHA that was batched.
	for _, prNum := range batch.MemberPRs {
		it, tracked := itemByPR[prNum]
		pr, open := prByNum[prNum]
		if !tracked || !open {
			e.abortBatch(ctx, owner, repo, batch, itemByPR, fmt.Sprintf("Member PR #%d left queue while batch #%d was active; rebuilding batch", prNum, batch.ID), false)
			return
		}
		if !strings.EqualFold(pr.HeadSHA, it.HeadSHA) {
			it.HeadSHA = pr.HeadSHA
			it.UpdatedAt = e.now()
			_ = e.store.UpdateQueueItem(ctx, it)
			itemByPR[prNum] = it
			e.abortBatch(ctx, owner, repo, batch, itemByPR, fmt.Sprintf("Member PR #%d received new commit %s while batch #%d was active; rebuilding batch", prNum, shortSHA(pr.HeadSHA), batch.ID), false)
			return
		}
	}

	switch batch.State {
	case domain.BatchWaitingCI:
		e.stepBatchWaitingCI(ctx, owner, repo, repoInfo, eff, batch, itemByPR)
	case domain.BatchMerging:
		e.mergeActiveBatch(ctx, owner, repo, repoInfo, eff, batch, itemByPR)
	default:
		// Recover interrupted BUILDING batch after restart by aborting cleanly.
		e.abortBatch(ctx, owner, repo, batch, itemByPR, fmt.Sprintf("Batch #%d interrupted during build; re-queuing members", batch.ID), false)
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
			fmt.Sprintf("Batch #%d CI timed out after %d minutes on commit `%s`.", batch.ID, eff.CITimeoutMin, shortSHA(batch.BatchHeadSHA)),
			batch.LastCIURL)
		return
	}

	eval, err := EvaluateChecks(ctx, e.forge, owner, repo, batch.BaseBranch, batch.BatchHeadSHA, batch.StateEnteredAt, eff, now)
	if err != nil {
		e.logger.Warn("evaluate batch checks failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
		return
	}
	batch.LastCISummary = eval.Summary
	if eval.URL != "" {
		batch.LastCIURL = eval.URL
	}
	batch.UpdatedAt = now
	_ = e.store.UpdateBatch(ctx, batch)

	// Mirror CI summary/URL onto member queue items for dashboard visibility.
	for _, prNum := range batch.MemberPRs {
		if it, ok := itemByPR[prNum]; ok {
			it.LastCISummary = fmt.Sprintf("[Batch #%d] %s", batch.ID, eval.Summary)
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
		batch.StateEnteredAt = now
		batch.UpdatedAt = now
		_ = e.store.UpdateBatch(ctx, batch)
		for _, prNum := range batch.MemberPRs {
			if it, ok := itemByPR[prNum]; ok {
				e.transition(ctx, &it, domain.StateMerging, "batch_ci_passed", fmt.Sprintf("Batch #%d passed CI: %s", batch.ID, eval.Summary))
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
	deleteBranch := repoInfo.DefaultDeleteBranch
	switch eff.DeleteBranchAfterMerge {
	case "true":
		deleteBranch = true
	case "false":
		deleteBranch = false
	}

	mergeSHA, err := e.forge.MergePull(ctx, owner, repo, batch.BatchPRNumber, forge.MergeOptions{
		Method:                 "fast-forward-only",
		HeadCommitID:           batch.BatchHeadSHA,
		DeleteBranchAfterMerge: true,
	})
	if err != nil {
		if errors.Is(err, domain.ErrHeadDrift) || errors.Is(err, domain.ErrMergeConflict) {
			e.abortBatch(ctx, owner, repo, batch, itemByPR, fmt.Sprintf("Batch #%d merge conflicted or drifted (%v); rebuilding", batch.ID, err), false)
			return
		}
		e.fallbackBatch(ctx, owner, repo, eff, batch, itemByPR, fmt.Sprintf("Batch #%d fast-forward merge rejected by Gitea: %v", batch.ID, err), batch.LastCIURL)
		return
	}

	// Best-effort cleanup of ephemeral batch branch.
	if batch.BatchBranch != "" {
		_ = e.forge.DeleteBranch(ctx, owner, repo, batch.BatchBranch)
	}
	if mergeSHA == "" {
		mergeSHA = batch.BatchHeadSHA
	}

	// Finalize each member PR in Gitea (autodetect check first, then manually-merged fallback).
	now := e.now()
	for _, prNum := range batch.MemberPRs {
		commitSHA := mergeSHA
		if c, ok := batch.MemberCommits[prNum]; ok && c != "" {
			commitSHA = c
		}
		pr, getErr := e.forge.GetPull(ctx, owner, repo, prNum)
		mergedOK := false
		if getErr == nil {
			if pr.Merged {
				mergedOK = true
			} else if mErr := e.forge.MarkPullManuallyMerged(ctx, owner, repo, prNum, commitSHA, deleteBranch); mErr != nil {
				e.logger.Warn("mark batch member manually-merged failed",
					"repo", batch.RepoFullName, "batch", batch.ID, "pr", prNum, "error", mErr)
				_ = e.forge.CreateIssueComment(ctx, owner, repo, prNum,
					fmt.Sprintf("✅ **Merged via Batch #%d** (`%s` via PR #%d). Automatic `manually-merged` close was rejected (%v); please verify PR state.",
						batch.ID, shortSHA(commitSHA), batch.BatchPRNumber, mErr))
			} else {
				mergedOK = true
			}
		}
		if deleteBranch && mergedOK {
			fallbackBranch := ""
			if it, ok := itemByPR[prNum]; ok {
				fallbackBranch = it.HeadBranch
			}
			if memberBranch, ok := batchMemberBranchToDelete(pr, fallbackBranch, batch.RepoFullName, batch.BaseBranch, repoInfo.DefaultBranch); ok {
				if dErr := e.forge.DeleteBranch(ctx, owner, repo, memberBranch); dErr != nil {
					e.logger.Warn("delete merged batch member branch failed",
						"repo", batch.RepoFullName, "batch", batch.ID, "pr", prNum, "branch", memberBranch, "error", dErr)
				}
			}
		}
		if it, ok := itemByPR[prNum]; ok {
			it.BatchID = 0
			it.ForceSerial = false
			it.MergedByQueue = true
			e.transition(ctx, &it, domain.StateMerged, "merged",
				fmt.Sprintf("Merged PR #%d via Batch #%d (batch_pr=#%d, sha=%s)", prNum, batch.ID, batch.BatchPRNumber, shortSHA(commitSHA)))
			delete(itemByPR, prNum)
		}
	}

	batch.State = domain.BatchMerged
	batch.CompletedAt = now
	batch.UpdatedAt = now
	_ = e.store.UpdateBatch(ctx, batch)
	e.setBisectCap(batch.RepoFullName, batch.BaseBranch, 0)

	_ = e.store.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName: batch.RepoFullName,
		PRNumber:     batch.BatchPRNumber,
		Kind:         "batch_merged",
		FromState:    string(domain.BatchMerging),
		ToState:      string(domain.BatchMerged),
		HeadSHA:      mergeSHA,
		Message:      fmt.Sprintf("Merged Batch #%d (%s) via fast-forward-only (sha=%s)", batch.ID, formatPRList(batch.MemberPRs), shortSHA(mergeSHA)),
	})

	// If more PRs remain queued, optionally cancel intermediate main CI and immediately wake repo.
	remaining, err := e.store.ListOpenQueueItemsByRepo(ctx, batch.RepoFullName)
	if err == nil && len(remaining) > 0 {
		if eff.CancelSupersededMainCI && mergeSHA != "" {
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

func (e *Engine) cleanupBatchRemote(ctx context.Context, owner, repo string, batch domain.QueueBatch) {
	if batch.BatchPRNumber > 0 {
		_ = e.forge.ClosePull(ctx, owner, repo, batch.BatchPRNumber)
	}
	if batch.BatchBranch != "" {
		_ = e.forge.DeleteBranch(ctx, owner, repo, batch.BatchBranch)
	}
}

func (e *Engine) abortBatch(
	ctx context.Context,
	owner, repo string,
	batch domain.QueueBatch,
	itemByPR map[int]domain.QueueItem,
	reason string,
	forceSerial bool,
) {
	e.cleanupBatchRemote(ctx, owner, repo, batch)
	now := e.now()
	batch.State = domain.BatchAborted
	batch.LastError = reason
	batch.CompletedAt = now
	batch.UpdatedAt = now
	_ = e.store.UpdateBatch(ctx, batch)

	for _, prNum := range batch.MemberPRs {
		if it, ok := itemByPR[prNum]; ok {
			it.BatchID = 0
			if forceSerial {
				it.ForceSerial = true
			}
			e.transition(ctx, &it, domain.StateQueued, "batch_aborted", reason)
			itemByPR[prNum] = it
		}
	}
	_ = e.store.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName: batch.RepoFullName,
		PRNumber:     batch.BatchPRNumber,
		Kind:         "batch_aborted",
		Actor:        auth.ActorUsername(ctx),
		FromState:    string(domain.BatchWaitingCI),
		ToState:      string(domain.BatchAborted),
		HeadSHA:      batch.BatchHeadSHA,
		Message:      reason,
	})
	e.NotifyRepo(owner, repo)
}

func (e *Engine) fallbackBatch(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
	batch domain.QueueBatch,
	itemByPR map[int]domain.QueueItem,
	reason, ciURL string,
) {
	e.cleanupBatchRemote(ctx, owner, repo, batch)
	now := e.now()
	batch.State = domain.BatchFallback
	batch.LastError = reason
	batch.CompletedAt = now
	batch.UpdatedAt = now
	_ = e.store.UpdateBatch(ctx, batch)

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
		if it, ok := itemByPR[prNum]; ok {
			it.BatchID = 0
			if !useBisect {
				it.ForceSerial = true
			}
			e.transition(ctx, &it, domain.StateQueued, "batch_fallback",
				fmt.Sprintf("Batch #%d failed CI; falling back to %s isolation (%s)", batch.ID, strategy, reason))
			itemByPR[prNum] = it
		}
		if !eff.DryRun {
			modeDesc := "individual serial verification"
			if useBisect {
				modeDesc = fmt.Sprintf("smaller bisect sub-batches (size=%d)", len(batch.MemberPRs)/2)
			}
			comment := fmt.Sprintf("⚠️ **Merge Queue Batch #%d Failed** (%s)\n\n- **Reason**: %s", batch.ID, formatPRList(batch.MemberPRs), reason)
			if ciURL != "" {
				comment += fmt.Sprintf("\n- **Checks**: %s", ciURL)
			}
			comment += fmt.Sprintf("\n\nAutomatically falling back to **%s** to isolate the failing PR.", modeDesc)
			_ = e.forge.CreateIssueComment(ctx, owner, repo, prNum, comment)
		}
	}

	_ = e.store.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName: batch.RepoFullName,
		PRNumber:     batch.BatchPRNumber,
		Kind:         "batch_fallback",
		FromState:    string(domain.BatchWaitingCI),
		ToState:      string(domain.BatchFallback),
		HeadSHA:      batch.BatchHeadSHA,
		Message:      fmt.Sprintf("Batch #%d (%s) failed (%s); falling back to %s", batch.ID, formatPRList(batch.MemberPRs), reason, strategy),
	})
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
	allOpen []domain.QueueItem,
	pool *domain.RunnerPool,
) bool {
	if !eff.Enabled || eff.Paused || eff.DryRun || !eff.BatchEnabled || e.gitBuilder == nil {
		return false
	}
	fullName := owner + "/" + repo

	// Respect runner pool capacity.
	if pool != nil && pool.Enabled && CountPoolActive(allOpen, pool) >= pool.MaxActive {
		return false
	}

	// Group QUEUED non-force-serial items by baseBranch, skipping branches with active heads/batches.
	activeBase := make(map[string]bool)
	for _, it := range reloaded {
		if it.State.IsActive() {
			activeBase[it.BaseBranch] = true
		}
	}
	activeBatches, _ := e.store.ListActiveBatchesByRepo(ctx, fullName)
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

	// Verify repository batch prerequisites before holding or building.
	compatible, compatReason, _ := e.checkBatchCompatibility(ctx, owner, repo, repoInfo, chosenBase)
	if !compatible {
		e.logger.Info("batch mode skipped; falling back to serial", "repo", fullName, "base", chosenBase, "reason", compatReason)
		return false
	}

	// If only 1 candidate is queued, wait up to batch_min_wait_sec to see if more PRs arrive;
	// after that window elapses, fall through cleanly to serial mode.
	now := e.now()
	if len(chosenCandidates) < 2 {
		if eff.BatchMinWaitSec > 0 {
			elapsed := now.Sub(chosenCandidates[0].EnqueuedAt)
			waitDur := time.Duration(eff.BatchMinWaitSec) * time.Second
			if elapsed < waitDur {
				e.scheduleDelayedWake(owner, repo, waitDur-elapsed+500*time.Millisecond)
				return true
			}
		}
		return false
	}

	maxSize := eff.EffectiveBatchMaxSize()
	if bisectCap := e.getBisectCap(fullName, chosenBase); bisectCap >= 2 && bisectCap < maxSize {
		maxSize = bisectCap
	}
	if len(chosenCandidates) > maxSize {
		chosenCandidates = chosenCandidates[:maxSize]
	}

	baseBranchInfo, err := e.forge.GetBranch(ctx, owner, repo, chosenBase)
	if err != nil {
		e.logger.Warn("fetch base branch for batch build failed", "repo", fullName, "base", chosenBase, "error", err)
		return false
	}

	batchRow, err := e.store.CreateBatch(ctx, domain.QueueBatch{
		RepoFullName:   fullName,
		BaseBranch:     chosenBase,
		BaseSHA:        baseBranchInfo.CommitID,
		State:          domain.BatchBuilding,
		MemberPRs:      extractPRNumbers(chosenCandidates),
		CreatedAt:      now,
		StateEnteredAt: now,
		UpdatedAt:      now,
	})
	if err != nil {
		e.logger.Warn("create batch record failed", "repo", fullName, "error", err)
		return false
	}

	batchBranch := fmt.Sprintf("%s%d", batchBranchPrefix, batchRow.ID)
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
			HeadBranch: c.HeadBranch,
			HeadSHA:    c.HeadSHA,
			Title:      c.Title,
		})
	}

	buildRes, err := e.gitBuilder.BuildBatchBranch(ctx, gitops.BuildBatchRequest{
		Owner:       owner,
		Repo:        repo,
		BaseBranch:  chosenBase,
		BaseSHA:     baseBranchInfo.CommitID,
		BatchBranch: batchBranch,
		CommitStyle: eff.EffectiveBatchCommitStyle(),
		AuthorName:  botLogin,
		AuthorEmail: botLogin + "@noreply.localhost",
		Items:       inputs,
	})
	if err != nil {
		batchRow.State = domain.BatchAborted
		batchRow.LastError = err.Error()
		batchRow.CompletedAt = e.now()
		batchRow.UpdatedAt = e.now()
		_ = e.store.UpdateBatch(ctx, batchRow)
		e.logger.Warn("git batch build failed; falling back to serial", "repo", fullName, "batch", batchRow.ID, "error", err)
		return false
	}

	// Immediately eject ONLY conflicting PRs while keeping healthy PRs in the batch!
	for _, conf := range buildRes.Conflicted {
		if it, ok := candByPR[conf.PRNumber]; ok {
			_ = e.store.AppendEvent(ctx, domain.AuditEvent{
				RepoFullName: fullName,
				PRNumber:     conf.PRNumber,
				Kind:         "batch_conflict_ejected",
				HeadSHA:      conf.HeadSHA,
				Message:      fmt.Sprintf("Ejected PR #%d during Batch #%d construction due to Git conflict: %s", conf.PRNumber, batchRow.ID, conf.Reason),
			})
			e.eject(ctx, owner, repo, eff, it, domain.EjectConflict,
				fmt.Sprintf("Merge conflict during Batch #%d against `%s`: %s. Please rebase/merge `%s` locally.", batchRow.ID, chosenBase, conf.Reason, chosenBase), "")
		}
	}

	if len(buildRes.Included) < 2 {
		batchRow.State = domain.BatchAborted
		batchRow.LastError = "fewer than 2 non-conflicting PRs remained; handing off to serial queue"
		batchRow.CompletedAt = e.now()
		batchRow.UpdatedAt = e.now()
		_ = e.store.UpdateBatch(ctx, batchRow)
		return false
	}

	// Ensure internal mq:batch label exists and open ephemeral Batch PR to trigger pull_request CI natively.
	batchLabelID := e.ensureLabelID(ctx, owner, repo, batchInternalLabel, "#5319e7", "Internal ephemeral merge-queue batch PR")
	var labelIDs []int64
	if batchLabelID > 0 {
		labelIDs = []int64{batchLabelID}
	}
	includedPRs := make([]int, 0, len(buildRes.Included))
	memberCommits := make(map[int]string, len(buildRes.Included))
	var bodyLines []string
	bodyLines = append(bodyLines, fmt.Sprintf("Automated speculative merge batch **#%d** targeting `%s` (`%s`).\n", batchRow.ID, chosenBase, shortSHA(baseBranchInfo.CommitID)))
	bodyLines = append(bodyLines, "### Included Pull Requests")
	for _, inc := range buildRes.Included {
		includedPRs = append(includedPRs, inc.PRNumber)
		memberCommits[inc.PRNumber] = inc.CommitSHA
		title := ""
		if it, ok := candByPR[inc.PRNumber]; ok {
			title = it.Title
		}
		bodyLines = append(bodyLines, fmt.Sprintf("- #%d — %s (`%s`)", inc.PRNumber, title, shortSHA(inc.HeadSHA)))
	}
	prTitle := fmt.Sprintf("[Merge Queue] Batch #%d (%s)", batchRow.ID, formatPRList(includedPRs))
	batchPR, err := e.forge.CreatePull(ctx, owner, repo, prTitle, strings.Join(bodyLines, "\n"), batchBranch, chosenBase, labelIDs)
	if err != nil {
		_ = e.forge.DeleteBranch(ctx, owner, repo, batchBranch)
		batchRow.State = domain.BatchAborted
		batchRow.LastError = fmt.Sprintf("create batch PR failed: %v", err)
		batchRow.CompletedAt = e.now()
		batchRow.UpdatedAt = e.now()
		_ = e.store.UpdateBatch(ctx, batchRow)
		e.logger.Warn("create ephemeral batch PR failed; falling back to serial", "repo", fullName, "batch", batchRow.ID, "error", err)
		return false
	}

	startedAt := e.now()
	batchRow.BatchBranch = batchBranch
	batchRow.BatchPRNumber = batchPR.Number
	batchRow.BatchPRURL = batchPR.HTMLURL
	batchRow.BatchHeadSHA = buildRes.BatchHeadSHA
	batchRow.State = domain.BatchWaitingCI
	batchRow.MemberPRs = includedPRs
	batchRow.MemberCommits = memberCommits
	batchRow.StateEnteredAt = startedAt
	batchRow.UpdatedAt = startedAt
	_ = e.store.UpdateBatch(ctx, batchRow)

	for _, prNum := range includedPRs {
		if it, ok := candByPR[prNum]; ok {
			it.BatchID = batchRow.ID
			it.BaseSHA = baseBranchInfo.CommitID
			if it.PromotedAt.IsZero() {
				it.PromotedAt = startedAt
			}
			it.CIStartedAt = startedAt
			it.LastCISummary = fmt.Sprintf("[Batch #%d] Waiting for batch PR #%d CI", batchRow.ID, batchPR.Number)
			it.LastCIURL = batchPR.HTMLURL
			e.transition(ctx, &it, domain.StateWaitingCI, "batch_created",
				fmt.Sprintf("Included in Batch #%d (PR #%d @ %s)", batchRow.ID, batchPR.Number, shortSHA(buildRes.BatchHeadSHA)))
		}
	}

	_ = e.store.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName: fullName,
		PRNumber:     batchPR.Number,
		Kind:         "batch_created",
		FromState:    string(domain.BatchBuilding),
		ToState:      string(domain.BatchWaitingCI),
		HeadSHA:      buildRes.BatchHeadSHA,
		Message:      fmt.Sprintf("Created Batch #%d (%s) via PR #%d on %s", batchRow.ID, formatPRList(includedPRs), batchPR.Number, batchBranch),
	})
	return true
}

// ManualAbortBatch cancels the active speculative batch on owner/repo and returns members to serial queue.
func (e *Engine) ManualAbortBatch(ctx context.Context, owner, repo string) error {
	fullName := owner + "/" + repo
	mu := e.repoMutex(fullName)
	mu.Lock()
	defer mu.Unlock()

	batches, err := e.store.ListActiveBatchesByRepo(ctx, fullName)
	if err != nil {
		return err
	}
	if len(batches) == 0 {
		return domain.ErrNotFound
	}
	items, err := e.store.ListOpenQueueItemsByRepo(ctx, fullName)
	if err != nil {
		return err
	}
	itemByPR := make(map[int]domain.QueueItem, len(items))
	for _, it := range items {
		itemByPR[it.PRNumber] = it
	}
	for _, b := range batches {
		e.abortBatch(ctx, owner, repo, b, itemByPR, fmt.Sprintf("Manually aborted Batch #%d via console; switched members to serial queue", b.ID), true)
	}
	return nil
}

// EnableBatchPrerequisites enables fast-forward-only, manual merge, and autodetect manual merge on owner/repo.
func (e *Engine) EnableBatchPrerequisites(ctx context.Context, owner, repo string) (forge.Repository, error) {
	t := true
	updated, err := e.forge.UpdateRepoSettings(ctx, owner, repo, forge.RepoSettingsPatch{
		AllowFastForwardOnlyMerge: &t,
		AllowManualMerge:          &t,
		AutodetectManualMerge:     &t,
	})
	if err != nil {
		return forge.Repository{}, err
	}
	_ = e.store.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName: owner + "/" + repo,
		Kind:         "batch_prerequisites_enabled",
		Actor:        auth.ActorUsername(ctx),
		Message:      "Enabled allow_fast_forward_only_merge, allow_manual_merge, and autodetect_manual_merge for batch mode",
	})
	return updated, nil
}

func (e *Engine) ensureLabelID(ctx context.Context, owner, repo, name, color, desc string) int64 {
	labels, err := e.forge.ListLabels(ctx, owner, repo)
	if err != nil {
		return 0
	}
	for _, l := range labels {
		if strings.EqualFold(l.Name, name) {
			return l.ID
		}
	}
	created, err := e.forge.CreateLabel(ctx, owner, repo, name, color, desc)
	if err != nil {
		return 0
	}
	return created.ID
}

func extractPRNumbers(items []domain.QueueItem) []int {
	out := make([]int, 0, len(items))
	for _, it := range items {
		out = append(out, it.PRNumber)
	}
	return out
}

func formatPRList(prs []int) string {
	parts := make([]string, 0, len(prs))
	for _, n := range prs {
		parts = append(parts, fmt.Sprintf("#%d", n))
	}
	return strings.Join(parts, ", ")
}
