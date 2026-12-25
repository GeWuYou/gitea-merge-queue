package handler

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/diagnostics"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
	"github.com/GeWuYou/mergerail/internal/store"
)

// ListQueues returns all active repository merge queues.
func (s *Server) ListQueues(ctx context.Context, _ generated.ListQueuesRequestObject) (generated.ListQueuesResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapQueuesRead); err != nil {
		return nil, err
	}
	ctx = requestContext(ctx)
	queues, err := s.computeLiveQueues(ctx, "")
	if err != nil {
		return nil, err
	}
	return generated.ListQueues200JSONResponse{Queues: queues}, nil
}

func (s *Server) computeLiveQueues(ctx context.Context, repoFilter string) ([]generated.RepoQueueView, error) {
	items, err := s.store.ListOpenQueueItems(ctx)
	if err != nil {
		return nil, err
	}
	knownRepos, _ := s.store.ListKnownRepos(ctx)

	grouped := make(map[string][]domain.QueueItem)
	order := make([]string, 0)
	addRepo := func(name string) {
		if repoFilter != "" && !strings.EqualFold(repoFilter, name) {
			return
		}
		if _, exists := grouped[name]; !exists {
			grouped[name] = []domain.QueueItem{}
			order = append(order, name)
		}
	}
	for _, it := range items {
		if repoFilter != "" && !strings.EqualFold(repoFilter, it.RepoFullName) {
			continue
		}
		addRepo(it.RepoFullName)
		grouped[it.RepoFullName] = append(grouped[it.RepoFullName], it)
	}
	gp := s.policy.Global()
	for _, kr := range knownRepos {
		if gp.IsRepoAllowed(kr.FullName) {
			addRepo(kr.FullName)
		}
	}
	sort.Strings(order)

	queues := make([]generated.RepoQueueView, 0, len(order))
	for _, fullName := range order {
		queues = append(queues, s.buildRepoQueueView(ctx, fullName, grouped[fullName]))
	}
	return queues, nil
}

// GetRepoQueue returns the active merge queue view for a single repository.
func (s *Server) GetRepoQueue(ctx context.Context, request generated.GetRepoQueueRequestObject) (generated.GetRepoQueueResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapQueuesRead); err != nil {
		return nil, err
	}
	ctx = requestContext(ctx)
	fullName := request.Owner + "/" + request.Repo
	items, err := s.store.ListOpenQueueItemsByRepo(ctx, fullName)
	if err != nil {
		return nil, err
	}
	return generated.GetRepoQueue200JSONResponse(s.buildRepoQueueView(ctx, fullName, items)), nil
}

// ReconcileRepo triggers an immediate reconciliation pass for a repository queue.
func (s *Server) ReconcileRepo(ctx context.Context, request generated.ReconcileRepoRequestObject) (generated.ReconcileRepoResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapQueuesOperate); err != nil {
		return nil, err
	}
	s.engine.NotifyRepo(request.Owner, request.Repo)
	return generated.ReconcileRepo202JSONResponse{Ok: true, Message: "reconciliation scheduled"}, nil
}

// PauseRepo pauses merge queue execution for a repository.
func (s *Server) PauseRepo(ctx context.Context, request generated.PauseRepoRequestObject) (generated.PauseRepoResponseObject, error) {
	actor, err := s.authorize(ctx, auth.CapQueuesOperate)
	if err != nil {
		return nil, err
	}
	ctx = requestContext(ctx)
	fullName := request.Owner + "/" + request.Repo
	if err := s.policy.SetRepoPaused(ctx, fullName, true); err != nil {
		return nil, err
	}
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryRepo,
		Action:        domain.AuditActionRepoPaused,
		TargetType:    "repo",
		TargetID:      fullName,
		Summary:       "Paused repository merge queue via console",
		SummaryKey:    "audit_summary.repo_paused",
		SummaryParams: map[string]string{"repo": fullName},
		MetadataJSON:  auth.MarshalAuditMetadata(map[string]any{"repo": fullName}),
	})
	if s.notifier != nil {
		s.notifier.Notify(domain.NotifyEventQueuePaused, fmt.Sprintf("Merge queue paused for %s", fullName), map[string]any{
			"repo":  fullName,
			"actor": actor.Username,
		})
	}
	return generated.PauseRepo200JSONResponse{Ok: true, Message: "repository paused"}, nil
}

// ResumeRepo resumes merge queue execution for a repository.
func (s *Server) ResumeRepo(ctx context.Context, request generated.ResumeRepoRequestObject) (generated.ResumeRepoResponseObject, error) {
	actor, err := s.authorize(ctx, auth.CapQueuesOperate)
	if err != nil {
		return nil, err
	}
	ctx = requestContext(ctx)
	fullName := request.Owner + "/" + request.Repo
	if err := s.policy.SetRepoPaused(ctx, fullName, false); err != nil {
		return nil, err
	}
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryRepo,
		Action:        domain.AuditActionRepoResumed,
		TargetType:    "repo",
		TargetID:      fullName,
		Summary:       "Resumed repository merge queue via console",
		SummaryKey:    "audit_summary.repo_resumed",
		SummaryParams: map[string]string{"repo": fullName},
		MetadataJSON:  auth.MarshalAuditMetadata(map[string]any{"repo": fullName}),
	})
	s.engine.NotifyRepo(request.Owner, request.Repo)
	return generated.ResumeRepo200JSONResponse{Ok: true, Message: "repository resumed"}, nil
}

// EjectQueueItem removes a pull request from a repository queue with an optional reason.
func (s *Server) EjectQueueItem(ctx context.Context, request generated.EjectQueueItemRequestObject) (generated.EjectQueueItemResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapQueuesOperate); err != nil {
		return nil, err
	}
	ctx = requestContext(ctx)
	reason := ""
	if request.Body != nil && request.Body.Reason != nil {
		reason = *request.Body.Reason
	}
	if err := s.engine.ManualEject(ctx, request.Owner, request.Repo, request.Pr, reason); err != nil {
		return nil, err
	}
	return generated.EjectQueueItem200JSONResponse{Ok: true, Message: "pull request ejected"}, nil
}

// PromoteQueueItem moves a queued pull request to the front of its repository queue.
func (s *Server) PromoteQueueItem(ctx context.Context, request generated.PromoteQueueItemRequestObject) (generated.PromoteQueueItemResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapQueuesOperate); err != nil {
		return nil, err
	}
	ctx = requestContext(ctx)
	if err := s.engine.ManualPromote(ctx, request.Owner, request.Repo, request.Pr); err != nil {
		return nil, err
	}
	return generated.PromoteQueueItem200JSONResponse{Ok: true, Message: "pull request promoted"}, nil
}

// AbortRepoBatch aborts an active speculative batch for a repository.
func (s *Server) AbortRepoBatch(ctx context.Context, request generated.AbortRepoBatchRequestObject) (generated.AbortRepoBatchResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapQueuesOperate); err != nil {
		return nil, err
	}
	ctx = requestContext(ctx)
	if err := s.engine.ManualAbortBatch(ctx, request.Owner, request.Repo); err != nil {
		return nil, err
	}
	return generated.AbortRepoBatch200JSONResponse{Ok: true, Message: "active batch aborted; members moved to serial queue"}, nil
}

// ListQueueHistory lists historical terminal merge queue attempts.
func (s *Server) ListQueueHistory(ctx context.Context, request generated.ListQueueHistoryRequestObject) (generated.ListQueueHistoryResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapQueuesRead); err != nil {
		return nil, err
	}
	ctx = requestContext(ctx)
	filter := store.HistoryFilter{Limit: 30}
	if request.Params.Repo != nil {
		filter.RepoFullName = *request.Params.Repo
	}
	if request.Params.State != nil {
		filter.State = string(*request.Params.State)
	}
	if request.Params.Limit != nil {
		filter.Limit = *request.Params.Limit
	}
	if request.Params.Offset != nil {
		filter.Offset = *request.Params.Offset
	}
	items, total, err := s.store.ListTerminalQueueItems(ctx, filter)
	if err != nil {
		return nil, err
	}
	out := make([]generated.QueueHistoryItem, 0, len(items))
	for _, it := range items {
		completedAt := it.CompletedAt
		if completedAt.IsZero() {
			completedAt = it.UpdatedAt
		}
		var ejectCat *generated.EjectCategory
		if it.State == domain.StateEjected {
			cat := it.EjectCategory
			if cat == "" {
				cat = domain.ClassifyEjectReason(it.LastError)
			}
			c := generated.EjectCategory(cat)
			ejectCat = &c
		}
		batchID := strPtrOrNil(it.BatchID)
		out = append(out, generated.QueueHistoryItem{
			ID:                  it.ID,
			RepoFullName:        it.RepoFullName,
			PrNumber:            it.PRNumber,
			BaseBranch:          it.BaseBranch,
			HeadBranch:          it.HeadBranch,
			HeadSha:             it.HeadSHA,
			Title:               it.Title,
			Author:              strPtrOrNil(it.Author),
			HTMLURL:             strPtrOrNil(s.rewritePublicURL(it.HTMLURL)),
			State:               generated.QueueState(it.State),
			BranchUpdateCount:   it.BranchUpdateCount,
			BatchID:             batchID,
			MergedByQueue:       it.MergedByQueue,
			EjectCategory:       ejectCat,
			LastError:           strPtrOrNil(it.LastError),
			LastErrorKey:        strPtrOrNil(it.LastErrorKey),
			LastErrorParams:     localizedParamsPtr(it.LastErrorParams),
			LastCiSummary:       strPtrOrNil(it.LastCISummary),
			LastCiSummaryKey:    strPtrOrNil(it.LastCISummaryKey),
			LastCiSummaryParams: localizedParamsPtr(it.LastCISummaryParams),
			LastCiURL:           strPtrOrNil(s.rewritePublicURL(it.LastCIURL)),
			EnqueuedAt:          it.EnqueuedAt,
			PromotedAt:          timePtrOrNil(it.PromotedAt),
			CiStartedAt:         timePtrOrNil(it.CIStartedAt),
			CompletedAt:         completedAt,
			LeadTimeSec:         it.LeadTimeSec(),
			WaitTimeSec:         it.WaitTimeSec(),
			CiTimeSec:           it.CITimeSec(),
		})
	}
	return generated.ListQueueHistory200JSONResponse{
		Items: out,
		Total: total,
	}, nil
}

// ReconcileAllRepos triggers an immediate reconciliation pass across all managed repositories.
func (s *Server) ReconcileAllRepos(ctx context.Context, _ generated.ReconcileAllReposRequestObject) (generated.ReconcileAllReposResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapQueuesOperate); err != nil {
		return nil, err
	}
	s.engine.NotifyAllKnown()
	return generated.ReconcileAllRepos202JSONResponse{
		Ok:      true,
		Message: "reconciliation scheduled across all managed repositories",
	}, nil
}

// RetryQueueItem retries or re-enqueues a pull request in a repository queue.
func (s *Server) RetryQueueItem(ctx context.Context, request generated.RetryQueueItemRequestObject) (generated.RetryQueueItemResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapQueuesOperate); err != nil {
		return nil, err
	}
	ctx = requestContext(ctx)
	err := s.engine.ManualRetry(ctx, request.Owner, request.Repo, request.Pr)
	if err != nil {
		reqID := diagnostics.RequestID(ctx)
		switch {
		case isErr(err, domain.ErrAlreadyQueued):
			httpresponse.RecordRejection(ctx, "already_queued", err)
			return generated.RetryQueueItem409JSONResponse{
				Code:      "already_queued",
				Message:   "pull request is already in the merge queue",
				RequestID: strPtrOrNil(reqID),
			}, nil
		case isErr(err, domain.ErrPRNotOpen):
			httpresponse.RecordRejection(ctx, "pr_not_open", err)
			return generated.RetryQueueItem409JSONResponse{
				Code:      "pr_not_open",
				Message:   "pull request is not open",
				RequestID: strPtrOrNil(reqID),
			}, nil
		case isErr(err, domain.ErrNotFound):
			httpresponse.RecordRejection(ctx, "not_found", err)
			return generated.RetryQueueItem404JSONResponse{
				Code:      "not_found",
				Message:   "pull request or repository not found",
				RequestID: strPtrOrNil(reqID),
			}, nil
		default:
			return nil, err
		}
	}
	return generated.RetryQueueItem200JSONResponse{
		Ok:      true,
		Message: "pull request retried and scheduled for reconciliation",
	}, nil
}

// RerunFailedQueueItem triggers a rerun of failed CI Actions jobs for an active queue item or its active batch.
func (s *Server) RerunFailedQueueItem(ctx context.Context, request generated.RerunFailedQueueItemRequestObject) (generated.RerunFailedQueueItemResponseObject, error) {
	actor, err := s.authorize(ctx, auth.CapQueuesOperate)
	if err != nil {
		return nil, err
	}
	ctx = requestContext(ctx)
	err = s.engine.ManualRerunFailed(ctx, request.Owner, request.Repo, request.Pr)
	if err != nil {
		reqID := diagnostics.RequestID(ctx)
		switch {
		case isErr(err, domain.ErrNotFound):
			httpresponse.RecordRejection(ctx, "not_found", err)
			return generated.RerunFailedQueueItem404JSONResponse{
				Code:      "not_found",
				Message:   "active queue item not found",
				RequestID: strPtrOrNil(reqID),
			}, nil
		case isErr(err, domain.ErrVersionConflict):
			httpresponse.RecordRejection(ctx, "rerun_failed_unavailable", err)
			return generated.RerunFailedQueueItem409JSONResponse{
				Code:      "rerun_failed_unavailable",
				Message:   err.Error(),
				RequestID: strPtrOrNil(reqID),
			}, nil
		case isErr(err, domain.ErrInvalidPolicy):
			httpresponse.RecordRejection(ctx, "invalid_request", err)
			return generated.RerunFailedQueueItem400JSONResponse{
				Code:      "invalid_request",
				Message:   err.Error(),
				RequestID: strPtrOrNil(reqID),
			}, nil
		default:
			return nil, err
		}
	}
	fullName := request.Owner + "/" + request.Repo
	prStr := strconv.Itoa(request.Pr)
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryRepo,
		Action:        domain.AuditActionQueueRerunFailed,
		TargetType:    "pull_request",
		TargetID:      fmt.Sprintf("%s#%d", fullName, request.Pr),
		Summary:       fmt.Sprintf("Triggered rerun of failed CI jobs for %s #%d", fullName, request.Pr),
		SummaryKey:    "audit_summary.queue_rerun_failed",
		SummaryParams: map[string]string{"repo": fullName, "pr": prStr},
		MetadataJSON:  auth.MarshalAuditMetadata(map[string]any{"repo": fullName, "pr_number": request.Pr}),
	})
	return generated.RerunFailedQueueItem200JSONResponse{
		Ok:      true,
		Message: "failed CI jobs rerun triggered",
	}, nil
}

func (s *Server) buildRepoQueueView(ctx context.Context, fullName string, items []domain.QueueItem) generated.RepoQueueView {
	owner, repo := fullName, ""
	if parts := strings.SplitN(fullName, "/", 2); len(parts) == 2 {
		owner, repo = parts[0], parts[1]
	}
	eff := s.policy.EffectiveLocal(owner, repo, "main")
	outItems := make([]generated.QueueItem, 0, len(items))
	var activeHead *generated.QueueItem
	var activeBatch *generated.ActiveBatchView
	var activeBatches []generated.ActiveBatchView
	if batches, bErr := s.store.ListActiveBatchesByRepo(ctx, fullName); bErr == nil && len(batches) > 0 {
		activeBatches = make([]generated.ActiveBatchView, 0, len(batches))
		for _, b := range batches {
			members := append([]int(nil), b.MemberPRs...)
			if members == nil {
				members = []int{}
			}
			view := generated.ActiveBatchView{
				ID:                  b.ID,
				RepoFullName:        b.RepoFullName,
				BaseBranch:          b.BaseBranch,
				BaseSha:             strPtrOrNil(b.BaseSHA),
				ParentBatchID:       strPtrOrNil(b.ParentBatchID),
				TrainPosition:       intPtr(b.TrainPosition),
				BatchBranch:         b.BatchBranch,
				BatchPrNumber:       b.BatchPRNumber,
				BatchPrURL:          strPtrOrNil(s.rewritePublicURL(b.BatchPRURL)),
				BatchHeadSha:        b.BatchHeadSHA,
				State:               generated.ActiveBatchViewState(b.State),
				MemberPrs:           members,
				LastCiSummary:       strPtrOrNil(b.LastCISummary),
				LastCiSummaryKey:    strPtrOrNil(b.LastCISummaryKey),
				LastCiSummaryParams: localizedParamsPtr(b.LastCISummaryParams),
				LastCiURL:           strPtrOrNil(s.rewritePublicURL(b.LastCIURL)),
				CiTimeoutMin:        intPtr(eff.CITimeoutMin),
				CreatedAt:           b.CreatedAt,
				StateEnteredAt:      b.StateEnteredAt,
			}
			activeBatches = append(activeBatches, view)
		}
		head := activeBatches[0]
		activeBatch = &head
	}
	for _, it := range items {
		dto := s.toQueueItemDTO(it, eff.CITimeoutMin)
		if it.State.IsActive() && it.BatchID == "" && activeHead == nil {
			cp := dto
			activeHead = &cp
		} else {
			outItems = append(outItems, dto)
		}
	}
	var activeBatchesPtr *[]generated.ActiveBatchView
	if len(activeBatches) > 0 {
		activeBatchesPtr = &activeBatches
	}
	return generated.RepoQueueView{
		RepoFullName:   fullName,
		PoolName:       eff.PoolName,
		Paused:         eff.Paused,
		DryRun:         eff.DryRun,
		EnrollmentMode: generated.EnrollmentMode(eff.EffectiveEnrollmentMode()),
		BatchEnabled:   boolPtr(eff.BatchEnabled),
		ActiveBatch:    activeBatch,
		ActiveBatches:  activeBatchesPtr,
		ActiveHead:     activeHead,
		Items:          outItems,
	}
}

func (s *Server) toQueueItemDTO(it domain.QueueItem, ciTimeoutMin int) generated.QueueItem {
	deps := append([]int(nil), it.DependsOn...)
	if deps == nil {
		deps = []int{}
	}
	entered := it.StateEnteredAt
	var ejectCat *generated.EjectCategory
	if it.EjectCategory != "" {
		c := generated.EjectCategory(it.EjectCategory)
		ejectCat = &c
	}
	return generated.QueueItem{
		ID:                  it.ID,
		RepoFullName:        it.RepoFullName,
		PrNumber:            it.PRNumber,
		BaseBranch:          it.BaseBranch,
		HeadBranch:          it.HeadBranch,
		HeadSha:             it.HeadSHA,
		BaseSha:             strPtrOrNil(it.BaseSHA),
		Title:               it.Title,
		Author:              strPtrOrNil(it.Author),
		HTMLURL:             strPtrOrNil(s.rewritePublicURL(it.HTMLURL)),
		State:               generated.QueueState(it.State),
		PriorityWeight:      it.PriorityWeight,
		PriorityLabel:       strPtrOrNil(it.PriorityLabel),
		DependsOn:           &deps,
		AuthorPushCount:     intPtr(it.AuthorPushCount),
		ConflictCheckCount:  intPtr(it.ConflictCheckCount),
		BranchUpdateCount:   intPtr(it.BranchUpdateCount),
		BatchID:             strPtrOrNil(it.BatchID),
		ForceSerial:         boolPtr(it.ForceSerial),
		EjectCategory:       ejectCat,
		CiTimeoutMin:        intPtr(ciTimeoutMin),
		LastError:           strPtrOrNil(it.LastError),
		LastErrorKey:        strPtrOrNil(it.LastErrorKey),
		LastErrorParams:     localizedParamsPtr(it.LastErrorParams),
		LastCiSummary:       strPtrOrNil(it.LastCISummary),
		LastCiSummaryKey:    strPtrOrNil(it.LastCISummaryKey),
		LastCiSummaryParams: localizedParamsPtr(it.LastCISummaryParams),
		LastCiURL:           strPtrOrNil(s.rewritePublicURL(it.LastCIURL)),
		EnqueuedAt:          it.EnqueuedAt,
		PromotedAt:          timePtrOrNil(it.PromotedAt),
		CiStartedAt:         timePtrOrNil(it.CIStartedAt),
		StateEnteredAt:      &entered,
		UpdatedAt:           it.UpdatedAt,
	}
}
