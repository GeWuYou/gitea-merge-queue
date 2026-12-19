package scheduler

import (
	"context"
	"fmt"
	"strings"

	"github.com/GeWuYou/gitea-merge-queue/internal/domain"
)

// cancelQueuedPRCI cancels preempted pull_request workflow runs for non-active queued PRs
// when an active head or active batch is already holding the same (repo, baseBranch),
// freeing single-host runner capacity for the active pipeline.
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
