package handler

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/businessid"
	"github.com/GeWuYou/mergerail/internal/diagnostics"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
)

// ListNotificationChannels lists all configured multi-channel notification destinations with secrets redacted.
func (s *Server) ListNotificationChannels(ctx context.Context, _ generated.ListNotificationChannelsRequestObject) (generated.ListNotificationChannelsResponseObject, error) {
	ctx = requestContext(ctx)
	if _, err := s.authorize(ctx, auth.CapUsersManage); err != nil {
		return nil, err
	}
	channels, err := s.store.ListNotificationChannels(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]generated.NotificationChannel, 0, len(channels))
	for _, ch := range channels {
		out = append(out, toNotificationChannelDTO(ch))
	}
	return generated.ListNotificationChannels200JSONResponse{Channels: out}, nil
}

// CreateNotificationChannel validates and persists a new notification channel.
func (s *Server) CreateNotificationChannel(ctx context.Context, request generated.CreateNotificationChannelRequestObject) (generated.CreateNotificationChannelResponseObject, error) {
	ctx = requestContext(ctx)
	actor, err := s.authorize(ctx, auth.CapUsersManage)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return generated.CreateNotificationChannel400JSONResponse(buildErrorResponse(ctx, "bad_request", "request body is required")), nil
	}
	ch := fromNotificationChannelRequest(*request.Body, "")
	created, err := s.store.CreateNotificationChannel(ctx, ch)
	if err != nil {
		switch {
		case isErr(err, domain.ErrNotificationChannelAlreadyExists):
			httpresponse.RecordRejection(ctx, "notify_channel_already_exists", err)
			return generated.CreateNotificationChannel409JSONResponse(buildErrorResponse(ctx, "notify_channel_already_exists", "a notification channel with this name already exists")), nil
		case isErr(err, domain.ErrInvalidPolicy):
			httpresponse.RecordRejection(ctx, "invalid_policy", err)
			return generated.CreateNotificationChannel400JSONResponse(buildErrorResponse(ctx, "invalid_policy", err.Error())), nil
		default:
			return nil, err
		}
	}
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:      domain.AuditCategorySystem,
		Action:        domain.AuditActionNotifyChannelCreated,
		TargetType:    "notification_channel",
		TargetID:      created.ID,
		Summary:       fmt.Sprintf("Created notification channel %q (%s)", created.Name, created.Kind),
		SummaryKey:    "audit_summary.notify_channel_created",
		SummaryParams: map[string]string{"name": created.Name, "kind": string(created.Kind)},
		MetadataJSON: auth.MarshalAuditMetadata(map[string]any{
			"channel_id": created.ID,
			"name":       created.Name,
			"kind":       created.Kind,
			"enabled":    created.Enabled,
			"events":     created.Events,
		}),
	})
	return generated.CreateNotificationChannel201JSONResponse(toNotificationChannelDTO(created)), nil
}

// UpdateNotificationChannel validates and updates an existing notification channel, preserving its secret when omitted.
func (s *Server) UpdateNotificationChannel(ctx context.Context, request generated.UpdateNotificationChannelRequestObject) (generated.UpdateNotificationChannelResponseObject, error) {
	ctx = requestContext(ctx)
	actor, err := s.authorize(ctx, auth.CapUsersManage)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return generated.UpdateNotificationChannel400JSONResponse(buildErrorResponse(ctx, "bad_request", "request body is required")), nil
	}
	if !businessid.Valid(request.ID) {
		httpresponse.RecordRejection(ctx, "not_found", domain.ErrNotFound)
		return generated.UpdateNotificationChannel404JSONResponse(buildErrorResponse(ctx, "not_found", "notification channel not found")), nil
	}
	existing, err := s.store.GetNotificationChannel(ctx, request.ID)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		httpresponse.RecordRejection(ctx, "not_found", domain.ErrNotFound)
		return generated.UpdateNotificationChannel404JSONResponse(buildErrorResponse(ctx, "not_found", "notification channel not found")), nil
	}

	next := fromNotificationChannelRequest(*request.Body, existing.Secret)
	next.ID = existing.ID
	updated, err := s.store.UpdateNotificationChannel(ctx, next)
	if err != nil {
		switch {
		case isErr(err, domain.ErrNotFound):
			httpresponse.RecordRejection(ctx, "not_found", err)
			return generated.UpdateNotificationChannel404JSONResponse(buildErrorResponse(ctx, "not_found", "notification channel not found")), nil
		case isErr(err, domain.ErrNotificationChannelAlreadyExists):
			httpresponse.RecordRejection(ctx, "notify_channel_already_exists", err)
			return generated.UpdateNotificationChannel409JSONResponse(buildErrorResponse(ctx, "notify_channel_already_exists", "a notification channel with this name already exists")), nil
		case isErr(err, domain.ErrInvalidPolicy):
			httpresponse.RecordRejection(ctx, "invalid_policy", err)
			return generated.UpdateNotificationChannel400JSONResponse(buildErrorResponse(ctx, "invalid_policy", err.Error())), nil
		default:
			return nil, err
		}
	}
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:      domain.AuditCategorySystem,
		Action:        domain.AuditActionNotifyChannelUpdated,
		TargetType:    "notification_channel",
		TargetID:      updated.ID,
		Summary:       fmt.Sprintf("Updated notification channel %q (%s, enabled=%v)", updated.Name, updated.Kind, updated.Enabled),
		SummaryKey:    "audit_summary.notify_channel_updated",
		SummaryParams: map[string]string{"name": updated.Name, "kind": string(updated.Kind), "enabled": fmt.Sprintf("%t", updated.Enabled)},
		MetadataJSON: auth.MarshalAuditMetadata(map[string]any{
			"channel_id": updated.ID,
			"name":       updated.Name,
			"kind":       updated.Kind,
			"enabled":    updated.Enabled,
			"events":     updated.Events,
		}),
	})
	return generated.UpdateNotificationChannel200JSONResponse(toNotificationChannelDTO(updated)), nil
}

// DeleteNotificationChannel removes a configured notification channel.
func (s *Server) DeleteNotificationChannel(ctx context.Context, request generated.DeleteNotificationChannelRequestObject) (generated.DeleteNotificationChannelResponseObject, error) {
	ctx = requestContext(ctx)
	actor, err := s.authorize(ctx, auth.CapUsersManage)
	if err != nil {
		return nil, err
	}
	if !businessid.Valid(request.ID) {
		httpresponse.RecordRejection(ctx, "not_found", domain.ErrNotFound)
		return generated.DeleteNotificationChannel404JSONResponse(buildErrorResponse(ctx, "not_found", "notification channel not found")), nil
	}
	existing, err := s.store.GetNotificationChannel(ctx, request.ID)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		httpresponse.RecordRejection(ctx, "not_found", domain.ErrNotFound)
		return generated.DeleteNotificationChannel404JSONResponse(buildErrorResponse(ctx, "not_found", "notification channel not found")), nil
	}
	if err := s.store.DeleteNotificationChannel(ctx, request.ID); err != nil {
		if isErr(err, domain.ErrNotFound) {
			httpresponse.RecordRejection(ctx, "not_found", err)
			return generated.DeleteNotificationChannel404JSONResponse(buildErrorResponse(ctx, "not_found", "notification channel not found")), nil
		}
		return nil, err
	}
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:      domain.AuditCategorySystem,
		Action:        domain.AuditActionNotifyChannelDeleted,
		TargetType:    "notification_channel",
		TargetID:      existing.ID,
		Summary:       fmt.Sprintf("Deleted notification channel %q (%s)", existing.Name, existing.Kind),
		SummaryKey:    "audit_summary.notify_channel_deleted",
		SummaryParams: map[string]string{"name": existing.Name, "kind": string(existing.Kind)},
		MetadataJSON: auth.MarshalAuditMetadata(map[string]any{
			"channel_id": existing.ID,
			"name":       existing.Name,
			"kind":       existing.Kind,
		}),
	})
	return generated.DeleteNotificationChannel200JSONResponse{Ok: true, Message: "notification channel deleted"}, nil
}

// TestNotificationChannel sends a live test alert to one persisted notification channel.
func (s *Server) TestNotificationChannel(ctx context.Context, request generated.TestNotificationChannelRequestObject) (generated.TestNotificationChannelResponseObject, error) {
	ctx = requestContext(ctx)
	if _, err := s.authorize(ctx, auth.CapUsersManage); err != nil {
		return nil, err
	}
	if !businessid.Valid(request.ID) {
		httpresponse.RecordRejection(ctx, "not_found", domain.ErrNotFound)
		return generated.TestNotificationChannel404JSONResponse(buildErrorResponse(ctx, "not_found", "notification channel not found")), nil
	}
	existing, err := s.store.GetNotificationChannel(ctx, request.ID)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		httpresponse.RecordRejection(ctx, "not_found", domain.ErrNotFound)
		return generated.TestNotificationChannel404JSONResponse(buildErrorResponse(ctx, "not_found", "notification channel not found")), nil
	}
	if s.notifier == nil {
		return generated.TestNotificationChannel400JSONResponse(buildErrorResponse(ctx, "bad_request", "notification service is not initialized")), nil
	}

	start := time.Now()
	testErr := s.notifier.SendChannelTest(ctx, *existing)
	latencyMs := time.Since(start).Milliseconds()
	if testErr != nil {
		if isErr(testErr, domain.ErrInvalidPolicy) {
			httpresponse.RecordRejection(ctx, "invalid_policy", testErr)
			return generated.TestNotificationChannel400JSONResponse(buildErrorResponse(ctx, "invalid_policy", testErr.Error())), nil
		}
		errMsg := diagnostics.SafeText(testErr.Error())
		return generated.TestNotificationChannel200JSONResponse{
			Ok:          false,
			ChannelID:   existing.ID,
			ChannelName: existing.Name,
			LatencyMs:   latencyMs,
			Error:       strPtrOrNil(errMsg),
		}, nil
	}
	return generated.TestNotificationChannel200JSONResponse{
		Ok:          true,
		ChannelID:   existing.ID,
		ChannelName: existing.Name,
		LatencyMs:   latencyMs,
	}, nil
}

// ListNotificationDeliveries returns paginated outbound notification delivery ledger entries.
func (s *Server) ListNotificationDeliveries(ctx context.Context, request generated.ListNotificationDeliveriesRequestObject) (generated.ListNotificationDeliveriesResponseObject, error) {
	ctx = requestContext(ctx)
	if _, err := s.authorize(ctx, auth.CapUsersManage); err != nil {
		return nil, err
	}
	filter := domain.NotificationDeliveryFilter{Limit: 50}
	if request.Params.ChannelID != nil {
		filter.ChannelID = strings.TrimSpace(*request.Params.ChannelID)
	}
	if request.Params.Event != nil {
		filter.Event = strings.TrimSpace(*request.Params.Event)
	}
	if request.Params.Status != nil {
		filter.Status = string(*request.Params.Status)
	}
	if request.Params.Repo != nil {
		filter.RepoFullName = strings.TrimSpace(*request.Params.Repo)
	}
	if request.Params.Limit != nil {
		filter.Limit = *request.Params.Limit
	}
	if request.Params.Offset != nil {
		filter.Offset = *request.Params.Offset
	}
	deliveries, total, err := s.store.ListNotificationDeliveries(ctx, filter)
	if err != nil {
		return nil, err
	}
	out := make([]generated.NotificationDelivery, 0, len(deliveries))
	for _, d := range deliveries {
		out = append(out, toNotificationDeliveryDTO(d))
	}
	return generated.ListNotificationDeliveries200JSONResponse{
		Deliveries: out,
		Total:      total,
	}, nil
}

func (s *Server) notifyTokenReplay(kind, msg, ip string) {
	if s.notifier == nil {
		return
	}
	s.notifier.Notify(domain.NotifyEventTokenReplayDetected, msg, map[string]any{
		"kind": kind,
		"ip":   ip,
	})
}

func fromNotificationChannelRequest(req generated.NotificationChannelRequest, existingSecret string) domain.NotificationChannel {
	targetURL := ""
	if req.TargetURL != nil {
		targetURL = strings.TrimSpace(*req.TargetURL)
	}
	secret := existingSecret
	if req.ClearSecret != nil && *req.ClearSecret {
		secret = ""
	} else if req.Secret != nil && strings.TrimSpace(*req.Secret) != "" {
		secret = strings.TrimSpace(*req.Secret)
	}
	cfg := map[string]any{}
	if req.Config != nil {
		maps.Copy(cfg, *req.Config)
	}
	events := make([]string, 0, len(req.Events))
	for _, ev := range req.Events {
		events = append(events, string(ev))
	}
	patterns := []string{}
	if req.RepoPatterns != nil {
		patterns = append(patterns, (*req.RepoPatterns)...)
	}
	return domain.NotificationChannel{
		Name:         req.Name,
		Kind:         domain.NotificationChannelKind(req.Kind),
		Enabled:      req.Enabled,
		TargetURL:    targetURL,
		Secret:       secret,
		Config:       cfg,
		Events:       events,
		RepoPatterns: patterns,
	}
}

func toNotificationChannelDTO(ch domain.NotificationChannel) generated.NotificationChannel {
	redacted := ch.Redacted()
	events := make([]generated.NotificationEventType, 0, len(redacted.Events))
	for _, ev := range redacted.Events {
		events = append(events, generated.NotificationEventType(ev))
	}
	cfg := map[string]any{}
	if redacted.Config != nil {
		maps.Copy(cfg, redacted.Config)
	}
	patterns := nonNilStringSlice(redacted.RepoPatterns)
	return generated.NotificationChannel{
		ID:           redacted.ID,
		Name:         redacted.Name,
		Kind:         generated.NotificationChannelKind(redacted.Kind),
		Enabled:      redacted.Enabled,
		TargetURL:    redacted.TargetURL,
		HasSecret:    redacted.HasSecret,
		Config:       cfg,
		Events:       events,
		RepoPatterns: patterns,
		CreatedAt:    redacted.CreatedAt,
		UpdatedAt:    redacted.UpdatedAt,
	}
}

func toNotificationDeliveryDTO(d domain.NotificationDelivery) generated.NotificationDelivery {
	return generated.NotificationDelivery{
		ID:           d.ID,
		ChannelID:    strPtrOrNil(d.ChannelID),
		ChannelName:  d.ChannelName,
		ChannelKind:  generated.NotificationChannelKind(d.ChannelKind),
		Event:        d.Event,
		RepoFullName: strPtrOrNil(d.RepoFullName),
		Status:       generated.NotificationDeliveryStatus(d.Status),
		HTTPStatus:   d.HTTPStatus,
		Attempts:     d.Attempts,
		ErrorMessage: strPtrOrNil(d.ErrorMessage),
		CreatedAt:    d.CreatedAt,
	}
}
