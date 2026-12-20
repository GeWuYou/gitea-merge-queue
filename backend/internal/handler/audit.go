package handler

import (
	"context"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/pagination"
)

func (s *Server) ListSecurityAuditLogs(ctx context.Context, request generated.ListSecurityAuditLogsRequestObject) (generated.ListSecurityAuditLogsResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapUsersManage); err != nil {
		return nil, err
	}
	reqCtx := requestContext(ctx)
	filter := domain.SecurityAuditFilter{Limit: 50, FetchExtra: true}
	if request.Params.Category != nil {
		filter.Category = strings.TrimSpace(string(*request.Params.Category))
	}
	if request.Params.Action != nil {
		filter.Action = strings.TrimSpace(*request.Params.Action)
	}
	if request.Params.Result != nil {
		filter.Result = strings.TrimSpace(string(*request.Params.Result))
	}
	if request.Params.Actor != nil {
		filter.Actor = strings.TrimSpace(*request.Params.Actor)
	}
	if request.Params.Q != nil {
		filter.Query = strings.TrimSpace(*request.Params.Q)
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
	if request.Params.Offset != nil {
		filter.Offset = *request.Params.Offset
	}
	if filter.Limit <= 0 || filter.Limit > 200 {
		filter.Limit = 50
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}

	filterHash := pagination.HashFilters(struct {
		Category string `json:"c"`
		Action   string `json:"a"`
		Result   string `json:"r"`
		Actor    string `json:"u"`
		Query    string `json:"q"`
		Since    string `json:"s"`
		Until    string `json:"t"`
	}{
		Category: filter.Category,
		Action:   filter.Action,
		Result:   filter.Result,
		Actor:    strings.ToLower(filter.Actor),
		Query:    strings.ToLower(filter.Query),
		Since:    formatOptionalFilterTime(filter.Since),
		Until:    formatOptionalFilterTime(filter.Until),
	})

	secret := s.cursorHMACSecret(reqCtx)
	if request.Params.Cursor != nil && strings.TrimSpace(*request.Params.Cursor) != "" {
		if filter.Offset > 0 {
			return generated.ListSecurityAuditLogs400JSONResponse(cursorErrorResponse(reqCtx, pagination.ErrInvalidCursor)), nil
		}
		pos, cErr := pagination.DecodeCursor(secret, *request.Params.Cursor, "audit_logs", filterHash)
		if cErr != nil {
			return generated.ListSecurityAuditLogs400JSONResponse(cursorErrorResponse(reqCtx, cErr)), nil
		}
		filter.CursorCreatedAt = pos.CreatedAt
		filter.CursorID = pos.ID
	}

	items, total, err := s.store.ListSecurityAudits(reqCtx, filter)
	if err != nil {
		return nil, err
	}
	hasMore := len(items) > filter.Limit
	if hasMore {
		items = items[:filter.Limit]
	}
	var nextCursor *string
	if hasMore && len(items) > 0 {
		last := items[len(items)-1]
		if encoded, eErr := pagination.EncodeCursor(secret, "audit_logs", filterHash, last.CreatedAt, last.ID); eErr == nil {
			nextCursor = &encoded
		}
	}

	out := make([]generated.SecurityAuditLog, 0, len(items))
	for _, rec := range items {
		out = append(out, generated.SecurityAuditLog{
			ID:           rec.ID,
			Category:     generated.SecurityAuditCategory(rec.Category),
			Action:       string(rec.Action),
			Result:       generated.SecurityAuditResult(rec.Result),
			ActorType:    generated.SecurityAuditActorType(rec.ActorType),
			ActorID:      strPtrOrNil(rec.ActorID),
			ActorName:    strPtrOrNil(rec.ActorName),
			TargetType:   strPtrOrNil(rec.TargetType),
			TargetID:     strPtrOrNil(rec.TargetID),
			IPAddress:    strPtrOrNil(rec.IPAddress),
			RequestID:    strPtrOrNil(rec.RequestID),
			Summary:      rec.Summary,
			MetadataJSON: strPtrOrNil(rec.MetadataJSON),
			CreatedAt:    rec.CreatedAt,
		})
	}
	return generated.ListSecurityAuditLogs200JSONResponse{
		Items:      out,
		Total:      total,
		Limit:      filter.Limit,
		Offset:     filter.Offset,
		NextCursor: nextCursor,
		HasMore:    boolPtr(hasMore),
	}, nil
}

func (s *Server) recordSecurityAudit(ctx context.Context, actor *auth.Actor, entry domain.SecurityAuditLog) {
	if s == nil || s.store == nil {
		return
	}
	reqID, ip := auth.RequestAuditMeta(ctx)
	if entry.RequestID == "" {
		entry.RequestID = reqID
	}
	if entry.IPAddress == "" {
		entry.IPAddress = ip
	}
	if entry.ActorType == "" {
		entry.ActorType, entry.ActorID, entry.ActorName = auth.ActorAuditIdentity(actor)
	}
	if entry.Result == "" {
		entry.Result = domain.AuditResultSuccess
	}
	if entry.MetadataJSON == "" {
		entry.MetadataJSON = "{}"
	}
	_ = s.store.AppendSecurityAudit(requestContext(ctx), entry)
}
