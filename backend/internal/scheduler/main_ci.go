package scheduler

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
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
		if wait > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
		runs, err := e.forge.ListActionRuns(ctx, owner, repo, 20)
		if err != nil {
			e.logger.Warn("list runs for superseded main cancellation failed",
				"repo", owner+"/"+repo, "sha", shortSHA(mergeCommitSHA), "error", err)
			return
		}
		matchedAny := false
		for _, r := range runs {
			if cancelled[r.ID] {
				continue
			}
			if !strings.EqualFold(r.HeadSHA, mergeCommitSHA) {
				continue
			}
			if r.Event != "push" {
				continue
			}
			if r.HeadBranch != "" && r.HeadBranch != baseBranch {
				continue
			}
			if !matchesWorkflowPath(r.Path, workflows) {
				continue
			}
			matchedAny = true
			if r.Status != "queued" && r.Status != "in_progress" && r.Status != "waiting" {
				continue
			}
			if err := e.forge.CancelActionRun(ctx, owner, repo, r.ID); err != nil {
				e.logger.Warn("cancel superseded main CI run failed",
					"repo", owner+"/"+repo, "run_id", r.ID, "error", err)
				continue
			}
			cancelled[r.ID] = true
			_ = e.store.AppendEvent(ctx, domain.AuditEvent{
				RepoFullName: owner + "/" + repo,
				PRNumber:     prNumber,
				Kind:         string(domain.QueueEventSupersededMainCICancelled),
				HeadSHA:      mergeCommitSHA,
				Message:      fmt.Sprintf("Cancelled intermediate %s push run #%d (%s) while queue still has waiting PRs", baseBranch, r.RunNumber, r.Path),
			})
		}
		if matchedAny && len(cancelled) > 0 {
			return
		}
	}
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
