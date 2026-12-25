package scheduler

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/store"
)

const (
	preemptCancelCooldown   = 5 * time.Minute
	auditedCancelTTL        = 24 * time.Hour
	maxAuditedCancelEntries = 1024
	retriggerGracePeriod    = 30 * time.Second
)

type preemptedCIRetriggerResult int

const (
	preemptedNone preemptedCIRetriggerResult = iota
	preemptedRetriggered
	preemptedStopping
)

func (e *Engine) recentlyCancelledRun(repoFullName string, runID int64, now time.Time) bool {
	if runID <= 0 {
		return false
	}
	key := strings.ToLower(repoFullName) + "#" + strconv.FormatInt(runID, 10)
	e.cancelledRunsMu.Lock()
	defer e.cancelledRunsMu.Unlock()
	if exp, ok := e.cancelledRuns[key]; ok {
		if now.Before(exp) {
			return true
		}
		delete(e.cancelledRuns, key)
	}
	return false
}

func (e *Engine) markCancelledRun(repoFullName string, runID int64, now time.Time) {
	if runID <= 0 {
		return
	}
	key := strings.ToLower(repoFullName) + "#" + strconv.FormatInt(runID, 10)
	e.cancelledRunsMu.Lock()
	defer e.cancelledRunsMu.Unlock()
	if e.cancelledRuns == nil {
		e.cancelledRuns = make(map[string]time.Time)
	}
	for k, exp := range e.cancelledRuns {
		if !now.Before(exp) {
			delete(e.cancelledRuns, k)
		}
	}
	e.cancelledRuns[key] = now.Add(preemptCancelCooldown)
}

func (e *Engine) markAuditedCancelledRun(repoFullName string, runID int64, now time.Time) bool {
	if runID <= 0 {
		return true
	}
	key := strings.ToLower(repoFullName) + "#" + strconv.FormatInt(runID, 10)
	e.auditedCancelledMu.Lock()
	defer e.auditedCancelledMu.Unlock()
	if e.auditedCancelled == nil {
		e.auditedCancelled = make(map[string]time.Time)
	}
	if exp, ok := e.auditedCancelled[key]; ok && now.Before(exp) {
		return false
	}
	if len(e.auditedCancelled) >= maxAuditedCancelEntries {
		for k, exp := range e.auditedCancelled {
			if !now.Before(exp) {
				delete(e.auditedCancelled, k)
			}
		}
		if len(e.auditedCancelled) >= maxAuditedCancelEntries {
			clear(e.auditedCancelled)
		}
	}
	e.auditedCancelled[key] = now.Add(auditedCancelTTL)
	return true
}

func (e *Engine) markRetriggerGrace(repoFullName, headSHA string, now time.Time) {
	if strings.TrimSpace(headSHA) == "" {
		return
	}
	key := strings.ToLower(repoFullName) + "#" + strings.ToLower(strings.TrimSpace(headSHA))
	e.retriggerGraceMu.Lock()
	defer e.retriggerGraceMu.Unlock()
	if e.retriggerGrace == nil {
		e.retriggerGrace = make(map[string]time.Time)
	}
	for k, exp := range e.retriggerGrace {
		if !now.Before(exp) {
			delete(e.retriggerGrace, k)
		}
	}
	e.retriggerGrace[key] = now.Add(retriggerGracePeriod)
}

func (e *Engine) inRetriggerGrace(repoFullName, headSHA string, now time.Time) bool {
	if strings.TrimSpace(headSHA) == "" {
		return false
	}
	key := strings.ToLower(repoFullName) + "#" + strings.ToLower(strings.TrimSpace(headSHA))
	e.retriggerGraceMu.Lock()
	defer e.retriggerGraceMu.Unlock()
	if exp, ok := e.retriggerGrace[key]; ok {
		if now.Before(exp) {
			return true
		}
		delete(e.retriggerGrace, key)
	}
	return false
}

// List runs once per repository, only when a branch has preempted work.
func (e *Engine) cancelPreemptedRepoQueuedCI(ctx context.Context, owner, repo string) {
	fullName := owner + "/" + repo
	items, err := e.store.ListOpenQueueItemsByRepo(ctx, fullName)
	if err != nil || len(items) == 0 {
		return
	}
	batches, err := e.store.ListActiveBatchesByRepo(ctx, fullName)
	if err != nil {
		return
	}
	queuedBySHA := preemptedItemsBySHA(items, batches)
	if len(queuedBySHA) == 0 {
		return
	}

	runs, err := listActionRunsCached(ctx, e.forge, owner, repo, 30)
	if err != nil {
		e.logger.Debug("list action runs for queued PR cancellation failed", "repo", owner+"/"+repo, "error", err)
		return
	}
	now := e.now()
	for _, r := range runs {
		item, ok := e.preemptableQueuedRun(fullName, r, queuedBySHA, now)
		if !ok {
			continue
		}
		if err := e.forge.CancelActionRun(ctx, owner, repo, r.ID); err != nil {
			e.logger.Warn("cancel queued PR CI run failed",
				"repo", fullName, "pr", item.PRNumber, "run_id", r.ID, "error", err)
			continue
		}
		invalidateActionRunsCache(ctx)
		e.markCancelledRun(fullName, r.ID, now)
		if !e.markAuditedCancelledRun(fullName, r.ID, now) {
			continue
		}
		_ = e.store.AppendEvent(ctx, domain.AuditEvent{
			RepoFullName:  fullName,
			PRNumber:      item.PRNumber,
			Kind:          string(domain.QueueEventQueuedPRCICancelled),
			HeadSHA:       r.HeadSHA,
			Message:       fmt.Sprintf("Cancelled preempted PR #%d CI run #%d (%s) while active head/batch holds %s", item.PRNumber, r.RunNumber, r.Path, item.BaseBranch),
			MessageKey:    "event_msg.queued_pr_ci_cancelled",
			MessageParams: map[string]string{"pr": strconv.Itoa(item.PRNumber), "run": strconv.FormatInt(r.RunNumber, 10), "path": r.Path, "base": item.BaseBranch},
		})
	}
}

func preemptedItemsBySHA(items []domain.QueueItem, batches []domain.QueueBatch) map[string]domain.QueueItem {
	occupied := make(map[string]bool)
	activeBatches := make(map[string]bool)
	// Runs can lack a PR ref. Never attribute a shared SHA to one PR by iteration
	// order, especially if an active head on another branch needs the same CI.
	uses := make(map[string]int)
	for _, batch := range batches {
		occupied[batch.BaseBranch] = true
		activeBatches[batch.ID] = true
		uses[strings.ToLower(batch.BatchHeadSHA)]++
	}
	for _, item := range items {
		uses[strings.ToLower(item.HeadSHA)]++
		if item.State.IsActive() && item.BatchID == "" {
			occupied[item.BaseBranch] = true
		}
	}

	queued := make(map[string]domain.QueueItem)
	for _, item := range items {
		sha := strings.ToLower(item.HeadSHA)
		if sha == "" || uses[sha] != 1 || !occupied[item.BaseBranch] {
			continue
		}
		if item.State == domain.StateQueued || item.State == domain.StateWaitingDep ||
			(item.State.IsActive() && item.BatchID != "" && activeBatches[item.BatchID]) {
			queued[sha] = item
		}
	}
	return queued
}

func (e *Engine) preemptableQueuedRun(
	fullName string,
	r forge.ActionRun,
	queuedBySHA map[string]domain.QueueItem,
	now time.Time,
) (domain.QueueItem, bool) {
	if r.Event != "pull_request" && r.Event != "pull_request_sync" {
		return domain.QueueItem{}, false
	}
	if !isRunActiveStatus(r.Status) {
		return domain.QueueItem{}, false
	}
	shaKey := strings.ToLower(strings.TrimSpace(r.HeadSHA))
	if shaKey == "" || e.recentlyCancelledRun(fullName, r.ID, now) {
		return domain.QueueItem{}, false
	}
	item, ok := queuedBySHA[shaKey]
	return item, ok
}

// retriggerPreemptedCI re-runs pull_request workflow runs for an up-to-date PR promoted to head
// whose CI was previously cancelled by cancelQueuedPRCI on the same headSHA.
func (e *Engine) retriggerPreemptedCI(ctx context.Context, owner, repo string, prNumber int, headSHA string) preemptedCIRetriggerResult {
	if strings.TrimSpace(headSHA) == "" {
		return preemptedNone
	}
	fullName := owner + "/" + repo
	events, _, err := e.store.ListEvents(ctx, store.EventFilter{
		RepoFullName: fullName,
		PRNumber:     prNumber,
		Kind:         string(domain.QueueEventQueuedPRCICancelled),
		Limit:        50,
	})
	if err != nil || len(events) == 0 {
		return preemptedNone
	}
	wasCancelled := false
	for _, ev := range events {
		if strings.EqualFold(ev.HeadSHA, headSHA) {
			wasCancelled = true
			break
		}
	}
	if !wasCancelled {
		return preemptedNone
	}

	runs, err := listActionRunsCached(ctx, e.forge, owner, repo, 30)
	if err != nil {
		e.logger.Warn("list action runs for preempted CI rerun failed", "repo", fullName, "pr", prNumber, "error", err)
		return preemptedNone
	}
	latest := latestPRRunsByWorkflow(runs, headSHA)
	retriggered := 0
	stopping := false
	now := e.now()
	for _, r := range latest {
		if r.Status == "queued" || r.Status == "in_progress" || r.Status == "waiting" {
			stopping = true
			continue
		}
		if !strings.EqualFold(r.Status, "completed") || !strings.EqualFold(r.Conclusion, "cancelled") {
			continue
		}
		if err := e.forge.RerunActionRun(ctx, owner, repo, r.ID); err != nil {
			e.logger.Warn("rerun preempted PR CI failed", "repo", fullName, "pr", prNumber, "run_id", r.ID, "error", err)
			continue
		}
		invalidateActionRunsCache(ctx)
		e.markRetriggerGrace(fullName, headSHA, now)
		retriggered++
		_ = e.store.AppendEvent(ctx, domain.AuditEvent{
			RepoFullName:  fullName,
			PRNumber:      prNumber,
			Kind:          string(domain.QueueEventQueuedPRCIRetriggered),
			HeadSHA:       headSHA,
			Message:       fmt.Sprintf("Retriggered previously preempted CI run #%d (%s) for promoted PR #%d", r.RunNumber, r.Path, prNumber),
			MessageKey:    "event_msg.queued_pr_ci_retriggered",
			MessageParams: map[string]string{"run": strconv.FormatInt(r.RunNumber, 10), "path": r.Path, "pr": strconv.Itoa(prNumber)},
		})
	}
	if retriggered > 0 {
		return preemptedRetriggered
	}
	if stopping {
		return preemptedStopping
	}
	return preemptedNone
}
