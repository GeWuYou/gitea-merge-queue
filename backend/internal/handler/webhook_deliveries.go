package handler

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
)

type webhookDeliveryStore interface {
	ListWebhookDeliveries(ctx context.Context, filter domain.WebhookDeliveryFilter) ([]domain.WebhookDelivery, int, error)
	GetWebhookDelivery(ctx context.Context, id int64) (*domain.WebhookDelivery, error)
	MarkWebhookDeliveryReplayed(ctx context.Context, id int64, actor string, at time.Time) error
}

// ListWebhookDeliveries returns recent inbound Forge webhook deliveries filtered by caller repo scope.
func (s *Server) ListWebhookDeliveries(ctx context.Context, request generated.ListWebhookDeliveriesRequestObject) (generated.ListWebhookDeliveriesResponseObject, error) {
	ctx = requestContext(ctx)
	actor, err := s.authorize(ctx, auth.CapDashboardRead)
	if err != nil {
		return nil, err
	}
	ws, ok := s.store.(webhookDeliveryStore)
	if !ok {
		return generated.ListWebhookDeliveries200JSONResponse{
			Deliveries: []generated.WebhookDeliverySummary{},
			Total:      0,
		}, nil
	}

	filter := domain.WebhookDeliveryFilter{Limit: 50, Offset: 0}
	if request.Params.Repo != nil {
		filter.Repo = strings.TrimSpace(*request.Params.Repo)
	}
	if request.Params.Event != nil {
		filter.Event = strings.TrimSpace(*request.Params.Event)
	}
	if request.Params.Outcome != nil {
		filter.Outcome = strings.TrimSpace(*request.Params.Outcome)
	}
	if request.Params.Limit != nil {
		filter.Limit = *request.Params.Limit
	}
	if filter.Limit <= 0 {
		filter.Limit = 50
	}
	if filter.Limit > 200 {
		filter.Limit = 200
	}
	if request.Params.Offset != nil && *request.Params.Offset > 0 {
		filter.Offset = *request.Params.Offset
	}

	if len(actor.AllowedRepos) == 0 {
		items, total, err := ws.ListWebhookDeliveries(ctx, filter)
		if err != nil {
			return nil, err
		}
		return generated.ListWebhookDeliveries200JSONResponse{
			Deliveries: toWebhookDeliverySummaryDTOs(items),
			Total:      total,
		}, nil
	}

	// Repo-scoped actor: filter deliveries strictly to repositories matching actor.AllowedRepos.
	scopedFilter := filter
	scopedFilter.Limit = 200
	scopedFilter.Offset = 0
	allItems, _, err := ws.ListWebhookDeliveries(ctx, scopedFilter)
	if err != nil {
		return nil, err
	}
	allowed := make([]domain.WebhookDelivery, 0, len(allItems))
	for _, d := range allItems {
		if d.RepoFullName != "" && actor.AllowsRepo(d.RepoFullName) {
			allowed = append(allowed, d)
		}
	}
	total := len(allowed)
	start := min(filter.Offset, total)
	end := min(start+filter.Limit, total)
	return generated.ListWebhookDeliveries200JSONResponse{
		Deliveries: toWebhookDeliverySummaryDTOs(allowed[start:end]),
		Total:      total,
	}, nil
}

// GetWebhookDelivery returns one recorded inbound webhook delivery including its redacted payload.
func (s *Server) GetWebhookDelivery(ctx context.Context, request generated.GetWebhookDeliveryRequestObject) (generated.GetWebhookDeliveryResponseObject, error) {
	ctx = requestContext(ctx)
	actor, err := s.authorize(ctx, auth.CapDashboardRead)
	if err != nil {
		return nil, err
	}
	ws, ok := s.store.(webhookDeliveryStore)
	if !ok {
		return generated.GetWebhookDelivery404JSONResponse(buildErrorResponse(ctx, "not_found", "webhook delivery not found")), nil
	}
	d, err := ws.GetWebhookDelivery(ctx, request.ID)
	if err != nil {
		return nil, err
	}
	if d == nil {
		return generated.GetWebhookDelivery404JSONResponse(buildErrorResponse(ctx, "not_found", "webhook delivery not found")), nil
	}
	if len(actor.AllowedRepos) > 0 && (d.RepoFullName == "" || !actor.AllowsRepo(d.RepoFullName)) {
		return generated.GetWebhookDelivery403JSONResponse(buildErrorResponse(ctx, "forbidden", "credential is not permitted to access this webhook delivery")), nil
	}
	return generated.GetWebhookDelivery200JSONResponse(toWebhookDeliveryDetailDTO(*d)), nil
}

// ReplayWebhookDelivery replays a stored inbound webhook delivery payload and records audit metadata.
func (s *Server) ReplayWebhookDelivery(ctx context.Context, request generated.ReplayWebhookDeliveryRequestObject) (generated.ReplayWebhookDeliveryResponseObject, error) {
	ctx = requestContext(ctx)
	actor, err := s.authorize(ctx, auth.CapQueuesOperate)
	if err != nil {
		if isErr(err, domain.ErrForbidden) {
			return generated.ReplayWebhookDelivery403JSONResponse(buildErrorResponse(ctx, "forbidden", err.Error())), nil
		}
		return nil, err
	}
	ws, ok := s.store.(webhookDeliveryStore)
	if !ok {
		return generated.ReplayWebhookDelivery404JSONResponse(buildErrorResponse(ctx, "not_found", "webhook delivery not found")), nil
	}
	d, err := ws.GetWebhookDelivery(ctx, request.ID)
	if err != nil {
		return nil, err
	}
	if d == nil {
		return generated.ReplayWebhookDelivery404JSONResponse(buildErrorResponse(ctx, "not_found", "webhook delivery not found")), nil
	}
	if len(actor.AllowedRepos) > 0 && (d.RepoFullName == "" || !actor.AllowsRepo(d.RepoFullName)) {
		return generated.ReplayWebhookDelivery403JSONResponse(buildErrorResponse(ctx, "forbidden", "credential is not permitted to replay deliveries for this repository")), nil
	}
	if d.RepoFullName != "" {
		if _, err := s.authorizeRepo(ctx, auth.CapQueuesOperate, d.RepoFullName); err != nil {
			return generated.ReplayWebhookDelivery403JSONResponse(buildErrorResponse(ctx, "forbidden", err.Error())), nil
		}
	}
	if s.webhookReplayer == nil {
		return generated.ReplayWebhookDelivery400JSONResponse(buildErrorResponse(ctx, "replayer_unavailable", "webhook replayer is not configured")), nil
	}
	if err := s.webhookReplayer.ReplayDelivery(ctx, *d); err != nil {
		httpresponse.RecordRejection(ctx, "webhook_replay_failed", err)
		return generated.ReplayWebhookDelivery400JSONResponse(buildErrorResponse(ctx, "webhook_replay_failed", err.Error())), nil
	}
	replayedAt := time.Now().UTC()
	if err := ws.MarkWebhookDeliveryReplayed(ctx, d.ID, actor.Username, replayedAt); err != nil {
		return nil, err
	}
	idStr := strconv.FormatInt(d.ID, 10)
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:      domain.AuditCategorySystem,
		Action:        domain.AuditActionWebhookDeliveryReplayed,
		TargetType:    "webhook_delivery",
		TargetID:      idStr,
		Summary:       fmt.Sprintf("Replayed webhook delivery #%d (%s on %s)", d.ID, d.Event, d.RepoFullName),
		SummaryKey:    "audit_summary.webhook_delivery_replayed",
		SummaryParams: map[string]string{"id": idStr, "event": d.Event, "repo": d.RepoFullName},
		MetadataJSON: auth.MarshalAuditMetadata(map[string]any{
			"delivery_record_id": d.ID,
			"delivery_id":        d.DeliveryID,
			"event":              d.Event,
			"repo_full_name":     d.RepoFullName,
			"outcome":            d.Outcome,
		}),
	})
	return generated.ReplayWebhookDelivery200JSONResponse{
		Ok:      true,
		Message: fmt.Sprintf("webhook delivery #%d replayed", d.ID),
	}, nil
}

func toWebhookDeliverySummaryDTOs(items []domain.WebhookDelivery) []generated.WebhookDeliverySummary {
	out := make([]generated.WebhookDeliverySummary, 0, len(items))
	for _, d := range items {
		var httpStatus *int
		if d.HTTPStatus > 0 {
			v := d.HTTPStatus
			httpStatus = &v
		}
		var dur *int64
		if d.DurationMS > 0 {
			v := d.DurationMS
			dur = &v
		}
		out = append(out, generated.WebhookDeliverySummary{
			ID:           d.ID,
			DeliveryID:   strPtrOrNil(d.DeliveryID),
			Event:        d.Event,
			EventType:    strPtrOrNil(d.EventType),
			Action:       strPtrOrNil(d.Action),
			RepoFullName: strPtrOrNil(d.RepoFullName),
			Outcome:      d.Outcome,
			HTTPStatus:   httpStatus,
			DurationMs:   dur,
			Message:      d.Message,
			HasPayload:   boolPtr(strings.TrimSpace(d.PayloadJSON) != ""),
			ReplayedAt:   d.ReplayedAt,
			ReplayedBy:   strPtrOrNil(d.ReplayedBy),
			CreatedAt:    d.CreatedAt,
		})
	}
	return out
}

func toWebhookDeliveryDetailDTO(d domain.WebhookDelivery) generated.WebhookDeliveryDetail {
	var httpStatus *int
	if d.HTTPStatus > 0 {
		v := d.HTTPStatus
		httpStatus = &v
	}
	var dur *int64
	if d.DurationMS > 0 {
		v := d.DurationMS
		dur = &v
	}
	return generated.WebhookDeliveryDetail{
		ID:           d.ID,
		DeliveryID:   strPtrOrNil(d.DeliveryID),
		Event:        d.Event,
		EventType:    strPtrOrNil(d.EventType),
		Action:       strPtrOrNil(d.Action),
		RepoFullName: strPtrOrNil(d.RepoFullName),
		Outcome:      d.Outcome,
		HTTPStatus:   httpStatus,
		DurationMs:   dur,
		Message:      d.Message,
		PayloadJSON:  strPtrOrNil(d.PayloadJSON),
		ReplayedAt:   d.ReplayedAt,
		ReplayedBy:   strPtrOrNil(d.ReplayedBy),
		CreatedAt:    d.CreatedAt,
	}
}
