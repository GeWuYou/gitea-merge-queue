package handler

import (
	"context"

	"github.com/GeWuYou/gitea-merge-queue/internal/api/generated"
	"github.com/GeWuYou/gitea-merge-queue/internal/auth"
	"github.com/GeWuYou/gitea-merge-queue/internal/store"
)

func (s *Server) ListEvents(ctx context.Context, request generated.ListEventsRequestObject) (generated.ListEventsResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapEventsRead); err != nil {
		return nil, err
	}
	filter := store.EventFilter{Limit: 50}
	if request.Params.Repo != nil {
		filter.RepoFullName = *request.Params.Repo
	}
	if request.Params.Pr != nil {
		filter.PRNumber = *request.Params.Pr
	}
	if request.Params.Kind != nil {
		filter.Kind = *request.Params.Kind
	}
	if request.Params.Limit != nil {
		filter.Limit = *request.Params.Limit
	}
	if request.Params.Offset != nil {
		filter.Offset = *request.Params.Offset
	}
	events, total, err := s.store.ListEvents(ctx, filter)
	if err != nil {
		return nil, err
	}
	out := make([]generated.AuditEvent, 0, len(events))
	for _, ev := range events {
		out = append(out, generated.AuditEvent{
			ID:           int(ev.ID),
			RepoFullName: ev.RepoFullName,
			PrNumber:     ev.PRNumber,
			Kind:         ev.Kind,
			FromState:    strPtrOrNil(ev.FromState),
			ToState:      strPtrOrNil(ev.ToState),
			HeadSha:      strPtrOrNil(ev.HeadSHA),
			Actor:        strPtrOrNil(ev.Actor),
			Message:      ev.Message,
			DetailsJSON:  strPtrOrNil(ev.DetailsJSON),
			CreatedAt:    ev.CreatedAt,
		})
	}
	return generated.ListEvents200JSONResponse{
		Events: out,
		Total:  total,
	}, nil
}
