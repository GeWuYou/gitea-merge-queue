package handler

import (
	"context"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/pagination"
	"github.com/GeWuYou/mergerail/internal/store"
)

func (s *Server) ListEvents(ctx context.Context, request generated.ListEventsRequestObject) (generated.ListEventsResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapEventsRead); err != nil {
		return nil, err
	}
	reqCtx := requestContext(ctx)
	filter := store.EventFilter{Limit: 50, FetchExtra: true}
	if request.Params.Repo != nil {
		filter.RepoFullName = strings.TrimSpace(*request.Params.Repo)
	}
	if request.Params.Pr != nil {
		filter.PRNumber = *request.Params.Pr
	}
	if request.Params.Kind != nil {
		filter.Kind = strings.TrimSpace(*request.Params.Kind)
	}
	if request.Params.Since != nil {
		since := request.Params.Since.UTC()
		filter.Since = &since
	}
	if request.Params.Until != nil {
		until := request.Params.Until.UTC()
		filter.Until = &until
	}
	if request.Params.Limit != nil {
		filter.Limit = *request.Params.Limit
	}
	if filter.Limit <= 0 || filter.Limit > 200 {
		filter.Limit = 50
	}
	if request.Params.Offset != nil {
		filter.Offset = *request.Params.Offset
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}

	filterHash := pagination.HashFilters(struct {
		Repo  string `json:"r"`
		PR    int    `json:"p"`
		Kind  string `json:"k"`
		Since string `json:"s"`
		Until string `json:"u"`
	}{
		Repo:  strings.ToLower(filter.RepoFullName),
		PR:    filter.PRNumber,
		Kind:  filter.Kind,
		Since: formatOptionalFilterTime(filter.Since),
		Until: formatOptionalFilterTime(filter.Until),
	})

	secret := s.cursorHMACSecret(reqCtx)
	if request.Params.Cursor != nil && strings.TrimSpace(*request.Params.Cursor) != "" {
		if filter.Offset > 0 {
			return generated.ListEvents400JSONResponse(cursorErrorResponse(reqCtx, pagination.ErrInvalidCursor)), nil
		}
		pos, cErr := pagination.DecodeCursor(secret, *request.Params.Cursor, "events", filterHash)
		if cErr != nil {
			return generated.ListEvents400JSONResponse(cursorErrorResponse(reqCtx, cErr)), nil
		}
		filter.CursorCreatedAt = pos.CreatedAt
		filter.CursorID = pos.ID
	}

	events, total, err := s.store.ListEvents(reqCtx, filter)
	if err != nil {
		return nil, err
	}
	hasMore := len(events) > filter.Limit
	if hasMore {
		events = events[:filter.Limit]
	}
	var nextCursor *string
	if hasMore && len(events) > 0 {
		last := events[len(events)-1]
		if encoded, eErr := pagination.EncodeCursor(secret, "events", filterHash, last.CreatedAt, last.ID); eErr == nil {
			nextCursor = &encoded
		}
	}

	out := make([]generated.AuditEvent, 0, len(events))
	for _, ev := range events {
		out = append(out, generated.AuditEvent{
			ID:           ev.ID,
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
		Events:     out,
		Total:      total,
		NextCursor: nextCursor,
		HasMore:    boolPtr(hasMore),
	}, nil
}

func formatOptionalFilterTime(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return pagination.FormatCursorTime(*t)
}
