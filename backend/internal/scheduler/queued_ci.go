package scheduler

import (
	"context"
	"fmt"
	"strings"

	"github.com/GeWuYou/gitea-merge-queue/internal/domain"
	"github.com/GeWuYou/gitea-merge-queue/internal/store"
)

// cancelQueuedPRCI cancels preempted pull_request workflow runs for waiting queued PRs
// and active batch member PRs whose standalone runs are redundant while an active head
// or speculative batch holds the same (repo, baseBranch), freeing runner capacity.
func (e *Engine) cancelQueuedPRCI(
	ctx context.Context,
	owner, repo, baseBranch string,
	activeSHAs map[string]bool,
	queuedItems []domain.QueueItem,
) {
	if len(queuedItems) == 0 {
		return
	}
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
	if len(queuedBySHA) == 0 {
		return
	}

	runs, err := e.forge.ListActionRuns(ctx, owner, repo, 30)
	if err != nil {
		e.logger.Debug("list action runs for queued PR cancellation failed", "repo", owner+"/"+repo, "error", err)
		return
	}
	for _, r := range runs {
		if r.Event != "pull_request" && r.Event != "pull_request_sync" {
			continue
		}
		if r.Status != "queued" && r.Status != "in_progress" && r.Status != "waiting" {
			continue
		}
		shaKey := strings.ToLower(strings.TrimSpace(r.HeadSHA))
		if shaKey == "" || activeSHAs[shaKey] {
			continue
		}
		item, ok := queuedBySHA[shaKey]
		if !ok {
			continue
		}
		if err := e.forge.CancelActionRun(ctx, owner, repo, r.ID); err != nil {
			e.logger.Warn("cancel queued PR CI run failed",
				"repo", owner+"/"+repo, "pr", item.PRNumber, "run_id", r.ID, "error", err)
			continue
		}
		_ = e.store.AppendEvent(ctx, domain.AuditEvent{
			RepoFullName: owner + "/" + repo,
			PRNumber:     item.PRNumber,
			Kind:         "queued_pr_ci_cancelled",
			HeadSHA:      r.HeadSHA,
			Message:      fmt.Sprintf("Cancelled preempted PR #%d CI run #%d (%s) while active head/batch holds %s", item.PRNumber, r.RunNumber, r.Path, baseBranch),
		})
	}
}

// retriggerPreemptedCI re-runs pull_request workflow runs for an up-to-date PR promoted to head
// whose CI was previously cancelled by cancelQueuedPRCI on the same headSHA.
// Returns true if at least one cancelled run was re-triggered.
func (e *Engine) retriggerPreemptedCI(ctx context.Context, owner, repo string, prNumber int, headSHA string) bool {
	if strings.TrimSpace(headSHA) == "" {
		return false
	}
	fullName := owner + "/" + repo
	events, _, err := e.store.ListEvents(ctx, store.EventFilter{
		RepoFullName: fullName,
		PRNumber:     prNumber,
		Kind:         "queued_pr_ci_cancelled",
		Limit:        10,
	})
	if err != nil || len(events) == 0 {
		return false
	}
	wasCancelled := false
	for _, ev := range events {
		if strings.EqualFold(ev.HeadSHA, headSHA) {
			wasCancelled = true
			break
		}
	}
	if !wasCancelled {
		return false
	}

	runs, err := e.forge.ListActionRuns(ctx, owner, repo, 30)
	if err != nil {
		e.logger.Warn("list action runs for preempted CI rerun failed", "repo", fullName, "pr", prNumber, "error", err)
		return false
	}
	latest := latestPRRunsByWorkflow(runs, headSHA)
	retriggered := 0
	for _, r := range latest {
		if !strings.EqualFold(r.Status, "completed") || !strings.EqualFold(r.Conclusion, "cancelled") {
			continue
		}
		if err := e.forge.RerunActionRun(ctx, owner, repo, r.ID); err != nil {
			e.logger.Warn("rerun preempted PR CI failed", "repo", fullName, "pr", prNumber, "run_id", r.ID, "error", err)
			continue
		}
		retriggered++
		_ = e.store.AppendEvent(ctx, domain.AuditEvent{
			RepoFullName: fullName,
			PRNumber:     prNumber,
			Kind:         "queued_pr_ci_retriggered",
			HeadSHA:      headSHA,
			Message:      fmt.Sprintf("Retriggered previously preempted CI run #%d (%s) for promoted PR #%d", r.RunNumber, r.Path, prNumber),
		})
	}
	return retriggered > 0
}
