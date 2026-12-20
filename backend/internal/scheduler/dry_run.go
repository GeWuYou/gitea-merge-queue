package scheduler

import (
	"context"
	"strings"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

const dryRunSummaryPrefix = "[dry-run] "

func clearDryRunObservation(item *domain.QueueItem) {
	if strings.HasPrefix(item.LastCISummary, dryRunSummaryPrefix) {
		item.LastCISummary = ""
		item.LastCISummaryKey = ""
		item.LastCISummaryParams = nil
		item.LastCIURL = ""
	}
}

func (e *Engine) observeDryRun(ctx context.Context, owner, repo string, eff domain.EffectivePolicy, items []domain.QueueItem, pulls map[int]forge.PullRequest) {
	decision := e.strategy.SelectNext(eff, items)
	if decision.Promote == nil {
		return
	}
	item := *decision.Promote
	pr, ok := pulls[item.PRNumber]
	if !ok || pr.HeadSHA != item.HeadSHA || pr.BaseBranch != item.BaseBranch {
		return
	}
	base, err := e.forge.GetBranch(ctx, owner, repo, item.BaseBranch)
	if err != nil {
		e.logger.Warn("read target for dry-run observation failed", "repo", item.RepoFullName, "error", err)
		return
	}

	kind := string(domain.QueueEventDryRunCheck)
	var summary, ciURL string
	switch {
	case pr.MergeBase == "" || !strings.EqualFold(pr.MergeBase, base.CommitID):
		summary = "A branch update or candidate build is needed before checks can be verified"
	case !pr.Mergeable:
		summary = "Forge has not confirmed that the pull request can be merged"
	default:
		eval, err := EvaluateChecks(ctx, e.forge, owner, repo, item.BaseBranch, item.HeadSHA, item.StateEnteredAt, eff, e.now())
		if err != nil {
			e.logger.Warn("read checks for dry-run observation failed", "repo", item.RepoFullName, "pr", item.PRNumber, "error", err)
			return
		}
		summary, ciURL = eval.Summary, eval.URL
		if eval.Outcome == ChecksPassed {
			kind = string(domain.QueueEventDryRunMergeReady)
			summary = "Current pull request checks passed; live merge verification is still required"
		}
	}
	summary = dryRunSummaryPrefix + summary
	if item.BaseSHA == base.CommitID && item.LastCISummary == summary && item.LastCIURL == ciURL {
		return
	}
	item.BaseSHA = base.CommitID
	item.LastCISummary = summary
	item.LastCISummaryKey = ""
	item.LastCISummaryParams = nil
	item.LastCIURL = ciURL
	item.UpdatedAt = e.now()
	if err := e.store.UpdateQueueItem(ctx, item); err != nil {
		e.logger.Warn("record dry-run observation failed", "repo", item.RepoFullName, "pr", item.PRNumber, "error", err)
		return
	}
	_ = e.store.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName: item.RepoFullName,
		PRNumber:     item.PRNumber,
		Kind:         kind,
		FromState:    string(item.State),
		ToState:      string(item.State),
		HeadSHA:      item.HeadSHA,
		Message:      summary,
	})
}
