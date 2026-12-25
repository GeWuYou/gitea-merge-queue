package scheduler

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

func manualRetryBypassKey(fullName string, prNumber int) string {
	return strings.ToLower(strings.TrimSpace(fullName)) + "#" + strconv.Itoa(prNumber)
}

func (e *Engine) markManualRetryBypass(fullName string, prNumber int, headSHA string) {
	sha := strings.TrimSpace(headSHA)
	if sha == "" {
		return
	}
	e.manualRetryBypassMu.Lock()
	if e.manualRetryBypass == nil {
		e.manualRetryBypass = make(map[string]string)
	}
	e.manualRetryBypass[manualRetryBypassKey(fullName, prNumber)] = sha
	e.manualRetryBypassMu.Unlock()
}

func (e *Engine) hasManualRetryBypass(fullName string, prNumber int, headSHA string) bool {
	sha := strings.TrimSpace(headSHA)
	if sha == "" {
		return false
	}
	e.manualRetryBypassMu.Lock()
	defer e.manualRetryBypassMu.Unlock()
	if e.manualRetryBypass == nil {
		return false
	}
	recorded, ok := e.manualRetryBypass[manualRetryBypassKey(fullName, prNumber)]
	return ok && strings.EqualFold(recorded, sha)
}

func (e *Engine) clearManualRetryBypass(fullName string, prNumber int) {
	e.manualRetryBypassMu.Lock()
	if e.manualRetryBypass != nil {
		delete(e.manualRetryBypass, manualRetryBypassKey(fullName, prNumber))
	}
	e.manualRetryBypassMu.Unlock()
}

type repoActionRunsCache struct {
	loaded bool
	runs   []forge.ActionRun
	err    error
}

func (c *repoActionRunsCache) get(ctx context.Context, fc forge.Client, owner, repo string) ([]forge.ActionRun, error) {
	if !c.loaded {
		c.loaded = true
		c.runs, c.err = listActionRunsCached(ctx, fc, owner, repo, 30)
	}
	return c.runs, c.err
}

// isHeadCIDefinitivelyFailed checks whether pr.HeadSHA has a definitively failed CI verdict
// (completed failed/timed_out/cancelled latest Actions run or failed/error latest commit status)
// with no active/pending CI currently running. Transient forge errors fail open.
func (e *Engine) isHeadCIDefinitivelyFailed(
	ctx context.Context,
	owner, repo string,
	pr forge.PullRequest,
	runsCache *repoActionRunsCache,
) (bool, string) {
	headSHA := strings.TrimSpace(pr.HeadSHA)
	if headSHA == "" {
		return false, ""
	}
	runs, runsErr := runsCache.get(ctx, e.forge, owner, repo)
	if runsErr == nil {
		if active, failed, reason := evaluateHeadActionRuns(runs, headSHA); active {
			return false, ""
		} else if failed {
			return true, reason
		}
	} else {
		e.logger.Debug("pre-enqueue actions run lookup failed; continuing with commit status", "repo", owner+"/"+repo, "pr", pr.Number, "error", runsErr)
	}

	combined, statusErr := e.forge.GetCombinedStatus(ctx, owner, repo, headSHA)
	if statusErr != nil {
		e.logger.Debug("pre-enqueue commit status lookup failed; failing open", "repo", owner+"/"+repo, "pr", pr.Number, "error", statusErr)
		return false, ""
	}
	return evaluateHeadCommitStatus(combined)
}

func evaluateHeadActionRuns(runs []forge.ActionRun, headSHA string) (active bool, failed bool, reason string) {
	prRuns := latestPRRunsByWorkflow(runs, headSHA)
	for _, r := range prRuns {
		if isActiveRunStatus(r.Status) {
			return true, false, ""
		}
	}
	for _, r := range prRuns {
		if strings.EqualFold(r.Status, "completed") && isFailedConclusion(r.Conclusion) {
			return false, true, fmt.Sprintf("PR head CI is currently failing (Actions run #%d concluded with %s)", r.RunNumber, r.Conclusion)
		}
	}
	return false, false, ""
}

func evaluateHeadCommitStatus(combined forge.CombinedStatus) (bool, string) {
	statusByCtx, _ := indexLatestCommitStatuses(combined.Statuses)
	if len(statusByCtx) == 0 {
		if isFailureStatus(combined.State) {
			return true, fmt.Sprintf("PR head CI is currently failing (combined status %s)", combined.State)
		}
		return false, ""
	}
	for _, st := range statusByCtx {
		if isPendingCommitStatus(st.Status) {
			return false, ""
		}
	}
	for ctxName, st := range statusByCtx {
		if isFailureStatus(st.Status) {
			return true, fmt.Sprintf("PR head CI is currently failing (%s=%s)", ctxName, st.Status)
		}
	}
	return false, ""
}

func isActiveRunStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "queued", "in_progress", "waiting":
		return true
	default:
		return false
	}
}

func isPendingCommitStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "pending", "queued", "in_progress", "running", "waiting":
		return true
	default:
		return false
	}
}

// isolateBatchCandidatesByAuthorClass prevents mixing configured bot_authors PRs into
// the same batch as non-bot (human) PRs. The lead PR determines whether the batch is
// human-only or bot-only.
func isolateBatchCandidatesByAuthorClass(eff domain.EffectivePolicy, candidates []domain.QueueItem) []domain.QueueItem {
	if len(eff.BotAuthors) == 0 || len(candidates) <= 1 {
		return candidates
	}
	leadIsBot := eff.IsBotAuthor(candidates[0].Author)
	filtered := make([]domain.QueueItem, 0, len(candidates))
	for _, cand := range candidates {
		if eff.IsBotAuthor(cand.Author) == leadIsBot {
			filtered = append(filtered, cand)
		}
	}
	return filtered
}
