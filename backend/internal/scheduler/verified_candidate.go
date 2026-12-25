package scheduler

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/gitops"
)

const verifiedMergeMethod = "fast-forward-only"

var errVerifiedProtectionMissing = errors.New("verified fast-forward requires named branch status checks with administrator override blocked")

func (e *Engine) usesVerifiedFastForward(eff domain.EffectivePolicy) bool {
	if eff.MergeMethod != verifiedMergeMethod {
		return false
	}
	if _, ok := e.forge.(forge.CapabilityProvider); !ok {
		if _, err := forge.ParseType(e.forgeType); err != nil {
			return false
		}
	}
	return forge.CapabilitiesOf(e.forge, e.forgeType).SupportsVerifiedFF
}

// actionRunMatchesPull ties a PR-triggered run to the PR identity and exact
// SHA. Gitea also carries the PR identity in the checkout ref.
func actionRunMatchesPull(run forge.ActionRun, number int, headSHA string) bool {
	if number <= 0 || headSHA == "" || !strings.EqualFold(run.HeadSHA, headSHA) ||
		(run.Event != "pull_request" && run.Event != "pull_request_sync") {
		return false
	}
	ref := fmt.Sprintf("refs/pull/%d/head", number)
	_, pathRef, hasPathRef := strings.Cut(run.Path, "@")
	if hasPathRef && strings.HasPrefix(pathRef, "refs/pull/") {
		return pathRef == ref
	}
	if strings.HasPrefix(run.HeadBranch, "refs/pull/") {
		return run.HeadBranch == ref
	}
	return slices.Contains(run.PullNumbers, number)
}

func (e *Engine) cancelCandidateRuns(ctx context.Context, owner, repo string, batch domain.QueueBatch) {
	if batch.BatchPRNumber <= 0 || batch.BatchHeadSHA == "" {
		return
	}
	cancelled := make(map[int64]bool)
	if e.cancelCandidateRunsOnce(ctx, owner, repo, batch, cancelled) {
		return
	}
	// Gitea can enqueue a run after an abort was received. Give delayed or
	// temporarily unreadable runs a bounded period to appear after closing.
	e.startBg(func() {
		bgCtx, cancel := context.WithTimeout(e.baseCtx, 40*time.Second)
		defer cancel()
		for _, delay := range []time.Duration{3 * time.Second, 8 * time.Second, 15 * time.Second} {
			timer := time.NewTimer(delay)
			select {
			case <-bgCtx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			if e.cancelCandidateRunsOnce(bgCtx, owner, repo, batch, cancelled) {
				return
			}
		}
	})
}

func (e *Engine) cancelCandidateRunsOnce(ctx context.Context, owner, repo string, batch domain.QueueBatch, cancelled map[int64]bool) bool {
	runs, err := e.forge.ListActionRuns(ctx, owner, repo, 50)
	if err != nil {
		e.logger.Warn("list obsolete candidate runs failed", "repo", batch.RepoFullName, "batch", batch.ID, "error", err)
		return false
	}
	matched, failed := false, false
	for _, run := range runs {
		if run.ID <= 0 || !actionRunMatchesPull(run, batch.BatchPRNumber, batch.BatchHeadSHA) {
			continue
		}
		matched = true
		if cancelled[run.ID] {
			continue
		}
		switch run.Status {
		case "queued", "in_progress", "waiting":
			if err := e.forge.CancelActionRun(ctx, owner, repo, run.ID); err != nil {
				failed = true
				e.logger.Warn("cancel obsolete candidate run failed", "repo", batch.RepoFullName, "batch", batch.ID, "run_id", run.ID, "error", err)
				continue
			}
			cancelled[run.ID] = true
			_ = e.store.AppendEvent(ctx, domain.AuditEvent{
				RepoFullName:  batch.RepoFullName,
				PRNumber:      batch.BatchPRNumber,
				Kind:          string(domain.QueueEventCandidateCICancelled),
				HeadSHA:       batch.BatchHeadSHA,
				Message:       fmt.Sprintf("Cancelled obsolete candidate Actions run #%d", run.RunNumber),
				MessageKey:    "event_msg.candidate_ci_cancelled",
				MessageParams: map[string]string{"run": strconv.FormatInt(run.RunNumber, 10)},
			})
		}
	}
	return matched && !failed
}

func (e *Engine) handleVerifiedHead(
	ctx context.Context, owner, repo string, repoInfo forge.Repository,
	eff domain.EffectivePolicy, item domain.QueueItem,
	pr forge.PullRequest, base forge.Branch,
) {
	if !repoInfo.AllowFastForwardOnlyMerge || e.gitBuilder == nil {
		e.eject(ctx, owner, repo, eff, item, domain.EjectMergeRejected,
			"Verified fast-forward requires Git candidate support and fast-forward-only merges in Gitea", "")
		return
	}
	if _, err := requiredActionsContexts(ctx, e.forge, owner, repo, pr.BaseBranch, eff); err != nil {
		e.logger.Warn("verify PR target protection failed", "repo", item.RepoFullName, "pr", item.PRNumber, "error", err)
		if errors.Is(err, errVerifiedProtectionMissing) {
			e.eject(ctx, owner, repo, eff, item, domain.EjectMergeRejected, err.Error(), "")
			return
		}
		setItemLastError(&item, err.Error(), "queue_err.raw_detail", rawDetailParams(err.Error()))
		item.UpdatedAt = e.now()
		_ = e.store.UpdateQueueItem(ctx, item)
		return
	}

	item.HeadSHA = pr.HeadSHA
	item.BaseSHA = base.CommitID
	input := gitops.BatchPRInput{PRNumber: pr.Number, HeadSHA: pr.HeadSHA}
	firstParent := false
	if strings.EqualFold(pr.MergeBase, base.CommitID) {
		var err error
		firstParent, err = e.gitBuilder.HasFirstParent(ctx, owner, repo, pr.BaseBranch, base.CommitID, input)
		if err != nil {
			e.logger.Warn("verify PR first-parent history failed", "repo", item.RepoFullName, "pr", item.PRNumber, "error", err)
			return
		}
	}
	if firstParent {
		item.CIStartedAt = e.now()
		switch e.retriggerPreemptedCI(ctx, owner, repo, item.PRNumber, pr.HeadSHA) {
		case preemptedStopping:
			item.UpdatedAt = e.now()
			_ = e.store.UpdateQueueItem(ctx, item)
			e.scheduleDelayedWake(owner, repo, 5*time.Second)
			return
		case preemptedRetriggered:
			e.transitionLocalized(ctx, &item, domain.StateWaitingCI, domain.QueueEventUpToDateCIRetriggered, "Restarted previously preempted CI of the verified PR head", "event_msg.up_to_date_ci_retriggered", map[string]string{"base": pr.BaseBranch})
			e.scheduleDelayedWake(owner, repo, 5*time.Second)
			return
		}
		e.transitionLocalized(ctx, &item, domain.StateWaitingCI, domain.QueueEventUpToDate, "Verifying CI of the original PR head", "event_msg.up_to_date", map[string]string{"base": pr.BaseBranch})
		e.stepWaitingCI(ctx, owner, repo, repoInfo, eff, item, pr, base)
		return
	}

	compatible, reason, _ := e.checkBatchCompatibility(ctx, owner, repo, repoInfo, pr.BaseBranch, "merge")
	if !repoInfo.AutodetectManualMerge {
		msg := "Verified fast-forward for behind-base PRs requires autodetect_manual_merge enabled on the repository"
		e.logger.Warn("single-PR candidate requires automatic detection of manually merged PRs", "repo", item.RepoFullName, "pr", item.PRNumber)
		e.eject(ctx, owner, repo, eff, item, domain.EjectMergeRejected, msg, "")
		return
	}
	if !compatible {
		msg := fmt.Sprintf("Single-PR candidate is not compatible with repository protection: %s", reason)
		e.logger.Warn("single-PR candidate is not compatible with repository protection", "repo", item.RepoFullName, "pr", item.PRNumber, "reason", reason)
		e.eject(ctx, owner, repo, eff, item, domain.EjectMergeRejected, msg, "")
		return
	}
	e.startCandidate(ctx, owner, repo, eff, []domain.QueueItem{item}, pr.BaseBranch, true)
}

// handleVerifiedPush preserves the repository's push policy when an exact-SHA
// candidate becomes obsolete. The head is always recorded before ejecting it.
func (e *Engine) handleVerifiedPush(
	ctx context.Context, owner, repo string, eff domain.EffectivePolicy,
	item domain.QueueItem, pr forge.PullRequest, reverifyState domain.QueueState,
) {
	if _, kept := e.applyActivePushPolicy(ctx, owner, repo, eff, item, pr, reverifyState); !kept {
		return
	}
	if e.usesVerifiedFastForward(eff) {
		e.abortSpeculativeDescendants(ctx, owner, repo, item.BaseBranch, 0, nil,
			fmt.Sprintf("Predecessor PR #%d head changed; rebuilding speculative train", pr.Number))
	}
	e.NotifyRepo(owner, repo)
}

// requiredActionsContexts requires Gitea to enforce checks independently of the queue.
func requiredActionsContexts(ctx context.Context, client forge.Client, owner, repo, branch string, eff domain.EffectivePolicy) ([]string, error) {
	protections, err := client.ListBranchProtections(ctx, owner, repo)
	if err != nil {
		return nil, err
	}
	var contexts []string
	for _, bp := range protections {
		pattern := bp.RuleName
		if pattern == "" {
			pattern = bp.BranchName
		}
		if !matchBranchRule(pattern, branch) {
			continue
		}
		if bp.EnableStatusCheck && bp.BlockAdminMergeOverride {
			contexts = append(contexts, bp.StatusCheckContexts...)
		}
		break // Gitea lists rules in effective priority order.
	}
	if len(contexts) == 0 {
		return nil, errVerifiedProtectionMissing
	}
	if eff.RequiredChecksMode == "explicit" {
		contexts = append(contexts, eff.ExplicitRequiredChecks...)
	}
	return contexts, nil
}

// evaluateVerifiedChecks binds every required context to a Gitea Actions job URL
// belonging to the exact PR and SHA. A status alone can never permit a merge.
func evaluateVerifiedChecks(
	ctx context.Context, client forge.Client, owner, repo, branch, sha string,
	number int, observedAt time.Time, eff domain.EffectivePolicy, now time.Time,
) (CheckEvaluation, error) {
	required, err := requiredActionsContexts(ctx, client, owner, repo, branch, eff)
	if err != nil {
		return CheckEvaluation{}, err
	}
	status, err := client.GetCombinedStatus(ctx, owner, repo, sha)
	if err != nil {
		return CheckEvaluation{}, err
	}
	runs, err := listActionRunsCached(ctx, client, owner, repo, 50)
	if err != nil {
		return CheckEvaluation{}, err
	}
	runs = latestMatchingPullRuns(runs, number, sha)
	byContext, _ := indexLatestCommitStatuses(status.Statuses)

	var successURL string
	for _, pattern := range required {
		eval, urlStr, verified, err := evaluateVerifiedContext(ctx, client, owner, repo, pattern, byContext, runs, observedAt, eff, now)
		if err != nil {
			return CheckEvaluation{}, err
		}
		if !verified {
			return eval, nil
		}
		successURL = urlStr
	}
	return CheckEvaluation{
		Outcome:       ChecksPassed,
		Summary:       fmt.Sprintf("All %d required Actions checks verified for PR #%d", len(required), number),
		SummaryKey:    "ci.all_required_actions_verified",
		SummaryParams: map[string]string{"count": strconv.Itoa(len(required)), "pr": strconv.Itoa(number)},
		URL:           successURL,
	}, nil
}

func latestMatchingPullRuns(runs []forge.ActionRun, number int, sha string) []forge.ActionRun {
	// Limit latest-per-workflow selection to this PR before comparing attempts.
	var matching []forge.ActionRun
	for _, run := range runs {
		if actionRunMatchesPull(run, number, sha) {
			matching = append(matching, run)
		}
	}
	return latestPRRunsByWorkflow(matching, sha)
}

func evaluateVerifiedContext(
	ctx context.Context,
	client forge.Client,
	owner, repo, pattern string,
	byContext map[string]forge.CommitStatus,
	runs []forge.ActionRun,
	observedAt time.Time,
	eff domain.EffectivePolicy,
	now time.Time,
) (CheckEvaluation, string, bool, error) {
	if st, ok := findStatus(byContext, pattern); ok {
		eval, urlStr, matched, verified, err := verifyStatusAgainstRuns(ctx, client, owner, repo, pattern, st, runs)
		if err != nil || matched {
			return eval, urlStr, verified, err
		}
	}
	if now.Sub(observedAt) >= time.Duration(eff.CIAppearTimeoutSec)*time.Second {
		return CheckEvaluation{
			Outcome:       ChecksMissing,
			Summary:       fmt.Sprintf("Missing verified Actions run for required check %q", pattern),
			SummaryKey:    "ci.missing_verified_actions_run",
			SummaryParams: map[string]string{"check": pattern},
		}, "", false, nil
	}
	return CheckEvaluation{
		Outcome:            ChecksPending,
		AwaitingAppearance: true,
		Summary:            fmt.Sprintf("Waiting for verified Actions run for %q", pattern),
		SummaryKey:         "ci.waiting_verified_actions_run",
		SummaryParams:      map[string]string{"check": pattern},
	}, "", false, nil
}

func verifyStatusAgainstRuns(
	ctx context.Context,
	client forge.Client,
	owner, repo, pattern string,
	st forge.CommitStatus,
	runs []forge.ActionRun,
) (CheckEvaluation, string, bool, bool, error) {
	if st.CreatorID != 0 && st.CreatorID != -2 {
		return CheckEvaluation{}, "", false, false, nil
	}
	for _, run := range runs {
		jobID, match := actionsJobID(run.HTMLURL, st.TargetURL)
		if !match || run.ID <= 0 {
			continue
		}
		if isFailureStatus(st.Status) || isFailedConclusion(run.Conclusion) {
			return CheckEvaluation{
				Outcome:       ChecksFailed,
				Summary:       fmt.Sprintf("Required Actions check %q failed", pattern),
				SummaryKey:    "ci.required_check_failed",
				SummaryParams: map[string]string{"check": pattern},
				URL:           st.TargetURL,
				RunID:         run.ID,
			}, "", true, false, nil
		}
		if strings.EqualFold(st.Status, "success") && run.Status == "completed" && run.Conclusion == "success" {
			jobs, err := client.ListActionRunJobs(ctx, owner, repo, run.ID)
			if err != nil {
				return CheckEvaluation{}, "", false, false, err
			}
			if hasVerifiedCompletedJob(jobs, jobID, st.Context) {
				return CheckEvaluation{}, run.HTMLURL, true, true, nil
			}
		}
		return CheckEvaluation{
			Outcome:       ChecksPending,
			Summary:       fmt.Sprintf("Waiting for verified Actions job for %q", pattern),
			SummaryKey:    "ci.waiting_verified_actions_run",
			SummaryParams: map[string]string{"check": pattern},
			URL:           run.HTMLURL,
			RunID:         run.ID,
		}, "", true, false, nil
	}
	return CheckEvaluation{}, "", false, false, nil
}

func hasVerifiedCompletedJob(jobs []forge.ActionJob, jobID int64, statusContext string) bool {
	return slices.ContainsFunc(jobs, func(job forge.ActionJob) bool {
		return job.ID == jobID && job.Status == "completed" && job.Conclusion == "success" &&
			strings.HasSuffix(statusContext, " / "+job.Name+" (pull_request)")
	})
}

func actionsJobID(runURL, targetURL string) (int64, bool) {
	run, runErr := url.Parse(runURL)
	target, targetErr := url.Parse(targetURL)
	if runErr != nil || targetErr != nil || run.Path == "" || (target.Host != "" && target.Host != run.Host) {
		return 0, false
	}
	id, ok := strings.CutPrefix(target.Path, strings.TrimSuffix(run.Path, "/")+"/jobs/")
	if !ok {
		return 0, false
	}
	jobID, err := strconv.ParseInt(id, 10, 64)
	return jobID, err == nil && jobID > 0
}
