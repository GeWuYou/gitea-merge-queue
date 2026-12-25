package handler

import (
	"context"
	"errors"
	"fmt"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/diagnostics"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
	"github.com/GeWuYou/mergerail/internal/updater"
)

// GetSystemUpdate returns cached server self-update availability and status.
func (s *Server) GetSystemUpdate(ctx context.Context, _ generated.GetSystemUpdateRequestObject) (generated.GetSystemUpdateResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapDashboardRead); err != nil {
		return nil, err
	}
	ctx = requestContext(ctx)
	activeHeads := s.countActiveHeads(ctx)
	info := s.updater.GetInfo(ctx, activeHeads)
	return generated.GetSystemUpdate200JSONResponse(toGeneratedUpdateInfo(info)), nil
}

// CheckSystemUpdate refreshes server self-update availability from upstream releases.
func (s *Server) CheckSystemUpdate(ctx context.Context, _ generated.CheckSystemUpdateRequestObject) (generated.CheckSystemUpdateResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapSystemUpdate); err != nil {
		return nil, err
	}
	ctx = requestContext(ctx)
	activeHeads := s.countActiveHeads(ctx)
	info := s.updater.ForceCheck(ctx, activeHeads)
	return generated.CheckSystemUpdate200JSONResponse(toGeneratedUpdateInfo(info)), nil
}

// ApplySystemUpdate initiates an asynchronous server self-update operation.
func (s *Server) ApplySystemUpdate(ctx context.Context, req generated.ApplySystemUpdateRequestObject) (generated.ApplySystemUpdateResponseObject, error) {
	actor, err := s.authorize(ctx, auth.CapSystemUpdate)
	if err != nil {
		return nil, err
	}
	ctx = requestContext(ctx)
	applyReq := updater.ApplyRequest{}
	if req.Body != nil {
		if req.Body.TargetVersion != nil {
			applyReq.TargetVersion = *req.Body.TargetVersion
		}
		if req.Body.ForceWhenBusy != nil {
			applyReq.ForceWhenBusy = *req.Body.ForceWhenBusy
		}
		if req.Body.CleanupOldArtifacts != nil {
			v := *req.Body.CleanupOldArtifacts
			applyReq.CleanupOldArtifacts = &v
		}
	}
	activeHeads := s.countActiveHeads(ctx)
	op, err := s.updater.Apply(ctx, applyReq, activeHeads)
	if err != nil {
		reqID := strPtrOrNil(diagnostics.RequestID(ctx))
		switch {
		case errors.Is(err, updater.ErrExecutorDisabled):
			httpresponse.RecordRejection(ctx, "executor_disabled", err)
			return generated.ApplySystemUpdate501JSONResponse{
				Code:      "executor_disabled",
				Message:   "automatic update executor is not configured",
				RequestID: reqID,
			}, nil
		case errors.Is(err, updater.ErrManifestUnverified), errors.Is(err, updater.ErrInvalidTarget):
			httpresponse.RecordRejection(ctx, "invalid_update_target", err)
			msg := "requested target version does not match a verified upstream release"
			if errors.Is(err, updater.ErrManifestUnverified) {
				msg = "target release does not have a verified release manifest"
			}
			return generated.ApplySystemUpdate400JSONResponse{
				Code:      "invalid_update_target",
				Message:   msg,
				RequestID: reqID,
			}, nil
		case errors.Is(err, updater.ErrQueueBusy):
			httpresponse.RecordRejection(ctx, "queue_busy", err)
			return generated.ApplySystemUpdate409JSONResponse{
				Code:      "queue_busy",
				Message:   "merge queue currently has active head PRs; wait for idle or pass force_when_busy=true",
				RequestID: reqID,
			}, nil
		case errors.Is(err, updater.ErrUpdateInProgress):
			httpresponse.RecordRejection(ctx, "update_in_progress", err)
			return generated.ApplySystemUpdate409JSONResponse{
				Code:      "update_in_progress",
				Message:   "another update operation is already in progress",
				RequestID: reqID,
			}, nil
		default:
			return nil, err
		}
	}
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:   domain.AuditCategorySystem,
		Action:     domain.AuditActionSystemUpdateApplied,
		TargetType: "system_update",
		TargetID:   op.TargetVersion,
		Summary:    fmt.Sprintf("Initiated self-update from %s to %s (operation=%s)", op.FromVersion, op.TargetVersion, op.OperationID),
		SummaryKey: "audit_summary.system_update_applied",
		SummaryParams: map[string]string{
			"from":      op.FromVersion,
			"to":        op.TargetVersion,
			"operation": op.OperationID,
		},
		MetadataJSON: auth.MarshalAuditMetadata(map[string]any{
			"operation_id":    op.OperationID,
			"from_version":    op.FromVersion,
			"target_version":  op.TargetVersion,
			"force_when_busy": applyReq.ForceWhenBusy,
		}),
	})
	return generated.ApplySystemUpdate202JSONResponse(toGeneratedOperationStatus(op)), nil
}

// GetSystemUpdateStatus returns the latest server self-update operation status.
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
	var execUpdateRecommended *bool
	if info.ExecutorVersion != "" || info.ExecutorUpdateRecommended {
		v := info.ExecutorUpdateRecommended
		execUpdateRecommended = &v
	}
	return generated.UpdateInfoResponse{
		CurrentVersion:            info.CurrentVersion,
		GitCommit:                 info.GitCommit,
		BuildTime:                 info.BuildTime,
		Channel:                   generated.UpdateInfoResponseChannel(info.Channel),
		CheckEnabled:              info.CheckEnabled,
		CleanupOldArtifacts:       info.CleanupOldArtifacts,
		UpdateAvailable:           info.UpdateAvailable,
		LatestVersion:             strPtrOrNil(info.LatestVersion),
		LatestTag:                 strPtrOrNil(info.LatestTag),
		PublishedAt:               info.PublishedAt,
		ReleaseURL:                strPtrOrNil(info.ReleaseURL),
		ReleaseNotes:              strPtrOrNil(info.ReleaseNotes),
		ImageRef:                  strPtrOrNil(info.ImageRef),
		ImageDigest:               strPtrOrNil(info.ImageDigest),
		ManifestVerified:          info.ManifestVerified,
		ExecutorMode:              generated.UpdateExecutorMode(info.ExecutorMode),
		ExecutorVersion:           strPtrOrNil(info.ExecutorVersion),
		ExecutorUpdateRecommended: execUpdateRecommended,
		CanApply:                  info.CanApply,
		ActiveHeads:               info.ActiveHeads,
		LastCheckedAt:             info.LastCheckedAt,
		CheckError:                strPtrOrNil(info.CheckError),
		Operation:                 &op,
	}
}

func toGeneratedOperationStatus(op updater.OperationStatus) generated.UpdateOperationStatus {
	var cleanup *generated.UpdateCleanupSummary
	if op.CleanupSummary != nil {
		summary := &generated.UpdateCleanupSummary{
			Skipped:           op.CleanupSummary.Skipped,
			RemovedContainers: op.CleanupSummary.RemovedContainers,
			RemovedImages:     op.CleanupSummary.RemovedImages,
		}
		if len(op.CleanupSummary.Warnings) > 0 {
			warnings := append([]string(nil), op.CleanupSummary.Warnings...)
			summary.Warnings = &warnings
		}
		cleanup = summary
	}
	return generated.UpdateOperationStatus{
		OperationID:    op.OperationID,
		State:          generated.UpdateOperationState(op.State),
		Progress:       op.Progress,
		FromVersion:    op.FromVersion,
		TargetVersion:  op.TargetVersion,
		Message:        op.Message,
		BackupPath:     strPtrOrNil(op.BackupPath),
		CleanupSummary: cleanup,
		StartedAt:      op.StartedAt,
		UpdatedAt:      op.UpdatedAt,
		Error:          strPtrOrNil(op.Error),
	}
}
