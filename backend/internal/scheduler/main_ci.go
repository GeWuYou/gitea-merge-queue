package scheduler

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

// cancelSupersededMainCI cancels redundant intermediate push-to-main workflow runs
// ONLY when more PRs remain queued behind the just-merged PR, preserving the final
// merged main verification run once the queue drains.
func (e *Engine) cancelSupersededMainCI(
	ctx context.Context,
	owner, repo, baseBranch, mergeCommitSHA string,
	prNumber int,
	workflows []string,
) {
	if mergeCommitSHA == "" || len(workflows) == 0 {
		return
	}
	delays := e.cancelPollDelays
	if len(delays) == 0 {
		delays = []time.Duration{3 * time.Second, 6 * time.Second, 10 * time.Second}
	}

	cancelled := make(map[int64]bool)
	for _, wait := range delays {
		if !waitForCancelPoll(ctx, wait) {
			return
		}
		runs, err := e.forge.ListActionRuns(ctx, owner, repo, 20)
		if err != nil {
			e.logger.Warn("list runs for superseded main cancellation failed",
				"repo", owner+"/"+repo, "sha", shortSHA(mergeCommitSHA), "error", err)
			return
		}
		if e.cancelMatchingMainRuns(ctx, owner, repo, baseBranch, mergeCommitSHA, prNumber, workflows, runs, cancelled) && len(cancelled) > 0 {
			return
		}
	}
}

func waitForCancelPoll(ctx context.Context, wait time.Duration) bool {
	if wait <= 0 {
		return true
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(wait):
		return true
	}
}

func (e *Engine) cancelMatchingMainRuns(
	ctx context.Context,
	owner, repo, baseBranch, mergeCommitSHA string,
	prNumber int,
	workflows []string,
	runs []forge.ActionRun,
	cancelled map[int64]bool,
) bool {
	matchedAny := false
	for _, r := range runs {
		if cancelled[r.ID] || !isSupersededMainPushRun(r, baseBranch, mergeCommitSHA, workflows) {
			continue
		}
		matchedAny = true
		if !isRunActiveStatus(r.Status) {
			continue
		}
		if err := e.forge.CancelActionRun(ctx, owner, repo, r.ID); err != nil {
			e.logger.Warn("cancel superseded main CI run failed",
				"repo", owner+"/"+repo, "run_id", r.ID, "error", err)
			continue
		}
		cancelled[r.ID] = true
		_ = e.store.AppendEvent(ctx, domain.AuditEvent{
			RepoFullName:  owner + "/" + repo,
			PRNumber:      prNumber,
			Kind:          string(domain.QueueEventSupersededMainCICancelled),
			HeadSHA:       mergeCommitSHA,
			Message:       fmt.Sprintf("Cancelled intermediate %s push run #%d (%s) while queue still has waiting PRs", baseBranch, r.RunNumber, r.Path),
			MessageKey:    "event_msg.main_ci_cancelled",
			MessageParams: map[string]string{"base": baseBranch, "run": strconv.FormatInt(r.RunNumber, 10), "path": r.Path},
		})
	}
	return matchedAny
}

func isSupersededMainPushRun(r forge.ActionRun, baseBranch, mergeCommitSHA string, workflows []string) bool {
	if !strings.EqualFold(r.HeadSHA, mergeCommitSHA) || r.Event != "push" {
		return false
	}
	if r.HeadBranch != "" && r.HeadBranch != baseBranch {
		return false
	}
	return matchesWorkflowPath(r.Path, workflows)
}

func isRunActiveStatus(status string) bool {
	return status == "queued" || status == "in_progress" || status == "waiting"
}

func matchesWorkflowPath(runPath string, workflows []string) bool {
	// Gitea path format example: "ci.yml@refs/heads/main" or ".gitea/workflows/ci.yml@refs/heads/main"
	clean := runPath
	if idx := strings.Index(clean, "@"); idx >= 0 {
		clean = clean[:idx]
	}
	base := strings.ToLower(filepath.Base(clean))
	for _, wf := range workflows {
		if strings.EqualFold(strings.TrimSpace(wf), base) {
			return true
		}
	}
	return false
}
