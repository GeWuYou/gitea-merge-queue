package handler

import (
	"context"
	"errors"

	"github.com/GeWuYou/gitea-merge-queue/internal/api/generated"
	"github.com/GeWuYou/gitea-merge-queue/internal/auth"
	"github.com/GeWuYou/gitea-merge-queue/internal/diagnostics"
	"github.com/GeWuYou/gitea-merge-queue/internal/updater"
)

func (s *Server) GetSystemUpdate(ctx context.Context, _ generated.GetSystemUpdateRequestObject) (generated.GetSystemUpdateResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapDashboardRead); err != nil {
		return nil, err
	}
	activeHeads := s.countActiveHeads(ctx)
	info := s.updater.GetInfo(ctx, activeHeads)
	return generated.GetSystemUpdate200JSONResponse(toGeneratedUpdateInfo(info)), nil
}

func (s *Server) CheckSystemUpdate(ctx context.Context, _ generated.CheckSystemUpdateRequestObject) (generated.CheckSystemUpdateResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapSystemUpdate); err != nil {
		return nil, err
	}
	activeHeads := s.countActiveHeads(ctx)
	info := s.updater.ForceCheck(ctx, activeHeads)
	return generated.CheckSystemUpdate200JSONResponse(toGeneratedUpdateInfo(info)), nil
}

func (s *Server) ApplySystemUpdate(ctx context.Context, req generated.ApplySystemUpdateRequestObject) (generated.ApplySystemUpdateResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapSystemUpdate); err != nil {
		return nil, err
	}
	applyReq := updater.ApplyRequest{}
	if req.Body != nil {
		if req.Body.TargetVersion != nil {
			applyReq.TargetVersion = *req.Body.TargetVersion
		}
		if req.Body.ForceWhenBusy != nil {
			applyReq.ForceWhenBusy = *req.Body.ForceWhenBusy
		}
	}
	activeHeads := s.countActiveHeads(ctx)
	op, err := s.updater.Apply(ctx, applyReq, activeHeads)
	if err != nil {
		reqID := strPtrOrNil(diagnostics.RequestID(ctx))
		switch {
		case errors.Is(err, updater.ErrExecutorDisabled):
			return generated.ApplySystemUpdate501JSONResponse{
				Code:      "executor_disabled",
				Message:   err.Error(),
				RequestID: reqID,
			}, nil
		case errors.Is(err, updater.ErrManifestUnverified), errors.Is(err, updater.ErrInvalidTarget):
			return generated.ApplySystemUpdate400JSONResponse{
				Code:      "invalid_update_target",
				Message:   err.Error(),
				RequestID: reqID,
			}, nil
		case errors.Is(err, updater.ErrQueueBusy):
			return generated.ApplySystemUpdate409JSONResponse{
				Code:      "queue_busy",
				Message:   err.Error(),
				RequestID: reqID,
			}, nil
		case errors.Is(err, updater.ErrUpdateInProgress):
			return generated.ApplySystemUpdate409JSONResponse{
				Code:      "update_in_progress",
				Message:   err.Error(),
				RequestID: reqID,
			}, nil
		default:
			return nil, err
		}
	}
	return generated.ApplySystemUpdate202JSONResponse(toGeneratedOperationStatus(op)), nil
}

func (s *Server) GetSystemUpdateStatus(ctx context.Context, _ generated.GetSystemUpdateStatusRequestObject) (generated.GetSystemUpdateStatusResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapDashboardRead); err != nil {
		return nil, err
	}
	op := s.updater.ReadStatus()
	return generated.GetSystemUpdateStatus200JSONResponse(toGeneratedOperationStatus(op)), nil
}

func (s *Server) countActiveHeads(ctx context.Context) int {
	items, err := s.store.ListOpenQueueItems(ctx)
	if err != nil {
		return 0
	}
	cnt := 0
	for _, it := range items {
		if it.State.IsActive() {
			cnt++
		}
	}
	return cnt
}

func toGeneratedUpdateInfo(info updater.Info) generated.UpdateInfoResponse {
	op := toGeneratedOperationStatus(info.Operation)
	return generated.UpdateInfoResponse{
		CurrentVersion:   info.CurrentVersion,
		GitCommit:        info.GitCommit,
		BuildTime:        info.BuildTime,
		Channel:          generated.UpdateInfoResponseChannel(info.Channel),
		CheckEnabled:     info.CheckEnabled,
		UpdateAvailable:  info.UpdateAvailable,
		LatestVersion:    strPtrOrNil(info.LatestVersion),
		LatestTag:        strPtrOrNil(info.LatestTag),
		PublishedAt:      info.PublishedAt,
		ReleaseURL:       strPtrOrNil(info.ReleaseURL),
		ReleaseNotes:     strPtrOrNil(info.ReleaseNotes),
		ImageRef:         strPtrOrNil(info.ImageRef),
		ImageDigest:      strPtrOrNil(info.ImageDigest),
		ManifestVerified: info.ManifestVerified,
		ExecutorMode:     generated.UpdateExecutorMode(info.ExecutorMode),
		CanApply:         info.CanApply,
		ActiveHeads:      info.ActiveHeads,
		LastCheckedAt:    info.LastCheckedAt,
		CheckError:       strPtrOrNil(info.CheckError),
		Operation:        &op,
	}
}

func toGeneratedOperationStatus(op updater.OperationStatus) generated.UpdateOperationStatus {
	return generated.UpdateOperationStatus{
		OperationID:   op.OperationID,
		State:         generated.UpdateOperationState(op.State),
		Progress:      op.Progress,
		FromVersion:   op.FromVersion,
		TargetVersion: op.TargetVersion,
		Message:       op.Message,
		BackupPath:    strPtrOrNil(op.BackupPath),
		StartedAt:     op.StartedAt,
		UpdatedAt:     op.UpdatedAt,
		Error:         strPtrOrNil(op.Error),
	}
}
