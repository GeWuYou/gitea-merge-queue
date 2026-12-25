package scheduler

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

const maxFailedJobSummaries = 3

func cloneFailedJobs(in []domain.FailedJobSummary) []domain.FailedJobSummary {
	if len(in) == 0 {
		return nil
	}
	out := make([]domain.FailedJobSummary, len(in))
	copy(out, in)
	return out
}

func isFailedJob(job forge.ActionJob) bool {
	return strings.EqualFold(job.Status, "completed") && isFailedConclusion(job.Conclusion)
}

func collectFailedJobs(jobs []forge.ActionJob) []forge.ActionJob {
	var failed []forge.ActionJob
	for _, j := range jobs {
		if isFailedJob(j) {
			failed = append(failed, j)
		}
	}
	return failed
}

func jobMatchesRequiredContext(jobName string, requiredContexts []string) bool {
	name := strings.ToLower(strings.TrimSpace(jobName))
	if name == "" {
		return false
	}
	suffix := " / " + name + " (pull_request)"
	for _, rc := range requiredContexts {
		norm := strings.ToLower(strings.TrimSpace(rc))
		if norm == name || strings.HasSuffix(norm, suffix) {
			return true
		}
	}
	return false
}

// filterEarlyFailFastJobs excludes a sole required aggregator context job when
// multiple jobs exist in the workflow run so early fail-fast only fires on real
// upstream job failures while the run is still in progress.
func filterEarlyFailFastJobs(failedJobs, allJobs []forge.ActionJob, requiredContexts []string) []forge.ActionJob {
	if len(requiredContexts) != 1 || len(allJobs) <= 1 {
		return failedJobs
	}
	filtered := make([]forge.ActionJob, 0, len(failedJobs))
	for _, job := range failedJobs {
		if jobMatchesRequiredContext(job.Name, requiredContexts) {
			continue
		}
		filtered = append(filtered, job)
	}
	return filtered
}

func summarizeFailedJobs(ctx context.Context, fc forge.Client, owner, repo string, failedJobs []forge.ActionJob) []domain.FailedJobSummary {
	if len(failedJobs) == 0 {
		return nil
	}
	limit := min(len(failedJobs), maxFailedJobSummaries)
	diag, hasDiag := fc.(forge.ActionJobDiagnostics)
	out := make([]domain.FailedJobSummary, 0, limit)
	for _, job := range failedJobs[:limit] {
		summary := domain.FailedJobSummary{
			ID:         job.ID,
			Name:       job.Name,
			Conclusion: job.Conclusion,
			URL:        job.HTMLURL,
		}
		if hasDiag && job.ID > 0 {
			if logTail, err := diag.GetActionJobLog(ctx, owner, repo, job.ID); err == nil {
				summary.LogTail = logTail
			}
		}
		out = append(out, summary)
	}
	return out
}

func computeRunJobTiming(jobs []forge.ActionJob, stageStart, now time.Time) (waitingForRunner bool, queueWaitSec int, execStartedAt time.Time) {
	if len(jobs) == 0 {
		return false, 0, time.Time{}
	}
	epoch := time.Unix(0, 0).UTC()
	for _, j := range jobs {
		// Ignore jobs that already completed before this stage/rerun attempt began
		// (e.g. Gitea rerun-failed-jobs copies prior-attempt passed jobs with old started_at).
		if strings.EqualFold(j.Status, "completed") && !j.CompletedAt.IsZero() && j.CompletedAt.Before(stageStart) {
			continue
		}
		if !j.StartedAt.IsZero() && j.StartedAt.After(epoch) && (execStartedAt.IsZero() || j.StartedAt.Before(execStartedAt)) {
			execStartedAt = j.StartedAt
		}
	}
	if execStartedAt.IsZero() {
		waitSec := max(0, int(now.Sub(stageStart).Seconds()))
		return true, waitSec, time.Time{}
	}
	return false, 0, execStartedAt
}

// checkSplitCITimeout evaluates queue-wait vs execution timeouts when ci_queue_wait_timeout_min > 0.
func checkSplitCITimeout(eval CheckEvaluation, stageStart, now time.Time, eff domain.EffectivePolicy, targetLabel string) (bool, string) {
	if eff.CIQueueWaitTimeoutMin <= 0 {
		if now.Sub(stageStart) >= time.Duration(eff.CITimeoutMin)*time.Minute {
			return true, fmt.Sprintf("%s CI timed out after %d minutes.", targetLabel, eff.CITimeoutMin)
		}
		return false, ""
	}
	if eval.WaitingForRunner {
		if now.Sub(stageStart) >= time.Duration(eff.CIQueueWaitTimeoutMin)*time.Minute {
			return true, fmt.Sprintf("%s timed out waiting for a CI runner after %d minutes.", targetLabel, eff.CIQueueWaitTimeoutMin)
		}
		return false, ""
	}
	if !eval.ExecStartedAt.IsZero() {
		if now.Sub(eval.ExecStartedAt) >= time.Duration(eff.CITimeoutMin)*time.Minute {
			return true, fmt.Sprintf("%s CI execution timed out after %d minutes.", targetLabel, eff.CITimeoutMin)
		}
		return false, ""
	}
	capMin := max(eff.CIQueueWaitTimeoutMin, eff.CITimeoutMin)
	if now.Sub(stageStart) >= time.Duration(capMin)*time.Minute {
		return true, fmt.Sprintf("%s CI timed out after %d minutes.", targetLabel, capMin)
	}
	return false, ""
}

func formatFailedJobLogsMarkdown(jobs []domain.FailedJobSummary, rewriteURL func(string) string) string {
	if len(jobs) == 0 {
		return ""
	}
	var b strings.Builder
	_, _ = fmt.Fprintf(&b, "\n\n<details><summary>Failed job logs (%d)</summary>\n", len(jobs))
	for _, job := range jobs {
		name := strings.ReplaceAll(strings.TrimSpace(job.Name), "`", "'")
		if name == "" {
			name = fmt.Sprintf("job-%d", job.ID)
		}
		_, _ = fmt.Fprintf(&b, "\n#### `%s` (%s)", name, job.Conclusion)
		if job.URL != "" {
			u := job.URL
			if rewriteURL != nil {
				u = rewriteURL(u)
			}
			if u != "" {
				_, _ = fmt.Fprintf(&b, " — %s", u)
			}
		}
		b.WriteString("\n")
		if strings.TrimSpace(job.LogTail) != "" {
			safeLog := strings.ReplaceAll(job.LogTail, "```", "` ` `")
			b.WriteString("```text\n")
			b.WriteString(safeLog)
			if !strings.HasSuffix(safeLog, "\n") {
				b.WriteString("\n")
			}
			b.WriteString("```\n")
		} else {
			b.WriteString("_Log tail unavailable._\n")
		}
	}
	b.WriteString("\n</details>")
	return b.String()
}

func failedJobNamesCSV(jobs []forge.ActionJob) string {
	names := make([]string, 0, len(jobs))
	for _, j := range jobs {
		if n := strings.TrimSpace(j.Name); n != "" {
			names = append(names, n)
		}
	}
	return strings.Join(names, ", ")
}

func firstJobOrRunURL(summaries []domain.FailedJobSummary, runURL string) string {
	for _, s := range summaries {
		if s.URL != "" {
			return s.URL
		}
	}
	return runURL
}

func formatBatchFallbackComment(
	batch domain.QueueBatch,
	isTimeout, useBisect bool,
	reason, publicCIURL string,
	rewriteURL func(string) string,
) string {
	ref, prs := domain.FormatCandidateRef(batch.ID), formatPRList(batch.MemberPRs)
	header := fmt.Sprintf("⚠️ **MergeRail Candidate %s Failed** (%s)\n\n- **Reason**: %s", ref, prs, reason)
	footer := "\n\nAutomatically falling back to **individual serial verification** to isolate the failing PR."
	if isTimeout {
		header = fmt.Sprintf("⏱️ **MergeRail Candidate %s Timed Out** (%s)\n\n- **Reason**: %s", ref, prs, reason)
		footer = "\n\nRequeuing members for a fresh batch retry without bisecting."
	} else if useBisect {
		footer = fmt.Sprintf("\n\nAutomatically falling back to **smaller bisect sub-batches (size=%d)** to isolate the failing PR.", len(batch.MemberPRs)/2)
	}
	if publicCIURL != "" {
		header += fmt.Sprintf("\n- **Checks**: %s", publicCIURL)
	}
	return header + footer + formatFailedJobLogsMarkdown(batch.CIObservation.FailedJobs, rewriteURL)
}
