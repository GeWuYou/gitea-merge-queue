package handler

import (
	"context"
	"sort"
	"strings"

	"github.com/GeWuYou/gitea-merge-queue/internal/api/generated"
	"github.com/GeWuYou/gitea-merge-queue/internal/domain"
)

func (s *Server) ListQueues(ctx context.Context, _ generated.ListQueuesRequestObject) (generated.ListQueuesResponseObject, error) {
	items, err := s.store.ListOpenQueueItems(ctx)
	if err != nil {
		return nil, err
	}
	knownRepos, _ := s.store.ListKnownRepos(ctx)

	grouped := make(map[string][]domain.QueueItem)
	order := make([]string, 0)
	addRepo := func(name string) {
		if _, exists := grouped[name]; !exists {
			grouped[name] = []domain.QueueItem{}
			order = append(order, name)
		}
	}
	for _, it := range items {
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
	return generated.ListQueues200JSONResponse{Queues: queues}, nil
}

func (s *Server) GetRepoQueue(ctx context.Context, request generated.GetRepoQueueRequestObject) (generated.GetRepoQueueResponseObject, error) {
	fullName := request.Owner + "/" + request.Repo
	items, err := s.store.ListOpenQueueItemsByRepo(ctx, fullName)
	if err != nil {
		return nil, err
	}
	return generated.GetRepoQueue200JSONResponse(s.buildRepoQueueView(ctx, fullName, items)), nil
}

func (s *Server) ReconcileRepo(_ context.Context, request generated.ReconcileRepoRequestObject) (generated.ReconcileRepoResponseObject, error) {
	s.engine.NotifyRepo(request.Owner, request.Repo)
	return generated.ReconcileRepo202JSONResponse{Ok: true, Message: "reconciliation scheduled"}, nil
}

func (s *Server) PauseRepo(ctx context.Context, request generated.PauseRepoRequestObject) (generated.PauseRepoResponseObject, error) {
	fullName := request.Owner + "/" + request.Repo
	if err := s.policy.SetRepoPaused(ctx, fullName, true); err != nil {
		return nil, err
	}
	return generated.PauseRepo200JSONResponse{Ok: true, Message: "repository paused"}, nil
}

func (s *Server) ResumeRepo(ctx context.Context, request generated.ResumeRepoRequestObject) (generated.ResumeRepoResponseObject, error) {
	fullName := request.Owner + "/" + request.Repo
	if err := s.policy.SetRepoPaused(ctx, fullName, false); err != nil {
		return nil, err
	}
	s.engine.NotifyRepo(request.Owner, request.Repo)
	return generated.ResumeRepo200JSONResponse{Ok: true, Message: "repository resumed"}, nil
}

func (s *Server) EjectQueueItem(ctx context.Context, request generated.EjectQueueItemRequestObject) (generated.EjectQueueItemResponseObject, error) {
	reason := ""
	if request.Body != nil && request.Body.Reason != nil {
		reason = *request.Body.Reason
	}
	if err := s.engine.ManualEject(ctx, request.Owner, request.Repo, request.Pr, reason); err != nil {
		return nil, err
	}
	return generated.EjectQueueItem200JSONResponse{Ok: true, Message: "pull request ejected"}, nil
}

func (s *Server) PromoteQueueItem(ctx context.Context, request generated.PromoteQueueItemRequestObject) (generated.PromoteQueueItemResponseObject, error) {
	if err := s.engine.ManualPromote(ctx, request.Owner, request.Repo, request.Pr); err != nil {
		return nil, err
	}
	return generated.PromoteQueueItem200JSONResponse{Ok: true, Message: "pull request promoted"}, nil
}

func (s *Server) buildRepoQueueView(ctx context.Context, fullName string, items []domain.QueueItem) generated.RepoQueueView {
	owner, repo := fullName, ""
	if parts := strings.SplitN(fullName, "/", 2); len(parts) == 2 {
		owner, repo = parts[0], parts[1]
	}
	eff := s.policy.Effective(ctx, owner, repo, "main")
	outItems := make([]generated.QueueItem, 0, len(items))
	var activeHead *generated.QueueItem
	for _, it := range items {
		dto := toQueueItemDTO(it)
		if it.State.IsActive() && activeHead == nil {
			cp := dto
			activeHead = &cp
		} else {
			outItems = append(outItems, dto)
		}
	}
	return generated.RepoQueueView{
		RepoFullName:   fullName,
		PoolName:       eff.PoolName,
		Paused:         eff.Paused,
		DryRun:         eff.DryRun,
		EnrollmentMode: generated.EnrollmentMode(eff.EffectiveEnrollmentMode()),
		ActiveHead:     activeHead,
		Items:          outItems,
	}
}

func toQueueItemDTO(it domain.QueueItem) generated.QueueItem {
	deps := append([]int(nil), it.DependsOn...)
	if deps == nil {
		deps = []int{}
	}
	entered := it.StateEnteredAt
	return generated.QueueItem{
		ID:                 int(it.ID),
		RepoFullName:       it.RepoFullName,
		PrNumber:           it.PRNumber,
		BaseBranch:         it.BaseBranch,
		HeadBranch:         it.HeadBranch,
		HeadSha:            it.HeadSHA,
		BaseSha:            strPtrOrNil(it.BaseSHA),
		Title:              it.Title,
		Author:             strPtrOrNil(it.Author),
		HTMLURL:            strPtrOrNil(it.HTMLURL),
		State:              generated.QueueState(it.State),
		PriorityWeight:     it.PriorityWeight,
		PriorityLabel:      strPtrOrNil(it.PriorityLabel),
		DependsOn:          &deps,
		AuthorPushCount:    intPtr(it.AuthorPushCount),
		ConflictCheckCount: intPtr(it.ConflictCheckCount),
		LastError:          strPtrOrNil(it.LastError),
		LastCiSummary:      strPtrOrNil(it.LastCISummary),
		LastCiURL:          strPtrOrNil(it.LastCIURL),
		EnqueuedAt:         it.EnqueuedAt,
		StateEnteredAt:     &entered,
		UpdatedAt:          it.UpdatedAt,
	}
}
