package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/store"
)

const (
	flakyRetryCooldown   = 20 * time.Second
	maxFlakyRetryEntries = 1024
	flakyRetryEntryTTL   = 24 * time.Hour
)

type flakyRetryEntry struct {
	count       int
	lastRetryAt time.Time
}

func flakyRetryKey(repoFullName, headSHA string, runID int64) string {
	return strings.ToLower(strings.TrimSpace(repoFullName)) + "#" +
		strings.ToLower(strings.TrimSpace(headSHA)) + "#" +
		strconv.FormatInt(runID, 10)
}

func (e *Engine) flakyRetryCount(ctx context.Context, fullName, headSHA string, runID int64, now time.Time) (int, bool) {
	key := flakyRetryKey(fullName, headSHA, runID)
	memCount := 0
	inCooldown := false
	e.flakyRetriesMu.Lock()
	if ent, ok := e.flakyRetries[key]; ok {
		memCount = ent.count
		if !ent.lastRetryAt.IsZero() && now.Sub(ent.lastRetryAt) < flakyRetryCooldown {
			inCooldown = true
		}
	}
	e.flakyRetriesMu.Unlock()

	dbCount := 0
	if events, _, err := e.store.ListEvents(ctx, store.EventFilter{
		RepoFullName: fullName,
		Kind:         string(domain.QueueEventCIFlakyRetried),
		Limit:        50,
	}); err == nil {
		for _, ev := range events {
			if !strings.EqualFold(ev.HeadSHA, headSHA) {
				continue
			}
			var meta struct {
				RunID int64 `json:"run_id"`
			}
			if json.Unmarshal([]byte(ev.DetailsJSON), &meta) == nil && meta.RunID == runID {
				dbCount++
			}
		}
	}
	return max(memCount, dbCount), inCooldown
}

func (e *Engine) recordFlakyRetryAttempt(fullName, headSHA string, runID int64, count int, now time.Time) {
	key := flakyRetryKey(fullName, headSHA, runID)
	e.flakyRetriesMu.Lock()
	defer e.flakyRetriesMu.Unlock()
	if e.flakyRetries == nil {
		e.flakyRetries = make(map[string]flakyRetryEntry)
	}
	if len(e.flakyRetries) >= maxFlakyRetryEntries {
		e.pruneFlakyRetriesLocked(now)
	}
	e.flakyRetries[key] = flakyRetryEntry{count: count, lastRetryAt: now}
}

func (e *Engine) pruneFlakyRetriesLocked(now time.Time) {
	for k, ent := range e.flakyRetries {
		if now.Sub(ent.lastRetryAt) > flakyRetryEntryTTL {
			delete(e.flakyRetries, k)
		}
	}
	if len(e.flakyRetries) < maxFlakyRetryEntries {
		return
	}
	var oldestKey string
	var oldestAt time.Time
	for k, ent := range e.flakyRetries {
		if oldestKey == "" || ent.lastRetryAt.Before(oldestAt) {
			oldestKey = k
			oldestAt = ent.lastRetryAt
		}
	}
	if oldestKey != "" {
		delete(e.flakyRetries, oldestKey)
	}
}

func isFlakyRetryEligible(eff domain.EffectivePolicy, retries int, failedJobs []forge.ActionJob) bool {
	if eff.CIFlakyRetryMax <= 0 || retries >= eff.CIFlakyRetryMax {
		return false
	}
	if len(failedJobs) == 0 || len(failedJobs) > eff.EffectiveCIFlakyRetryMaxFailedJobs() {
		return false
	}
	if len(eff.CIFlakyRetryJobPatterns) == 0 {
		return true
	}
	for _, job := range failedJobs {
		name := strings.ToLower(strings.TrimSpace(job.Name))
		matched := false
		for _, rawPat := range eff.CIFlakyRetryJobPatterns {
			pat := strings.ToLower(strings.TrimSpace(rawPat))
			if pat == "" {
				continue
			}
			if ok, err := path.Match(pat, name); err == nil && ok {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func (e *Engine) applyJobResilience(
	ctx context.Context,
	owner, repo, baseBranch, headSHA string,
	prNumber int,
	verifiedOnly bool,
	stageStart time.Time,
	eff domain.EffectivePolicy,
	eval CheckEvaluation,
	now time.Time,
) (CheckEvaluation, bool) {
	if eval.Outcome == ChecksPassed || eval.Outcome == ChecksMissing {
		return eval, false
	}
	inspectForPending := eff.CIEarlyFailFast || eff.CIFlakyRetryMax > 0 || eff.CIQueueWaitTimeoutMin > 0
	if eval.Outcome == ChecksPending && !inspectForPending {
		return eval, false
	}

	runs, err := listActionRunsCached(ctx, e.forge, owner, repo, 50)
	if err != nil || len(runs) == 0 {
		return eval, false
	}
	matchedRuns := matchCandidateRuns(runs, prNumber, headSHA, verifiedOnly)
	if len(matchedRuns) == 0 {
		return eval, false
	}
	if eval.RunID == 0 {
		eval.RunID = matchedRuns[0].ID
	}

	jobsByRun := make(map[int64][]forge.ActionJob, len(matchedRuns))
	allJobs := make([]forge.ActionJob, 0)
	for _, r := range matchedRuns {
		if r.ID <= 0 {
			continue
		}
		jobs, jErr := e.forge.ListActionRunJobs(ctx, owner, repo, r.ID)
		if jErr != nil {
			continue
		}
		jobsByRun[r.ID] = jobs
		allJobs = append(allJobs, jobs...)
	}

	if eval.Outcome == ChecksPending {
		return e.applyPendingJobResilience(ctx, owner, repo, baseBranch, headSHA, prNumber, stageStart, eff, eval, matchedRuns, jobsByRun, allJobs, now), false
	}
	return e.applyFailedJobResilience(ctx, owner, repo, headSHA, prNumber, eff, eval, matchedRuns, jobsByRun, now)
}

func matchCandidateRuns(runs []forge.ActionRun, prNumber int, headSHA string, verifiedOnly bool) []forge.ActionRun {
	if prNumber > 0 {
		if matched := latestMatchingPullRuns(runs, prNumber, headSHA); len(matched) > 0 {
			return matched
		}
		if verifiedOnly {
			return nil
		}
	}
	return latestPRRunsByWorkflow(runs, headSHA)
}

func (e *Engine) applyPendingJobResilience(
	ctx context.Context,
	owner, repo, baseBranch, headSHA string,
	prNumber int,
	stageStart time.Time,
	eff domain.EffectivePolicy,
	eval CheckEvaluation,
	matchedRuns []forge.ActionRun,
	jobsByRun map[int64][]forge.ActionJob,
	allJobs []forge.ActionJob,
	now time.Time,
) CheckEvaluation {
	waiting, waitSec, execStart := computeRunJobTiming(allJobs, stageStart, now)
	eval.WaitingForRunner = waiting
	eval.QueueWaitSec = waitSec
	eval.ExecStartedAt = execStart
	if waiting {
		eval.Summary = fmt.Sprintf("Waiting for CI runner (%ds)", waitSec)
		eval.SummaryKey = "ci.waiting_for_runner"
		eval.SummaryParams = map[string]string{"seconds": strconv.Itoa(waitSec)}
	}
	if !eff.CIEarlyFailFast && eff.CIFlakyRetryMax <= 0 {
		return eval
	}

	fullName := owner + "/" + repo
	var reqContexts []string
	if eff.CIEarlyFailFast {
		reqContexts, _ = resolveRequiredCheckContexts(ctx, e.forge, owner, repo, baseBranch, eff)
	}
	for _, r := range matchedRuns {
		if !strings.EqualFold(r.Status, "in_progress") {
			continue
		}
		jobs := jobsByRun[r.ID]
		failedJobs := collectFailedJobs(jobs)
		if len(failedJobs) == 0 {
			continue
		}
		retries, _ := e.flakyRetryCount(ctx, fullName, headSHA, r.ID, now)
		if isFlakyRetryEligible(eff, retries, failedJobs) {
			// Gitea requires the run to reach completed before rerun-failed-jobs can be called.
			return eval
		}
		if !eff.CIEarlyFailFast {
			continue
		}
		triggerJobs := filterEarlyFailFastJobs(failedJobs, jobs, reqContexts)
		if len(triggerJobs) == 0 {
			continue
		}
		return e.triggerEarlyFailFast(ctx, owner, repo, headSHA, prNumber, r, triggerJobs)
	}
	return eval
}

func (e *Engine) triggerEarlyFailFast(
	ctx context.Context,
	owner, repo, headSHA string,
	prNumber int,
	run forge.ActionRun,
	failedJobs []forge.ActionJob,
) CheckEvaluation {
	fullName := owner + "/" + repo
	summaries := summarizeFailedJobs(ctx, e.forge, owner, repo, failedJobs)
	if err := e.forge.CancelActionRun(ctx, owner, repo, run.ID); err != nil {
		e.logger.Warn("early fail-fast cancel run failed", "repo", fullName, "pr", prNumber, "run_id", run.ID, "error", err)
	} else {
		invalidateActionRunsCache(ctx)
	}
	jobNames := failedJobNamesCSV(failedJobs)
	runNum := strconv.FormatInt(run.RunNumber, 10)
	_ = e.store.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName:  fullName,
		PRNumber:      prNumber,
		Kind:          string(domain.QueueEventCIEarlyFailFast),
		HeadSHA:       headSHA,
		Message:       fmt.Sprintf("Cancelled Actions run #%s early after job failure: %s", runNum, jobNames),
		MessageKey:    "event_msg.ci_early_fail_fast",
		MessageParams: map[string]string{"run": runNum, "jobs": jobNames},
		DetailsJSON:   fmt.Sprintf(`{"run_id":%d,"failed_jobs":%d}`, run.ID, len(failedJobs)),
	})
	return CheckEvaluation{
		Outcome:       ChecksFailed,
		RunID:         run.ID,
		EarlyFailFast: true,
		FailedJobs:    summaries,
		URL:           firstJobOrRunURL(summaries, run.HTMLURL),
		Summary:       fmt.Sprintf("Job %s failed in Actions run #%s (cancelled early)", jobNames, runNum),
		SummaryKey:    "ci.early_job_failed",
		SummaryParams: map[string]string{"jobs": jobNames, "run": runNum},
	}
}

func (e *Engine) applyFailedJobResilience(
	ctx context.Context,
	owner, repo, headSHA string,
	prNumber int,
	eff domain.EffectivePolicy,
	eval CheckEvaluation,
	matchedRuns []forge.ActionRun,
	jobsByRun map[int64][]forge.ActionJob,
	now time.Time,
) (CheckEvaluation, bool) {
	targetRun, found := pickFailedRun(matchedRuns, eval.RunID, jobsByRun)
	if !found {
		return eval, false
	}
	eval.RunID = targetRun.ID
	fullName := owner + "/" + repo

	retries, inCooldown := e.flakyRetryCount(ctx, fullName, headSHA, targetRun.ID, now)
	if strings.EqualFold(targetRun.Status, "completed") && inCooldown {
		return CheckEvaluation{
			Outcome:       ChecksPending,
			RunID:         targetRun.ID,
			URL:           targetRun.HTMLURL,
			Summary:       fmt.Sprintf("Actions run #%d is queued", targetRun.RunNumber),
			SummaryKey:    "ci.actions_run_status",
			SummaryParams: map[string]string{"run": strconv.FormatInt(targetRun.RunNumber, 10), "status": "queued"},
		}, false
	}

	failedJobs := collectFailedJobs(jobsByRun[targetRun.ID])
	if strings.EqualFold(targetRun.Status, "completed") && isFlakyRetryEligible(eff, retries, failedJobs) {
		if diag, ok := e.forge.(forge.ActionJobDiagnostics); ok {
			err := diag.RerunFailedActionJobs(ctx, owner, repo, targetRun.ID)
			if err == nil {
				invalidateActionRunsCache(ctx)
				nextAttempt := retries + 1
				e.recordFlakyRetryAttempt(fullName, headSHA, targetRun.ID, nextAttempt, now)
				e.markRetriggerGrace(fullName, headSHA, now)
				jobNames := failedJobNamesCSV(failedJobs)
				runNum := strconv.FormatInt(targetRun.RunNumber, 10)
				_ = e.store.AppendEvent(ctx, domain.AuditEvent{
					RepoFullName: fullName,
					PRNumber:     prNumber,
					Kind:         string(domain.QueueEventCIFlakyRetried),
					HeadSHA:      headSHA,
					Message:      fmt.Sprintf("Auto-retried %d failed job(s) in Actions run #%s (%d/%d): %s", len(failedJobs), runNum, nextAttempt, eff.CIFlakyRetryMax, jobNames),
					MessageKey:   "event_msg.ci_flaky_retried",
					MessageParams: map[string]string{
						"count":   strconv.Itoa(len(failedJobs)),
						"run":     runNum,
						"attempt": strconv.Itoa(nextAttempt),
						"max":     strconv.Itoa(eff.CIFlakyRetryMax),
						"jobs":    jobNames,
					},
					DetailsJSON: fmt.Sprintf(`{"run_id":%d,"attempt":%d,"max_attempts":%d}`, targetRun.ID, nextAttempt, eff.CIFlakyRetryMax),
				})
				e.scheduleDelayedWake(owner, repo, 5*time.Second)
				return CheckEvaluation{
					Outcome:       ChecksPending,
					RunID:         targetRun.ID,
					URL:           targetRun.HTMLURL,
					Summary:       fmt.Sprintf("Actions run #%s is queued", runNum),
					SummaryKey:    "ci.actions_run_status",
					SummaryParams: map[string]string{"run": runNum, "status": "queued"},
				}, true
			}
			e.logger.Warn("rerun failed action jobs failed; falling through to normal failure handling",
				"repo", fullName, "pr", prNumber, "run_id", targetRun.ID, "error", err)
		}
	}

	if len(eval.FailedJobs) == 0 && len(failedJobs) > 0 {
		eval.FailedJobs = summarizeFailedJobs(ctx, e.forge, owner, repo, failedJobs)
		if eval.URL == "" {
			eval.URL = firstJobOrRunURL(eval.FailedJobs, targetRun.HTMLURL)
		}
	}
	return eval, false
}

func pickFailedRun(matchedRuns []forge.ActionRun, evalRunID int64, jobsByRun map[int64][]forge.ActionJob) (forge.ActionRun, bool) {
	if evalRunID > 0 {
		for _, r := range matchedRuns {
			if r.ID == evalRunID {
				return r, true
			}
		}
	}
	for _, r := range matchedRuns {
		if isFailedConclusion(r.Conclusion) || len(collectFailedJobs(jobsByRun[r.ID])) > 0 {
			return r, true
		}
	}
	return forge.ActionRun{}, false
}

// ManualRerunFailed triggers a rerun of failed Actions jobs for an active queue item or its active batch.
func (e *Engine) ManualRerunFailed(ctx context.Context, owner, repo string, prNumber int) error {
	fullName := owner + "/" + repo
	mu := e.repoMutex(fullName)
	mu.Lock()
	defer mu.Unlock()

	diag, ok := e.forge.(forge.ActionJobDiagnostics)
	if !ok {
		return fmt.Errorf("%w: forge adapter does not support rerunning failed jobs", domain.ErrVersionConflict)
	}
	item, err := e.store.GetOpenQueueItem(ctx, fullName, prNumber)
	if err != nil {
		return err
	}
	if item == nil {
		return domain.ErrNotFound
	}
	targetPR, targetSHA, activeBatch := e.resolveManualRerunTarget(ctx, fullName, *item)
	if strings.TrimSpace(targetSHA) == "" {
		return fmt.Errorf("%w: queue item PR #%d has no head commit SHA", domain.ErrVersionConflict, prNumber)
	}

	runs, err := e.forge.ListActionRuns(ctx, owner, repo, 50)
	if err != nil {
		return err
	}
	targetRun := findCompletedFailedRun(matchCandidateRuns(runs, targetPR, targetSHA, false))
	if targetRun == nil {
		return fmt.Errorf("%w: no completed failed Actions run found for PR #%d (%s)", domain.ErrVersionConflict, prNumber, shortSHA(targetSHA))
	}
	if err := diag.RerunFailedActionJobs(ctx, owner, repo, targetRun.ID); err != nil {
		return err
	}

	now := e.now()
	retries, _ := e.flakyRetryCount(ctx, fullName, targetSHA, targetRun.ID, now)
	e.recordFlakyRetryAttempt(fullName, targetSHA, targetRun.ID, retries+1, now)
	e.markRetriggerGrace(fullName, targetSHA, now)
	e.resetManualRerunDeadline(ctx, item, activeBatch, now)

	runNum := strconv.FormatInt(targetRun.RunNumber, 10)
	_ = e.store.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName:  fullName,
		PRNumber:      prNumber,
		Kind:          string(domain.QueueEventCIFlakyRetried),
		HeadSHA:       targetSHA,
		Actor:         auth.ActorUsername(ctx),
		Message:       fmt.Sprintf("Manually triggered rerun of failed jobs in Actions run #%s for PR #%d", runNum, prNumber),
		MessageKey:    "event_msg.manual_rerun_failed",
		MessageParams: map[string]string{"pr": strconv.Itoa(prNumber), "run": runNum},
		DetailsJSON:   fmt.Sprintf(`{"run_id":%d,"manual":true}`, targetRun.ID),
	})
	e.NotifyRepo(owner, repo)
	return nil
}

func (e *Engine) resolveManualRerunTarget(ctx context.Context, fullName string, item domain.QueueItem) (int, string, *domain.QueueBatch) {
	if item.BatchID == "" {
		return item.PRNumber, item.HeadSHA, nil
	}
	batches, err := e.store.ListActiveBatchesByRepo(ctx, fullName)
	if err != nil {
		return item.PRNumber, item.HeadSHA, nil
	}
	for i := range batches {
		if batches[i].ID == item.BatchID && batches[i].BatchPRNumber > 0 && batches[i].BatchHeadSHA != "" {
			return batches[i].BatchPRNumber, batches[i].BatchHeadSHA, &batches[i]
		}
	}
	return item.PRNumber, item.HeadSHA, nil
}

func findCompletedFailedRun(matched []forge.ActionRun) *forge.ActionRun {
	for i := range matched {
		if strings.EqualFold(matched[i].Status, "completed") && isFailedConclusion(matched[i].Conclusion) {
			return &matched[i]
		}
	}
	return nil
}

func (e *Engine) resetManualRerunDeadline(ctx context.Context, item *domain.QueueItem, activeBatch *domain.QueueBatch, now time.Time) {
	if activeBatch != nil && activeBatch.State == domain.BatchWaitingCI {
		activeBatch.StateEnteredAt = now
		activeBatch.UpdatedAt = now
		_ = e.store.UpdateBatch(ctx, *activeBatch)
		return
	}
	if item.State == domain.StateWaitingCI {
		item.StateEnteredAt = now
		item.CIStartedAt = now
		item.UpdatedAt = now
		_ = e.store.UpdateQueueItem(ctx, *item)
	}
}
