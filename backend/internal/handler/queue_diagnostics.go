package handler

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/businessid"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/store"
)

// GetQueueItemDiagnostics explains the current or historical attempt state of a queued pull request.
func (s *Server) GetQueueItemDiagnostics(ctx context.Context, request generated.GetQueueItemDiagnosticsRequestObject) (generated.GetQueueItemDiagnosticsResponseObject, error) {
	repo := request.Owner + "/" + request.Repo
	if _, err := s.authorizeRepo(ctx, auth.CapQueuesRead, repo); err != nil {
		return nil, err
	}
	pools := s.policy.Pools()
	pool := policy.ResolveRunnerPool(pools, repo)
	var attemptID string
	if request.Params.AttemptID != nil {
		attemptID = strings.TrimSpace(*request.Params.AttemptID)
		if attemptID == "" || !businessid.Valid(attemptID) {
			return queueDiagnosticsNotFound(ctx), nil
		}
	}
	snapshot, err := s.store.GetQueueDiagnosticSnapshot(requestContext(ctx), repo, request.Pr, attemptID, pool != nil)
	if err != nil {
		return nil, err
	}
	if snapshot == nil {
		return queueDiagnosticsNotFound(ctx), nil
	}
	eff := s.policy.EffectiveLocal(request.Owner, request.Repo, snapshot.DefaultBranch)
	if eff.Paused || !eff.Enabled || eff.DryRun || !eff.IsRepoAllowed(repo) {
		pool = nil
	}
	out := s.explainQueueItem(*snapshot, eff, pool, pools)
	return generated.GetQueueItemDiagnostics200JSONResponse(out), nil
}

func queueDiagnosticsNotFound(ctx context.Context) generated.GetQueueItemDiagnostics404JSONResponse {
	return generated.GetQueueItemDiagnostics404JSONResponse(buildErrorResponse(ctx, "not_found", "queue attempt not found"))
}

func (s *Server) explainQueueItem(
	snapshot store.QueueDiagnosticSnapshot, eff domain.EffectivePolicy, pool *domain.RunnerPool, pools []domain.RunnerPool,
) generated.QueueItemDiagnostics {
	item, batch := snapshot.Item, snapshot.Batch
	out := generated.QueueItemDiagnostics{
		AttemptID: item.ID, RepoFullName: item.RepoFullName, PrNumber: item.PRNumber,
		State: generated.QueueState(item.State), HeadSha: strPtrOrNil(item.HeadSHA),
		Reason: generated.QueueDiagnosticReasonUnknown, NextAction: generated.InspectEvents,
		ObservedAt: snapshot.ObservedAt, Evidence: []generated.QueueDiagnosticEvidence{},
	}
	if batch != nil {
		if batch.BatchPRNumber > 0 {
			out.CandidatePrNumber = intPtr(batch.BatchPRNumber)
		}
		out.CandidateSha = strPtrOrNil(batch.BatchHeadSHA)
	}
	switch {
	case item.State.IsTerminal():
		s.explainTerminal(item, &out)
	case item.State == domain.StateMerging && item.MergeAttemptMethod != "",
		batch != nil && batch.State == domain.BatchMerging && batch.LastError != "":
		out.Reason = generated.QueueDiagnosticReasonMergeConfirmationPending
		out.NextAction = generated.WaitForConfirmation
		out.Evidence = append(out.Evidence, queueEvidenceLocalized("queue", "A merge attempt remains recorded for Forge readback.", "diag.merge_confirmation_pending", nil, snapshot.ObservedAt, ""))
	case batch != nil && batch.State == domain.BatchBuilding && batch.BatchHeadSHA != "" && batch.LastError != "":
		out.Reason = generated.QueueDiagnosticReasonCandidateConfirmationPending
		out.NextAction = generated.WaitForConfirmation
		out.Evidence = append(out.Evidence, queueEvidenceLocalized("candidate", "Candidate creation or cleanup remains recorded for Forge readback.", "diag.candidate_confirmation_pending", nil, snapshot.ObservedAt, s.diagnosticURL(batch.BatchPRURL)))
	case item.State == domain.StateWaitingDep && len(item.DependsOn) > 0:
		out.Reason = generated.QueueDiagnosticReasonWaitingDependencies
		out.NextAction = generated.ReviewDependencies
		out.Dependencies = &item.DependsOn
		out.Since = timePtrOrNil(item.StateEnteredAt)
		if !item.StateEnteredAt.IsZero() {
			out.ObservedAt = item.StateEnteredAt
		}
		out.Evidence = append(out.Evidence, queueEvidenceLocalized("queue", "The recorded attempt is waiting for dependencies.", "diag.waiting_dependencies", nil, item.StateEnteredAt, ""))
	case item.State == domain.StateQueued && pool != nil && batch == nil:
		explainRunnerCapacity(snapshot, eff, pool, pools, &out)
	case item.State == domain.StateWaitingCI && eff.Enabled && !eff.Paused && !eff.DryRun && eff.IsRepoAllowed(item.RepoFullName):
		s.explainCI(item, batch, snapshot.ObservedAt, eff.ReconcileActiveSec, &out)
	}
	if out.Reason == generated.QueueDiagnosticReasonUnknown {
		out.Evidence = append(out.Evidence, queueEvidenceLocalized("queue", "The local scheduler snapshot does not establish a current blocker.", "diag.unknown_blocker", nil, snapshot.ObservedAt, ""))
	}
	for _, event := range snapshot.Events {
		out.Evidence = append(out.Evidence, queueEvidenceLocalized("event", event.Kind+" · "+event.ToState, "diag.event_transition", map[string]string{"event_kind": event.Kind, "queue_state": event.ToState}, event.CreatedAt, ""))
	}
	return out
}

func (s *Server) explainTerminal(item domain.QueueItem, out *generated.QueueItemDiagnostics) {
	out.Since = timePtrOrNil(item.CompletedAt)
	if !item.CompletedAt.IsZero() {
		out.ObservedAt = item.CompletedAt
	}
	msg := "The recorded attempt reached " + string(item.State) + "."
	msgKey := "diag.terminal_state_reached"
	msgParams := map[string]string{"queue_state": string(item.State)}
	link := ""
	kind := generated.QueueDiagnosticEvidenceKind("queue")
	switch item.State {
	case domain.StateMerged:
		out.Reason = generated.QueueDiagnosticReasonMerged
		out.NextAction = generated.None
	case domain.StateRemoved:
		out.Reason = generated.QueueDiagnosticReasonRemoved
	case domain.StateEjected:
		out.Reason = generated.QueueDiagnosticReasonEjected
		switch item.EjectCategory {
		case domain.EjectCIFailed, domain.EjectCIMissing:
			kind = "ci"
			out.Reason = generated.QueueDiagnosticReasonCiFailed
			if item.EjectCategory == domain.EjectCIMissing {
				out.Reason = generated.QueueDiagnosticReasonChecksNotSeen
			}
			out.NextAction = generated.InspectCi
			if obs := item.CIObservation; strings.EqualFold(obs.HeadSHA, item.HeadSHA) && obs.Reason == string(out.Reason) {
				msg = obs.Summary
				msgKey = obs.SummaryKey
				msgParams = domain.CloneMessageParams(obs.SummaryParams)
				link = s.diagnosticURL(obs.URL)
				s.attachFailedJobs(obs.FailedJobs, out)
			} else {
				msg = "The recorded ejection was classified as " + string(item.EjectCategory) + "."
				msgKey = "diag.ejection_classified"
				msgParams = map[string]string{"eject_category": string(item.EjectCategory)}
				if len(item.CIObservation.FailedJobs) > 0 && strings.EqualFold(item.CIObservation.HeadSHA, item.HeadSHA) {
					s.attachFailedJobs(item.CIObservation.FailedJobs, out)
				}
			}
		}
	}
	out.Evidence = append(out.Evidence, queueEvidenceLocalized(kind, msg, msgKey, msgParams, out.ObservedAt, link))
}

func explainRunnerCapacity(snapshot store.QueueDiagnosticSnapshot, eff domain.EffectivePolicy, pool *domain.RunnerPool, pools []domain.RunnerPool, out *generated.QueueItemDiagnostics) {
	item := snapshot.Item
	active := 0
	for _, slot := range snapshot.Slots {
		if eff.EffectiveSpeculativeDepth() <= 1 && strings.EqualFold(slot.RepoFullName, item.RepoFullName) && slot.BaseBranch == item.BaseBranch {
			// This branch has its own active work. Capacity alone does not explain this attempt.
			return
		}
		if assigned := policy.ResolveRunnerPool(pools, slot.RepoFullName); assigned != nil && strings.EqualFold(assigned.Name, pool.Name) {
			active++
		}
	}
	if active >= pool.MaxActive {
		out.Reason = generated.QueueDiagnosticReasonRunnerPoolFull
		out.NextAction = generated.WaitForSlot
		out.Pool = &generated.QueueDiagnosticPool{Name: pool.Name, Active: active, MaxActive: pool.MaxActive}
		out.Evidence = append(out.Evidence, queueEvidenceLocalized("pool", fmt.Sprintf("%s: %d/%d active slots", pool.Name, active, pool.MaxActive), "diag.runner_pool_full", map[string]string{
			"pool":   pool.Name,
			"active": strconv.Itoa(active),
			"max":    strconv.Itoa(pool.MaxActive),
		}, snapshot.ObservedAt, ""))
	}
}

func (s *Server) explainCI(
	item domain.QueueItem, batch *domain.QueueBatch, now time.Time, reconcileSec int, out *generated.QueueItemDiagnostics,
) {
	obs, headSHA, baseSHA, enteredAt := item.CIObservation, item.HeadSHA, item.BaseSHA, item.StateEnteredAt
	if batch != nil {
		if batch.State != domain.BatchWaitingCI || item.BatchID != batch.ID {
			return
		}
		obs, headSHA, baseSHA, enteredAt = batch.CIObservation, batch.BatchHeadSHA, batch.BaseSHA, batch.StateEnteredAt
	} else if item.BatchID != "" {
		return
	}
	freshFor := max(30*time.Second, 2*time.Duration(reconcileSec)*time.Second)
	if headSHA == "" || !strings.EqualFold(obs.HeadSHA, headSHA) || !strings.EqualFold(obs.BaseSHA, baseSHA) ||
		obs.ObservedAt.IsZero() || obs.ObservedAt.Before(enteredAt) || obs.ObservedAt.After(now) || now.Sub(obs.ObservedAt) > freshFor {
		return
	}
	reason := generated.QueueDiagnosticReason(obs.Reason)
	switch reason {
	case generated.QueueDiagnosticReasonChecksNotSeen, generated.QueueDiagnosticReasonChecksRunning, generated.QueueDiagnosticReasonCiFailed:
		out.Reason = reason
		out.NextAction = generated.InspectCi
		out.ObservedAt = obs.ObservedAt
		out.Since = timePtrOrNil(obs.Since)
		if obs.WaitingForRunner {
			out.WaitingForRunner = boolPtr(true)
			out.QueueWaitSec = intPtr(obs.QueueWaitSec)
		}
		s.attachFailedJobs(obs.FailedJobs, out)
		out.Evidence = append(out.Evidence, queueEvidenceLocalized("ci", obs.Summary, obs.SummaryKey, obs.SummaryParams, obs.ObservedAt, s.diagnosticURL(obs.URL)))
	}
}

func (s *Server) attachFailedJobs(jobs []domain.FailedJobSummary, out *generated.QueueItemDiagnostics) {
	if len(jobs) == 0 {
		return
	}
	res := make([]generated.FailedJobSummary, 0, len(jobs))
	for _, j := range jobs {
		res = append(res, generated.FailedJobSummary{
			ID:         j.ID,
			Name:       j.Name,
			Conclusion: j.Conclusion,
			URL:        strPtrOrNil(s.diagnosticURL(j.URL)),
			LogTail:    strPtrOrNil(j.LogTail),
		})
	}
	out.FailedJobs = &res
}

func queueEvidenceLocalized(kind generated.QueueDiagnosticEvidenceKind, message, messageKey string, messageParams map[string]string, observedAt time.Time, link string) generated.QueueDiagnosticEvidence {
	return generated.QueueDiagnosticEvidence{
		Kind:          kind,
		Message:       message,
		MessageKey:    strPtrOrNil(messageKey),
		MessageParams: localizedParamsPtr(messageParams),
		ObservedAt:    timePtrOrNil(observedAt),
		URL:           strPtrOrNil(link),
	}
}

func (s *Server) diagnosticURL(raw string) string {
	rewritten := s.rewritePublicURL(raw)
	link, err := url.Parse(rewritten)
	if err != nil || link.User != nil || link.Host == "" || (link.Scheme != "https" && link.Scheme != "http") {
		return ""
	}
	return rewritten
}
