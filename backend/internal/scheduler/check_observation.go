package scheduler

import (
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
)

func observeChecks(previous domain.CIObservation, evaluation CheckEvaluation, headSHA, baseSHA string, stageStart, now time.Time) domain.CIObservation {
	reason := "unknown"
	switch {
	case evaluation.EvidenceIncomplete:
	case evaluation.Outcome == ChecksMissing || evaluation.AwaitingAppearance:
		reason = "checks_not_seen"
	case evaluation.Outcome == ChecksPending:
		reason = "checks_running"
	case evaluation.Outcome == ChecksFailed:
		reason = "ci_failed"
	case evaluation.Outcome == ChecksPassed:
		reason = "checks_passed"
	}

	since := now
	if previous.Reason == reason && strings.EqualFold(previous.HeadSHA, headSHA) && strings.EqualFold(previous.BaseSHA, baseSHA) &&
		!previous.Since.IsZero() && !previous.ObservedAt.Before(stageStart) {
		since = previous.Since
	}
	return domain.CIObservation{
		Reason:           reason,
		HeadSHA:          headSHA,
		BaseSHA:          baseSHA,
		Summary:          evaluation.Summary,
		SummaryKey:       evaluation.SummaryKey,
		SummaryParams:    domain.CloneMessageParams(evaluation.SummaryParams),
		URL:              evaluation.URL,
		FailedJobs:       cloneFailedJobs(evaluation.FailedJobs),
		WaitingForRunner: evaluation.WaitingForRunner,
		QueueWaitSec:     evaluation.QueueWaitSec,
		Since:            since,
		ObservedAt:       now,
	}
}
