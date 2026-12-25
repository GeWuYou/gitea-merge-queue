package scheduler

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/gitops"
)

const maxBehindSoloBatchWaitSec = 10

type candidateOpts struct {
	BaseBranch             string
	BaseSHA                string
	BaseRef                string
	ParentBatchID          string
	TrainPosition          int
	Single                 bool
	AllowManualMerge       bool
	AllowBaseConflictDefer bool
	ReserveSlot            bool
}

// shouldWaitForBatchMembers computes whether a lone queued PR should wait for additional
// PRs to form a batch. Up-to-date PRs already have Gitea Actions running in the background
// so waiting up to batch_min_wait_sec adds near-zero wall-clock latency; behind PRs cap wait
// at maxBehindSoloBatchWaitSec so branch updates are not unnecessarily delayed.
func (e *Engine) shouldWaitForBatchMembers(
	eff domain.EffectivePolicy,
	candidate domain.QueueItem,
	prByNum map[int]forge.PullRequest,
	now time.Time,
) (time.Duration, bool) {
	if eff.BatchMinWaitSec <= 0 {
		return 0, false
	}
	waitSec := eff.BatchMinWaitSec
	if pr, ok := prByNum[candidate.PRNumber]; ok {
		if pr.MergeBase != "" && pr.BaseSHA != "" && !strings.EqualFold(pr.MergeBase, pr.BaseSHA) {
			if waitSec > maxBehindSoloBatchWaitSec {
				waitSec = maxBehindSoloBatchWaitSec
			}
		}
	}
	remaining := time.Duration(waitSec)*time.Second - now.Sub(candidate.EnqueuedAt)
	if remaining <= 0 {
		return 0, false
	}
	return remaining, true
}

func (e *Engine) recordDeferredMembers(
	ctx context.Context,
	fullName, baseBranch, parentSHA string,
	batchID string,
	deferred []gitops.DeferredMember,
) {
	for _, d := range deferred {
		if !e.markDeferredConflict(fullName, baseBranch, parentSHA, d.PRNumber, d.HeadSHA) {
			continue
		}
		_ = e.store.AppendEvent(ctx, domain.AuditEvent{
			RepoFullName:  fullName,
			PRNumber:      d.PRNumber,
			Kind:          string(domain.QueueEventBatchMemberDeferred),
			FromState:     string(domain.StateQueued),
			ToState:       string(domain.StateQueued),
			HeadSHA:       d.HeadSHA,
			Message:       fmt.Sprintf("Deferred PR #%d from %s due to conflict with unmerged predecessor (%s); keeping in queue", d.PRNumber, domain.FormatCandidateRef(batchID), d.Reason),
			MessageKey:    "event_msg.batch_member_deferred",
			MessageParams: map[string]string{"pr": strconv.Itoa(d.PRNumber), "ref": domain.FormatCandidateRef(batchID), "reason": d.Reason},
		})
	}
}

// advanceTrailingBatch advances a speculative train slot at TrainPosition > 0.
// Trailing slots evaluate CI in parallel against their predecessor's projected SHA
// but NEVER merge until promoted to TrainPosition == 0.
// Returns true if this slot (and its descendants) was aborted.
func (e *Engine) advanceTrailingBatch(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
	batch domain.QueueBatch,
	branchBatches []domain.QueueBatch,
	prByNum map[int]forge.PullRequest,
	itemByPR map[int]domain.QueueItem,
) bool {
	if !eff.Enabled || eff.Paused || eff.DryRun {
		return false
	}
	if batch.State == domain.BatchBuilding {
		e.reconcileBuildingBatch(ctx, owner, repo, batch, prByNum, itemByPR)
		return true
	}
	baseBranch, err := e.forge.GetBranch(ctx, owner, repo, batch.BaseBranch)
	if err != nil {
		e.logger.Warn("fetch base branch for trailing batch failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
		return false
	}
	if isSlot0MergeLanding(batch, branchBatches, baseBranch, itemByPR) {
		return false
	}
	if e.abortIfTrailingPredecessorInvalid(ctx, owner, repo, batch, branchBatches, baseBranch, itemByPR) {
		return true
	}
	if e.abortIfTrailingMembersChanged(ctx, owner, repo, eff, batch, prByNum, itemByPR) {
		return true
	}
	if batch.State != domain.BatchWaitingCI {
		return false
	}
	return e.stepTrailingBatchWaitingCI(ctx, owner, repo, eff, batch, itemByPR)
}

func (e *Engine) abortIfTrailingPredecessorInvalid(
	ctx context.Context,
	owner, repo string,
	batch domain.QueueBatch,
	branchBatches []domain.QueueBatch,
	baseBranch forge.Branch,
	itemByPR map[int]domain.QueueItem,
) bool {
	if isSlot0MergeLanding(batch, branchBatches, baseBranch, itemByPR) {
		return false
	}
	predOK, rootBaseSHA := e.validateTrainPredecessor(batch, branchBatches, itemByPR)
	if !predOK {
		e.cascadeAbortBatchAndDescendants(ctx, owner, repo, batch, itemByPR,
			fmt.Sprintf("Speculative train predecessor for %s (slot %d) is no longer valid; rebuilding", domain.FormatCandidateRef(batch.ID), batch.TrainPosition))
		return true
	}
	if rootBaseSHA != "" && !strings.EqualFold(baseBranch.CommitID, rootBaseSHA) {
		e.cascadeAbortBatchAndDescendants(ctx, owner, repo, batch, itemByPR,
			fmt.Sprintf("Base branch %s advanced externally to %s; rebuilding speculative train", batch.BaseBranch, shortSHA(baseBranch.CommitID)))
		return true
	}
	return false
}

// isSlot0MergeLanding reports whether baseBranch has already fast-forwarded to the
// slot-0 head currently in Merging state while awaiting PR readback / autodetection.
// During that brief window, trailing speculative slots must stay intact for promotion.
func isSlot0MergeLanding(
	batch domain.QueueBatch,
	branchBatches []domain.QueueBatch,
	baseBranch forge.Branch,
	itemByPR map[int]domain.QueueItem,
) bool {
	if baseBranch.CommitID == "" {
		return false
	}
	for _, b := range branchBatches {
		if b.TrainPosition == 0 {
			return b.State == domain.BatchMerging &&
				b.BatchHeadSHA != "" &&
				strings.EqualFold(baseBranch.CommitID, b.BatchHeadSHA)
		}
	}
	for _, it := range itemByPR {
		if it.BaseBranch == batch.BaseBranch && it.BatchID == "" && it.State == domain.StateMerging {
			if (it.HeadSHA != "" && strings.EqualFold(baseBranch.CommitID, it.HeadSHA)) ||
				(batch.BaseSHA != "" && strings.EqualFold(baseBranch.CommitID, batch.BaseSHA)) {
				return true
			}
		}
	}
	return false
}

func (e *Engine) abortIfTrailingMembersChanged(ctx context.Context, owner, repo string, eff domain.EffectivePolicy, batch domain.QueueBatch, prByNum map[int]forge.PullRequest, itemByPR map[int]domain.QueueItem) bool {
	for _, prNum := range batch.MemberPRs {
		it, tracked := itemByPR[prNum]
		pr, open := prByNum[prNum]
		if !tracked || !open || pr.BaseBranch != batch.BaseBranch || it.BatchID != batch.ID {
			e.cascadeAbortBatchAndDescendants(ctx, owner, repo, batch, itemByPR,
				fmt.Sprintf("Member PR #%d left queue while speculative %s was active; rebuilding", prNum, domain.FormatCandidateRef(batch.ID)))
			return true
		}
		if strings.EqualFold(pr.HeadSHA, it.HeadSHA) {
			continue
		}
		reason := fmt.Sprintf("Member PR #%d changed to %s while speculative %s was active; rebuilding", prNum, shortSHA(pr.HeadSHA), domain.FormatCandidateRef(batch.ID))
		if !e.cascadeAbortBatchAndDescendants(ctx, owner, repo, batch, itemByPR, reason) {
			return true
		}
		if updated, ok := itemByPR[prNum]; ok {
			if next, kept := e.applyActivePushPolicy(ctx, owner, repo, eff, updated, pr, domain.StateQueued); kept {
				itemByPR[prNum] = next
			} else {
				delete(itemByPR, prNum)
			}
		}
		return true
	}
	return false
}

func (e *Engine) stepTrailingBatchWaitingCI(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
	batch domain.QueueBatch,
	itemByPR map[int]domain.QueueItem,
) bool {
	now := e.now()
	eval, err := evaluateVerifiedChecks(ctx, e.forge, owner, repo, batch.BaseBranch, batch.BatchHeadSHA, batch.BatchPRNumber, batch.StateEnteredAt, eff, now)
	if err != nil {
		batch.CIObservation = observeChecks(batch.CIObservation, CheckEvaluation{}, batch.BatchHeadSHA, batch.BaseSHA, batch.StateEnteredAt, now)
		_ = e.store.UpdateBatch(ctx, batch)
		e.logger.Warn("evaluate trailing batch checks failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
		return false
	}
	eval, retried := e.applyJobResilience(ctx, owner, repo, batch.BaseBranch, batch.BatchHeadSHA, batch.BatchPRNumber, true, batch.StateEnteredAt, eff, eval, now)
	if retried {
		batch.StateEnteredAt = now
	}
	if eval.Outcome == ChecksPassed {
		eval.Summary = fmt.Sprintf("[Train #%d] CI passed; waiting for predecessor", batch.TrainPosition)
		eval.SummaryKey = "ci.train_waiting_predecessor"
		eval.SummaryParams = map[string]string{"position": strconv.Itoa(batch.TrainPosition)}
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
	case ChecksPassed:
		return false
	case ChecksPending:
		label := fmt.Sprintf("Speculative %s", domain.FormatCandidateRef(batch.ID))
		if timedOut, msg := checkSplitCITimeout(eval, batch.StateEnteredAt, now, eff, label); timedOut {
			e.abortFailedTrailingBatch(ctx, owner, repo, batch, itemByPR, msg+" Requeuing until predecessor completes")
			return true
		}
	case ChecksFailed, ChecksMissing:
		e.abortFailedTrailingBatch(ctx, owner, repo, batch, itemByPR,
			fmt.Sprintf("Speculative %s failed CI (%s); waiting for predecessor before isolated verification", domain.FormatCandidateRef(batch.ID), eval.Summary))
		return true
	}
	return false
}

func (e *Engine) abortFailedTrailingBatch(
	ctx context.Context,
	owner, repo string,
	batch domain.QueueBatch,
	itemByPR map[int]domain.QueueItem,
	reason string,
) {
	for _, prNum := range batch.MemberPRs {
		if it, ok := itemByPR[prNum]; ok {
			e.markDeferredConflict(batch.RepoFullName, batch.BaseBranch, batch.BaseSHA, prNum, it.HeadSHA)
		}
	}
	e.cascadeAbortBatchAndDescendants(ctx, owner, repo, batch, itemByPR, reason)
}

func (e *Engine) validateTrainPredecessor(
	batch domain.QueueBatch,
	branchBatches []domain.QueueBatch,
	itemByPR map[int]domain.QueueItem,
) (bool, string) {
	rootBaseSHA := findTrainRootBaseSHA(branchBatches)
	if batch.ParentBatchID != "" {
		return matchesParentBatch(batch, branchBatches), rootBaseSHA
	}
	if batch.TrainPosition == 1 {
		if serialBaseSHA, ok := findSerialTrainPredecessor(batch, itemByPR); ok {
			return true, serialBaseSHA
		}
	}
	return false, rootBaseSHA
}

func findTrainRootBaseSHA(branchBatches []domain.QueueBatch) string {
	for _, b := range branchBatches {
		if b.TrainPosition == 0 {
			return b.BaseSHA
		}
	}
	return ""
}

func matchesParentBatch(batch domain.QueueBatch, branchBatches []domain.QueueBatch) bool {
	for _, b := range branchBatches {
		if b.ID == batch.ParentBatchID && b.TrainPosition == batch.TrainPosition-1 {
			return strings.EqualFold(b.BatchHeadSHA, batch.BaseSHA)
		}
	}
	return false
}

func findSerialTrainPredecessor(batch domain.QueueBatch, itemByPR map[int]domain.QueueItem) (string, bool) {
	for _, it := range itemByPR {
		if it.BaseBranch != batch.BaseBranch || it.BatchID != "" {
			continue
		}
		if (it.State == domain.StateWaitingCI || it.State == domain.StateMerging) && strings.EqualFold(it.HeadSHA, batch.BaseSHA) {
			return it.BaseSHA, true
		}
	}
	return "", false
}

// ManualAbortBatch cancels all active speculative batches on owner/repo in reverse train order
// and returns members to the serial queue.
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
		if b.State == domain.BatchBuilding && b.BatchHeadSHA != "" {
			return fmt.Errorf("%w: %s is awaiting candidate readback", domain.ErrVersionConflict, domain.FormatCandidateRef(b.ID))
		}
		if b.State == domain.BatchMerging && b.LastError != "" {
			return fmt.Errorf("%w: %s has a pending merge intent", domain.ErrVersionConflict, domain.FormatCandidateRef(b.ID))
		}
	}
	for i := len(batches) - 1; i >= 0; i-- {
		b := batches[i]
		e.abortBatch(ctx, owner, repo, b, itemByPR, fmt.Sprintf("Manually aborted %s via console; switched members to serial queue", domain.FormatCandidateRef(b.ID)), true)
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
	fullName := owner + "/" + repo
	actorType, actorID, actorName := auth.ActorAuditIdentity(auth.ActorFromContext(ctx))
	reqID, ip := auth.RequestAuditMeta(ctx)
	_ = e.store.AppendSecurityAudit(ctx, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryRepo,
		Action:        domain.AuditActionRepoBatchPrereqsEnabled,
		Result:        domain.AuditResultSuccess,
		ActorType:     actorType,
		ActorID:       actorID,
		ActorName:     actorName,
		TargetType:    "repo",
		TargetID:      fullName,
		IPAddress:     ip,
		RequestID:     reqID,
		Summary:       "Enabled allow_fast_forward_only_merge, allow_manual_merge, and autodetect_manual_merge for batch mode",
		SummaryKey:    "audit_summary.batch_prereqs_enabled",
		SummaryParams: map[string]string{"repo": fullName},
		MetadataJSON: auth.MarshalAuditMetadata(map[string]any{
			"repo": fullName,
		}),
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
