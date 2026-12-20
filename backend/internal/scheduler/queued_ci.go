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
	preemptCancelCooldown = 90 * time.Second
	retriggerGracePeriod  = 30 * time.Second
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

// cancelQueuedPRCI cancels preempted pull_request workflow runs for waiting queued PRs
// and active batch member PRs whose standalone runs are redundant while an active head
// or speculative batch holds the same (repo, baseBranch), freeing runner capacity.
func (e *Engine) cancelQueuedPRCI(
	ctx context.Context,
	owner, repo, baseBranch string,
	activeSHAs map[string]bool,
	queuedItems []domain.QueueItem,
) {
	queuedBySHA := indexQueuedItemsBySHA(baseBranch, activeSHAs, queuedItems)
	if len(queuedBySHA) == 0 {
		return
	}

	runs, err := e.forge.ListActionRuns(ctx, owner, repo, 30)
	if err != nil {
		e.logger.Debug("list action runs for queued PR cancellation failed", "repo", owner+"/"+repo, "error", err)
		return
	}
	fullName := owner + "/" + repo
	now := e.now()
	for _, r := range runs {
		item, ok := e.preemptableQueuedRun(fullName, r, activeSHAs, queuedBySHA, now)
		if !ok {
			continue
		}
		if err := e.forge.CancelActionRun(ctx, owner, repo, r.ID); err != nil {
			e.logger.Warn("cancel queued PR CI run failed",
				"repo", fullName, "pr", item.PRNumber, "run_id", r.ID, "error", err)
			continue
		}
		e.markCancelledRun(fullName, r.ID, now)
		_ = e.store.AppendEvent(ctx, domain.AuditEvent{
			RepoFullName:  fullName,
			PRNumber:      item.PRNumber,
			Kind:          string(domain.QueueEventQueuedPRCICancelled),
			HeadSHA:       r.HeadSHA,
			Message:       fmt.Sprintf("Cancelled preempted PR #%d CI run #%d (%s) while active head/batch holds %s", item.PRNumber, r.RunNumber, r.Path, baseBranch),
			MessageKey:    "event_msg.queued_pr_ci_cancelled",
			MessageParams: map[string]string{"pr": strconv.Itoa(item.PRNumber), "run": strconv.FormatInt(r.RunNumber, 10), "path": r.Path, "base": baseBranch},
		})
	}
}

func indexQueuedItemsBySHA(baseBranch string, activeSHAs map[string]bool, queuedItems []domain.QueueItem) map[string]domain.QueueItem {
	queuedBySHA := make(map[string]domain.QueueItem, len(queuedItems))
	for _, it := range queuedItems {
		if it.BaseBranch != baseBranch || it.HeadSHA == "" {
			continue
		}
		shaKey := strings.ToLower(it.HeadSHA)
		if activeSHAs[shaKey] {
			continue
		}
		queuedBySHA[shaKey] = it
	}
	return queuedBySHA
}

func (e *Engine) preemptableQueuedRun(
	fullName string,
	r forge.ActionRun,
	activeSHAs map[string]bool,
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
	if shaKey == "" || activeSHAs[shaKey] || e.recentlyCancelledRun(fullName, r.ID, now) {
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

	runs, err := e.forge.ListActionRuns(ctx, owner, repo, 30)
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
