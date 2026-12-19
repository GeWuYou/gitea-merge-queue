package handler

import (
	"context"

	"github.com/GeWuYou/gitea-merge-queue/internal/api/generated"
	"github.com/GeWuYou/gitea-merge-queue/internal/auth"
)

func (s *Server) ListRepos(ctx context.Context, _ generated.ListReposRequestObject) (generated.ListReposResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapReposRead); err != nil {
		return nil, err
	}
	diags, err := s.engine.RepoDiagnostics(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]generated.RepoDiagnostic, 0, len(diags))
	for _, d := range diags {
		ctxs := d.StatusCheckContexts
		if ctxs == nil {
			ctxs = []string{}
		}
		var enrollMode *generated.EnrollmentMode
		if d.EnrollmentMode != "" {
			em := generated.EnrollmentMode(d.EnrollmentMode)
			enrollMode = &em
		}
		out = append(out, generated.RepoDiagnostic{
			FullName:                   d.FullName,
			DefaultBranch:              d.DefaultBranch,
			DefaultMergeStyle:          d.DefaultMergeStyle,
			Managed:                    d.Managed,
			Paused:                     d.Paused,
			DryRun:                     d.DryRun,
			PoolName:                   d.PoolName,
			EnrollmentMode:             enrollMode,
			HasBranchProtection:        d.HasBranchProtection,
			StatusCheckEnabled:         d.StatusCheckEnabled,
			BlockOnOutdatedBranch:      d.BlockOnOutdatedBranch,
			BlockAdminMergeOverride:    d.BlockAdminMergeOverride,
			RequiredApprovals:          intPtr(d.RequiredApprovals),
			AllowFastForwardOnlyMerge:  boolPtr(d.AllowFastForwardOnlyMerge),
			AllowManualMerge:           boolPtr(d.AllowManualMerge),
			AutodetectManualMerge:      boolPtr(d.AutodetectManualMerge),
			BatchCompatible:            boolPtr(d.BatchCompatible),
			BatchIncompatibilityReason: strPtrOrNil(d.BatchIncompatibility),
			StatusCheckContexts:        ctxs,
			HTMLURL:                    strPtrOrNil(d.HTMLURL),
		})
	}
	return generated.ListRepos200JSONResponse{Repos: out}, nil
}

func (s *Server) SyncRepoLabels(ctx context.Context, request generated.SyncRepoLabelsRequestObject) (generated.SyncRepoLabelsResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapReposWrite); err != nil {
		return nil, err
	}
	created, existing, err := s.engine.SyncRepoLabels(ctx, request.Owner, request.Repo)
	if err != nil {
		return nil, err
	}
	return generated.SyncRepoLabels200JSONResponse{
		Created:  created,
		Existing: existing,
	}, nil
}

func (s *Server) EnableRepoBatchPrerequisites(ctx context.Context, request generated.EnableRepoBatchPrerequisitesRequestObject) (generated.EnableRepoBatchPrerequisitesResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapReposWrite); err != nil {
		return nil, err
	}
	if _, err := s.engine.EnableBatchPrerequisites(ctx, request.Owner, request.Repo); err != nil {
		return nil, err
	}
	return generated.EnableRepoBatchPrerequisites200JSONResponse{
		Ok:      true,
		Message: "batch prerequisites enabled (fast-forward-only, manual merge, autodetect manual merge)",
	}, nil
}
