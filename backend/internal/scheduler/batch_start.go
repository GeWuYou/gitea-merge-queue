package scheduler

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/gitops"
)

type batchAttemptResult int

const (
	batchAttemptNone batchAttemptResult = iota
	batchAttemptStarted
	batchAttemptBlocked
)

type baseBatchGroup struct {
	base       string
	candidates []domain.QueueItem
}

// tryStartBatch attempts to build and launch a speculative batch for eligible queued PRs
// across all eligible base branches in deterministic priority order.
// Branches waiting on batch_min_wait_sec or retry backoff are recorded in waitingBases
// so serial fallback skips them without starving other base branches.
func (e *Engine) tryStartBatch(
	ctx context.Context,
	owner, repo string,
	repoInfo forge.Repository,
	eff domain.EffectivePolicy,
	reloaded []domain.QueueItem,
	activeBatches []domain.QueueBatch,
	prByNum map[int]forge.PullRequest,
) (batchAttemptResult, map[string]bool) {
	if !eff.Enabled || eff.Paused || eff.DryRun || !eff.BatchEnabled || e.gitBuilder == nil {
		return batchAttemptNone, nil
	}
	fullName := owner + "/" + repo
	reloaded = e.applyFreezeFilter(owner, repo, eff, reloaded)
	groups := selectOrderedBatchBaseGroups(eff, reloaded, activeBatches)
	if len(groups) == 0 {
		return batchAttemptNone, nil
	}
	if e.shouldPauseForOfflineRunners(eff, fullName) {
		return batchAttemptBlocked, nil
	}

	now := e.now()
	commitStyle := eff.EffectiveBatchCommitStyle()
	waitingBases := make(map[string]bool)
	for _, g := range groups {
		res, wait := e.tryStartBatchForBase(ctx, owner, repo, fullName, repoInfo, eff, g, activeBatches, prByNum, commitStyle, now)
		if wait {
			waitingBases[g.base] = true
		}
		if res != batchAttemptNone {
			return res, waitingBases
		}
	}
	return batchAttemptNone, waitingBases
}

func (e *Engine) tryStartBatchForBase(
	ctx context.Context, owner, repo, fullName string,
	repoInfo forge.Repository, eff domain.EffectivePolicy,
	g baseBatchGroup, activeBatches []domain.QueueBatch,
	prByNum map[int]forge.PullRequest, commitStyle string, now time.Time,
) (batchAttemptResult, bool) {
	chosenBase, chosenCandidates := g.base, g.candidates
	if retryWait := e.batchRetryBackoffRemaining(fullName, chosenBase, now); retryWait > 0 {
		e.scheduleDelayedWake(owner, repo, retryWait)
		return batchAttemptNone, true
	}
	waitForMembers, shouldWait := e.shouldWaitForBatchMembers(eff, chosenCandidates[0], prByNum, now)
	if len(chosenCandidates) == 1 && (!shouldWait || e.loneCandidateHasPassedCI(ctx, owner, repo, chosenBase, eff, chosenCandidates[0], prByNum, now)) {
		return batchAttemptNone, false
	}
	compatible, compatReason, _ := e.checkBatchCompatibility(ctx, owner, repo, repoInfo, chosenBase, commitStyle)
	if !compatible {
		e.logger.Info("batch mode skipped; falling back to serial", "repo", fullName, "base", chosenBase, "reason", compatReason)
		return batchAttemptNone, false
	}
	if len(chosenCandidates) < 2 {
		e.scheduleDelayedWake(owner, repo, waitForMembers+500*time.Millisecond)
		return batchAttemptNone, true
	}
	maxSize := eff.EffectiveBatchMaxSize()
	if bisectCap := e.getBisectCap(fullName, chosenBase); bisectCap >= 2 && bisectCap < maxSize {
		maxSize = bisectCap
	}
	if len(chosenCandidates) > maxSize {
		chosenCandidates = chosenCandidates[:maxSize]
	}
	if !e.startCandidateWithOpts(ctx, owner, repo, eff, chosenCandidates, candidateOpts{
		BaseBranch: chosenBase, AllowManualMerge: repoInfo.AllowManualMerge, ReserveSlot: true,
	}) {
		return batchAttemptNone, false
	}
	if afterBatches, err := e.store.ListActiveBatchesByRepo(ctx, fullName); err == nil && len(afterBatches) > len(activeBatches) {
		return batchAttemptStarted, false
	}
	return batchAttemptBlocked, false
}

func (e *Engine) loneCandidateHasPassedCI(
	ctx context.Context, owner, repo, chosenBase string,
	eff domain.EffectivePolicy, candidate domain.QueueItem,
	prByNum map[int]forge.PullRequest, now time.Time,
) bool {
	pr, ok := prByNum[candidate.PRNumber]
	if !ok || pr.MergeBase == "" || pr.BaseSHA == "" ||
		!strings.EqualFold(pr.MergeBase, pr.BaseSHA) ||
		!strings.EqualFold(pr.HeadSHA, candidate.HeadSHA) {
		return false
	}
	eval, err := EvaluateChecks(ctx, e.forge, owner, repo, chosenBase, candidate.HeadSHA, candidate.EnqueuedAt, eff, now)
	return err == nil && eval.Outcome == ChecksPassed
}

func selectBatchCandidatesByBase(eff domain.EffectivePolicy, reloaded []domain.QueueItem, activeBatches []domain.QueueBatch) (string, []domain.QueueItem) {
	groups := selectOrderedBatchBaseGroups(eff, reloaded, activeBatches)
	if len(groups) == 0 {
		return "", nil
	}
	return groups[0].base, groups[0].candidates
}

func selectOrderedBatchBaseGroups(eff domain.EffectivePolicy, reloaded []domain.QueueItem, activeBatches []domain.QueueBatch) []baseBatchGroup {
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
		return nil
	}

	groups := make([]baseBatchGroup, 0, len(byBase))
	for base, list := range byBase {
		sort.Slice(list, func(i, j int) bool { return domain.PriorityLess(list[i], list[j]) })
		isolated := isolateBatchCandidatesByAuthorClass(eff, list)
		if len(isolated) > 0 {
			groups = append(groups, baseBatchGroup{base: base, candidates: isolated})
		}
	}
	sort.Slice(groups, func(i, j int) bool {
		if domain.PriorityLess(groups[i].candidates[0], groups[j].candidates[0]) {
			return true
		}
		if domain.PriorityLess(groups[j].candidates[0], groups[i].candidates[0]) {
			return false
		}
		return groups[i].base < groups[j].base
	})
	return groups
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
	baseSHA, ok := e.resolveCandidateBaseSHA(ctx, owner, repo, opts)
	if !ok {
		return false
	}

	batchRow, reserved, handled := e.reserveCandidateBatch(ctx, fullName, baseSHA, chosenCandidates, opts)
	if !reserved {
		return handled
	}

	batchBranch := batchBranchPrefix + batchRow.ID
	batchRow.BatchBranch = batchBranch
	if err := e.store.UpdateBatch(ctx, batchRow); err != nil {
		e.logger.Warn("persist candidate identity failed", "repo", fullName, "batch", batchRow.ID, "error", err)
		return true
	}

	inputs, candByPR := buildCandidateInputs(opts.BaseBranch, chosenCandidates)
	persistCandidate := e.makeCandidatePersister(ctx, &batchRow)
	buildRes, err := e.gitBuilder.BuildBatchBranch(ctx, e.makeBuildBatchRequest(owner, repo, eff, batchRow, baseSHA, inputs, opts, len(chosenCandidates), persistCandidate))
	if err != nil {
		return e.handleCandidateBuildError(ctx, owner, repo, batchRow, candByPR, err)
	}

	e.handleCandidateBuildFeedback(ctx, owner, repo, eff, batchRow.ID, opts.BaseBranch, baseSHA, candByPR, buildRes)
	if !hasEnoughCandidateMembers(opts, len(buildRes.Included)) {
		return e.abortInsufficientCandidateMembers(ctx, owner, repo, batchRow, candByPR, opts)
	}

	if batchRow.BatchHeadSHA == "" {
		if err := persistCandidate(buildRes); err != nil {
			e.logger.Warn("persist tested candidate head failed", "repo", fullName, "batch", batchRow.ID, "error", err)
			return true
		}
	}
	return e.openAndActivateCandidatePR(ctx, owner, repo, eff, batchRow, baseSHA, buildRes, candByPR, opts)
}

func (e *Engine) resolveCandidateBaseSHA(ctx context.Context, owner, repo string, opts candidateOpts) (string, bool) {
	if opts.BaseSHA != "" {
		return opts.BaseSHA, true
	}
	baseBranchInfo, err := e.forge.GetBranch(ctx, owner, repo, opts.BaseBranch)
	if err != nil {
		e.logger.Warn("fetch base branch for batch build failed", "repo", owner+"/"+repo, "base", opts.BaseBranch, "error", err)
		return "", false
	}
	return baseBranchInfo.CommitID, true
}

func (e *Engine) reserveCandidateBatch(
	ctx context.Context,
	fullName, baseSHA string,
	chosenCandidates []domain.QueueItem,
	opts candidateOpts,
) (domain.QueueBatch, bool, bool) {
	now := e.now()
	reservation := domain.QueueBatch{
		RepoFullName:         fullName,
		BaseBranch:           opts.BaseBranch,
		BaseSHA:              baseSHA,
		ParentBatchID:        opts.ParentBatchID,
		TrainPosition:        opts.TrainPosition,
		InitialTrainPosition: opts.TrainPosition,
		State:                domain.BatchBuilding,
		MemberPRs:            extractPRNumbers(chosenCandidates),
		CreatedAt:            now,
		StateEnteredAt:       now,
		UpdatedAt:            now,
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
		return batchRow, persist(), false
	}
	if !e.reserveRunnerSlot(ctx, fullName, persist) {
		return domain.QueueBatch{}, false, opts.TrainPosition == 0
	}
	return batchRow, true, true
}

func buildCandidateInputs(chosenBase string, chosenCandidates []domain.QueueItem) ([]gitops.BatchPRInput, map[int]domain.QueueItem) {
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
	return inputs, candByPR
}

func (e *Engine) makeCandidatePersister(ctx context.Context, batchRow *domain.QueueBatch) func(gitops.BuildBatchResult) error {
	return func(result gitops.BuildBatchResult) error {
		candidate := *batchRow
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
		*batchRow = candidate
		return nil
	}
}

func (e *Engine) makeBuildBatchRequest(
	owner, repo string,
	eff domain.EffectivePolicy,
	batchRow domain.QueueBatch,
	baseSHA string,
	inputs []gitops.BatchPRInput,
	opts candidateOpts,
	candidateCount int,
	persistCandidate func(gitops.BuildBatchResult) error,
) gitops.BuildBatchRequest {
	commitStyle := eff.EffectiveBatchCommitStyle()
	if opts.Single && opts.TrainPosition == 0 {
		commitStyle = "merge"
	} else if opts.TrainPosition > 0 && commitStyle == "squash" && !opts.AllowManualMerge {
		commitStyle = "merge"
	}
	botLogin := "merge-queue-bot"
	if u, ok := e.BotUser(); ok && u.Login != "" {
		botLogin = u.Login
	}
	candidateKind := deriveCandidateKind(opts, candidateCount)
	return gitops.BuildBatchRequest{
		Owner:                  owner,
		Repo:                   repo,
		BaseBranch:             opts.BaseBranch,
		BaseRef:                opts.BaseRef,
		BaseSHA:                baseSHA,
		BatchBranch:            batchRow.BatchBranch,
		CommitStyle:            commitStyle,
		SingleCandidate:        opts.Single || opts.TrainPosition > 0,
		AllowBaseConflictDefer: opts.AllowBaseConflictDefer,
		AuthorName:             botLogin,
		AuthorEmail:            botLogin + "@noreply.localhost",
		Items:                  inputs,
		MessageFor:             buildCandidateCommitMessageFunc(eff, batchRow.ID, candidateKind, opts.BaseBranch),
		BeforePush:             persistCandidate,
	}
}

func (e *Engine) handleCandidateBuildError(
	ctx context.Context, owner, repo string,
	batchRow domain.QueueBatch, candByPR map[int]domain.QueueItem, err error,
) bool {
	if batchRow.BatchHeadSHA != "" {
		e.recordBatchMergeProblem(ctx, batchRow, fmt.Sprintf("Candidate push outcome unconfirmed: %v", err))
		e.scheduleDelayedWake(owner, repo, 5*time.Second)
		return true
	}
	e.logger.Warn("git batch build failed; falling back to serial", "repo", owner+"/"+repo, "batch", batchRow.ID, "error", err)
	return !e.finishBatchAbort(ctx, owner, repo, batchRow, candByPR, err.Error(), false)
}

func (e *Engine) handleCandidateBuildFeedback(
	ctx context.Context, owner, repo string,
	eff domain.EffectivePolicy,
	batchID, chosenBase, baseSHA string,
	candByPR map[int]domain.QueueItem,
	buildRes gitops.BuildBatchResult,
) {
	fullName := owner + "/" + repo
	// Immediately eject ONLY direct base-conflicting PRs; defer inter-PR conflicts safely in queue.
	for _, conf := range buildRes.Conflicted {
		if it, ok := candByPR[conf.PRNumber]; ok {
			_ = e.store.AppendEvent(ctx, domain.AuditEvent{
				RepoFullName:  fullName,
				PRNumber:      conf.PRNumber,
				Kind:          string(domain.QueueEventBatchConflictEjected),
				HeadSHA:       conf.HeadSHA,
				Message:       fmt.Sprintf("Ejected PR #%d during %s construction due to Git conflict: %s", conf.PRNumber, domain.FormatCandidateRef(batchID), conf.Reason),
				MessageKey:    "event_msg.batch_conflict_ejected",
				MessageParams: map[string]string{"pr": strconv.Itoa(conf.PRNumber), "ref": domain.FormatCandidateRef(batchID), "reason": conf.Reason},
			})
			e.eject(ctx, owner, repo, eff, it, domain.EjectConflict,
				fmt.Sprintf("Merge conflict during %s against `%s`: %s. Please rebase/merge `%s` locally.", domain.FormatCandidateRef(batchID), chosenBase, conf.Reason, chosenBase), "")
		}
	}
	if len(buildRes.Deferred) > 0 {
		e.recordDeferredMembers(ctx, fullName, chosenBase, baseSHA, batchID, buildRes.Deferred)
	}
}

func hasEnoughCandidateMembers(opts candidateOpts, included int) bool {
	minIncluded := 2
	if opts.Single || opts.TrainPosition > 0 {
		minIncluded = 1
	}
	return included >= minIncluded
}

func (e *Engine) abortInsufficientCandidateMembers(
	ctx context.Context, owner, repo string,
	batchRow domain.QueueBatch, candByPR map[int]domain.QueueItem,
	opts candidateOpts,
) bool {
	if opts.TrainPosition > 0 {
		_ = e.finishBatchAbort(ctx, owner, repo, batchRow, candByPR, "not enough non-conflicting PRs for speculative slot", false)
		return false
	}
	return !e.finishBatchAbort(ctx, owner, repo, batchRow, candByPR, "not enough non-conflicting PRs for this candidate", false)
}

func (e *Engine) openAndActivateCandidatePR(
	ctx context.Context, owner, repo string,
	eff domain.EffectivePolicy,
	batchRow domain.QueueBatch,
	baseSHA string,
	buildRes gitops.BuildBatchResult,
	candByPR map[int]domain.QueueItem,
	opts candidateOpts,
) bool {
	fullName := owner + "/" + repo
	// Ensure internal mq:batch label exists and open ephemeral Batch PR to trigger pull_request CI natively.
	batchLabelID := e.ensureLabelID(ctx, owner, repo, batchInternalLabel, "#5319e7", "Internal ephemeral merge-queue batch PR")
	var labelIDs []int64
	if batchLabelID > 0 {
		labelIDs = []int64{batchLabelID}
	}
	includedPRs := batchRow.MemberPRs
	finalKind := deriveCandidateKind(opts, len(buildRes.Included))
	prTitle, prBody := buildCandidatePRTitleAndBody(eff, batchRow, finalKind, opts.BaseBranch, baseSHA, buildRes.Included, candByPR)
	batchPR, err := e.forge.CreatePull(ctx, owner, repo, prTitle, prBody, batchRow.BatchBranch, opts.BaseBranch, labelIDs)
	if err != nil {
		// Keep BUILDING so the next reconciliation can locate a PR whose
		// create request was applied but whose response was interrupted.
		e.logger.Warn("create ephemeral candidate PR failed", "repo", fullName, "batch", batchRow.ID, "error", err)
		e.recordBatchMergeProblem(ctx, batchRow, fmt.Sprintf("Candidate PR creation outcome unconfirmed: %v", err))
		e.scheduleDelayedWake(owner, repo, 5*time.Second)
		return true
	}

	startedAt := e.now()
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
			it.LastCISummaryKey = "ci.batch_waiting_ci"
			it.LastCISummaryParams = map[string]string{"ref": domain.FormatCandidateRef(batchRow.ID), "pr": strconv.Itoa(batchPR.Number)}
			it.LastCIURL = batchPR.HTMLURL
			e.transitionLocalized(ctx, &it, domain.StateWaitingCI, domain.QueueEventBatchCreated,
				fmt.Sprintf("Included in %s (PR #%d @ %s)", domain.FormatCandidateRef(batchRow.ID), batchPR.Number, shortSHA(buildRes.BatchHeadSHA)),
				"event_msg.batch_created", map[string]string{"ref": domain.FormatCandidateRef(batchRow.ID), "pr": strconv.Itoa(batchPR.Number), "sha": shortSHA(buildRes.BatchHeadSHA)})
		}
	}

	_ = e.store.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName:  fullName,
		PRNumber:      batchPR.Number,
		Kind:          string(domain.QueueEventBatchCreated),
		FromState:     string(domain.BatchBuilding),
		ToState:       string(domain.BatchWaitingCI),
		HeadSHA:       buildRes.BatchHeadSHA,
		Message:       fmt.Sprintf("Created %s (%s) via PR #%d on %s", domain.FormatCandidateRef(batchRow.ID), formatPRList(includedPRs), batchPR.Number, batchRow.BatchBranch),
		MessageKey:    "event_msg.batch_created",
		MessageParams: map[string]string{"ref": domain.FormatCandidateRef(batchRow.ID), "pr": strconv.Itoa(batchPR.Number), "sha": shortSHA(buildRes.BatchHeadSHA)},
	})
	return true
}
