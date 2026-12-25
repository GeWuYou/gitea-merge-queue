package handler

import (
	"context"
	"fmt"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/railclient"
)

func (b *mcpBackend) ListNotificationChannels(ctx context.Context) (generated.NotificationChannelListResponse, error) {
	resp, err := b.srv.ListNotificationChannels(ctx, generated.ListNotificationChannelsRequestObject{})
	if err != nil {
		return generated.NotificationChannelListResponse{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.ListNotificationChannels200JSONResponse:
		return generated.NotificationChannelListResponse(r), nil
	case generated.ListNotificationChannels403JSONResponse:
		return generated.NotificationChannelListResponse{}, fmt.Errorf("403 forbidden (%s): %s", r.Code, r.Message)
	default:
		return generated.NotificationChannelListResponse{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) CreateNotificationChannel(ctx context.Context, req generated.NotificationChannelRequest) (generated.NotificationChannel, error) {
	body := req
	resp, err := b.srv.CreateNotificationChannel(ctx, generated.CreateNotificationChannelRequestObject{Body: &body})
	if err != nil {
		return generated.NotificationChannel{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.CreateNotificationChannel201JSONResponse:
		return generated.NotificationChannel(r), nil
	case generated.CreateNotificationChannel400JSONResponse:
		return generated.NotificationChannel{}, fmt.Errorf("400 bad request (%s): %s", r.Code, r.Message)
	case generated.CreateNotificationChannel403JSONResponse:
		return generated.NotificationChannel{}, fmt.Errorf("403 forbidden (%s): %s", r.Code, r.Message)
	case generated.CreateNotificationChannel409JSONResponse:
		return generated.NotificationChannel{}, fmt.Errorf("409 conflict (%s): %s", r.Code, r.Message)
	default:
		return generated.NotificationChannel{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) UpdateNotificationChannel(ctx context.Context, id string, req generated.NotificationChannelRequest) (generated.NotificationChannel, error) {
	body := req
	resp, err := b.srv.UpdateNotificationChannel(ctx, generated.UpdateNotificationChannelRequestObject{ID: id, Body: &body})
	if err != nil {
		return generated.NotificationChannel{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.UpdateNotificationChannel200JSONResponse:
		return generated.NotificationChannel(r), nil
	case generated.UpdateNotificationChannel400JSONResponse:
		return generated.NotificationChannel{}, fmt.Errorf("400 bad request (%s): %s", r.Code, r.Message)
	case generated.UpdateNotificationChannel403JSONResponse:
		return generated.NotificationChannel{}, fmt.Errorf("403 forbidden (%s): %s", r.Code, r.Message)
	case generated.UpdateNotificationChannel404JSONResponse:
		return generated.NotificationChannel{}, fmt.Errorf("404 not found (%s): %s", r.Code, r.Message)
	case generated.UpdateNotificationChannel409JSONResponse:
		return generated.NotificationChannel{}, fmt.Errorf("409 conflict (%s): %s", r.Code, r.Message)
	default:
		return generated.NotificationChannel{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) DeleteNotificationChannel(ctx context.Context, id string) (generated.ActionResult, error) {
	resp, err := b.srv.DeleteNotificationChannel(ctx, generated.DeleteNotificationChannelRequestObject{ID: id})
	if err != nil {
		return generated.ActionResult{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.DeleteNotificationChannel200JSONResponse:
		return generated.ActionResult(r), nil
	case generated.DeleteNotificationChannel403JSONResponse:
		return generated.ActionResult{}, fmt.Errorf("403 forbidden (%s): %s", r.Code, r.Message)
	case generated.DeleteNotificationChannel404JSONResponse:
		return generated.ActionResult{}, fmt.Errorf("404 not found (%s): %s", r.Code, r.Message)
	default:
		return generated.ActionResult{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) TestNotificationChannel(ctx context.Context, id string) (generated.NotificationChannelTestResponse, error) {
	resp, err := b.srv.TestNotificationChannel(ctx, generated.TestNotificationChannelRequestObject{ID: id})
	if err != nil {
		return generated.NotificationChannelTestResponse{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.TestNotificationChannel200JSONResponse:
		return generated.NotificationChannelTestResponse(r), nil
	case generated.TestNotificationChannel400JSONResponse:
		return generated.NotificationChannelTestResponse{}, fmt.Errorf("400 bad request (%s): %s", r.Code, r.Message)
	case generated.TestNotificationChannel403JSONResponse:
		return generated.NotificationChannelTestResponse{}, fmt.Errorf("403 forbidden (%s): %s", r.Code, r.Message)
	case generated.TestNotificationChannel404JSONResponse:
		return generated.NotificationChannelTestResponse{}, fmt.Errorf("404 not found (%s): %s", r.Code, r.Message)
	default:
		return generated.NotificationChannelTestResponse{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) ListNotificationDeliveries(ctx context.Context, query railclient.NotificationDeliveryQuery) (generated.NotificationDeliveryListResponse, error) {
	var params generated.ListNotificationDeliveriesParams
	if v := strings.TrimSpace(query.ChannelID); v != "" {
		params.ChannelID = &v
	}
	if v := strings.TrimSpace(query.Event); v != "" {
		params.Event = &v
	}
	if v := strings.TrimSpace(query.Status); v != "" {
		st := generated.NotificationDeliveryStatus(v)
		params.Status = &st
	}
	if v := strings.TrimSpace(query.Repo); v != "" {
		params.Repo = &v
	}
	if query.Limit > 0 {
		l := query.Limit
		params.Limit = &l
	}
	if query.Offset > 0 {
		o := query.Offset
		params.Offset = &o
	}
	resp, err := b.srv.ListNotificationDeliveries(ctx, generated.ListNotificationDeliveriesRequestObject{Params: params})
	if err != nil {
		return generated.NotificationDeliveryListResponse{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.ListNotificationDeliveries200JSONResponse:
		return generated.NotificationDeliveryListResponse(r), nil
	case generated.ListNotificationDeliveries403JSONResponse:
		return generated.NotificationDeliveryListResponse{}, fmt.Errorf("403 forbidden (%s): %s", r.Code, r.Message)
	default:
		return generated.NotificationDeliveryListResponse{}, fmt.Errorf("unexpected response type %T", resp)
	}
}
