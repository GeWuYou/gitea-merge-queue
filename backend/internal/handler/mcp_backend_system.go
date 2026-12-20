package handler

import (
	"context"
	"errors"
	"fmt"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/railclient"
)

func (b *mcpBackend) GetSystemSettings(ctx context.Context) (generated.SystemSettingsResponse, error) {
	resp, err := b.srv.GetSystemSettings(ctx, generated.GetSystemSettingsRequestObject{})
	if err != nil {
		return generated.SystemSettingsResponse{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.GetSystemSettings200JSONResponse:
		return generated.SystemSettingsResponse(r), nil
	case generated.GetSystemSettings403JSONResponse:
		return generated.SystemSettingsResponse{}, fmt.Errorf("403 forbidden (%s): %s", r.Code, r.Message)
	default:
		return generated.SystemSettingsResponse{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) PatchSystemSettings(ctx context.Context, patch railclient.SystemSettingsPatch) (generated.SystemSettingsResponse, error) {
	for attempt := range 3 {
		cur, err := b.GetSystemSettings(ctx)
		if err != nil {
			return generated.SystemSettingsResponse{}, err
		}
		req := railclient.ApplySystemSettingsPatch(cur, patch)
		resp, err := b.srv.UpdateSystemSettings(ctx, generated.UpdateSystemSettingsRequestObject{Body: &req})
		if err != nil {
			if errors.Is(err, domain.ErrVersionConflict) && attempt < 2 {
				continue
			}
			return generated.SystemSettingsResponse{}, formatMCPBackendErr(err)
		}
		switch r := resp.(type) {
		case generated.UpdateSystemSettings200JSONResponse:
			return generated.SystemSettingsResponse(r), nil
		case generated.UpdateSystemSettings409JSONResponse:
			if attempt < 2 {
				continue
			}
			return generated.SystemSettingsResponse{}, fmt.Errorf("409 conflict (%s): %s", r.Code, r.Message)
		case generated.UpdateSystemSettings400JSONResponse:
			return generated.SystemSettingsResponse{}, fmt.Errorf("400 bad request (%s): %s", r.Code, r.Message)
		case generated.UpdateSystemSettings403JSONResponse:
			return generated.SystemSettingsResponse{}, fmt.Errorf("403 forbidden (%s): %s", r.Code, r.Message)
		default:
			return generated.SystemSettingsResponse{}, fmt.Errorf("unexpected response type %T", resp)
		}
	}
	return generated.SystemSettingsResponse{}, fmt.Errorf("409 conflict: system settings update conflict after retries")
}

func (b *mcpBackend) ProbeForgeConnection(ctx context.Context) (generated.ForgeProbeResponse, error) {
	resp, err := b.srv.ProbeForgeConnection(ctx, generated.ProbeForgeConnectionRequestObject{})
	if err != nil {
		return generated.ForgeProbeResponse{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.ProbeForgeConnection200JSONResponse:
		return generated.ForgeProbeResponse(r), nil
	case generated.ProbeForgeConnection403JSONResponse:
		return generated.ForgeProbeResponse{}, fmt.Errorf("403 forbidden (%s): %s", r.Code, r.Message)
	default:
		return generated.ForgeProbeResponse{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) CreateSystemBackup(ctx context.Context) (generated.SystemBackupResponse, error) {
	resp, err := b.srv.CreateSystemBackup(ctx, generated.CreateSystemBackupRequestObject{})
	if err != nil {
		return generated.SystemBackupResponse{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.CreateSystemBackup200JSONResponse:
		return generated.SystemBackupResponse(r), nil
	case generated.CreateSystemBackup403JSONResponse:
		return generated.SystemBackupResponse{}, fmt.Errorf("403 forbidden (%s): %s", r.Code, r.Message)
	default:
		return generated.SystemBackupResponse{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) SendTestNotification(ctx context.Context) (generated.NotifyTestResponse, error) {
	resp, err := b.srv.SendTestNotification(ctx, generated.SendTestNotificationRequestObject{})
	if err != nil {
		return generated.NotifyTestResponse{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.SendTestNotification200JSONResponse:
		return generated.NotifyTestResponse(r), nil
	case generated.SendTestNotification400JSONResponse:
		return generated.NotifyTestResponse{}, fmt.Errorf("400 bad request (%s): %s", r.Code, r.Message)
	case generated.SendTestNotification403JSONResponse:
		return generated.NotifyTestResponse{}, fmt.Errorf("403 forbidden (%s): %s", r.Code, r.Message)
	default:
		return generated.NotifyTestResponse{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) GetSystemUpdate(ctx context.Context) (generated.UpdateInfoResponse, error) {
	resp, err := b.srv.GetSystemUpdate(ctx, generated.GetSystemUpdateRequestObject{})
	if err != nil {
		return generated.UpdateInfoResponse{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.GetSystemUpdate200JSONResponse); isOK {
		return generated.UpdateInfoResponse(ok), nil
	}
	return generated.UpdateInfoResponse{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) CheckSystemUpdate(ctx context.Context) (generated.UpdateInfoResponse, error) {
	resp, err := b.srv.CheckSystemUpdate(ctx, generated.CheckSystemUpdateRequestObject{})
	if err != nil {
		return generated.UpdateInfoResponse{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.CheckSystemUpdate200JSONResponse); isOK {
		return generated.UpdateInfoResponse(ok), nil
	}
	return generated.UpdateInfoResponse{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) ApplySystemUpdate(ctx context.Context, req generated.ApplyUpdateRequest) (generated.UpdateOperationStatus, error) {
	body := req
	resp, err := b.srv.ApplySystemUpdate(ctx, generated.ApplySystemUpdateRequestObject{Body: &body})
	if err != nil {
		return generated.UpdateOperationStatus{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.ApplySystemUpdate202JSONResponse:
		return generated.UpdateOperationStatus(r), nil
	case generated.ApplySystemUpdate400JSONResponse:
		return generated.UpdateOperationStatus{}, fmt.Errorf("400 bad request (%s): %s", r.Code, r.Message)
	case generated.ApplySystemUpdate409JSONResponse:
		return generated.UpdateOperationStatus{}, fmt.Errorf("409 conflict (%s): %s", r.Code, r.Message)
	case generated.ApplySystemUpdate501JSONResponse:
		return generated.UpdateOperationStatus{}, fmt.Errorf("501 not implemented (%s): %s", r.Code, r.Message)
	default:
		return generated.UpdateOperationStatus{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) GetSystemUpdateStatus(ctx context.Context) (generated.UpdateOperationStatus, error) {
	resp, err := b.srv.GetSystemUpdateStatus(ctx, generated.GetSystemUpdateStatusRequestObject{})
	if err != nil {
		return generated.UpdateOperationStatus{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.GetSystemUpdateStatus200JSONResponse); isOK {
		return generated.UpdateOperationStatus(ok), nil
	}
	return generated.UpdateOperationStatus{}, fmt.Errorf("unexpected response type %T", resp)
}
