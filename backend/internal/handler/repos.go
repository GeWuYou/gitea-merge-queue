package handler

import (
	"context"

	"github.com/GeWuYou/gitea-merge-queue/internal/api/generated"
)

func (s *Server) ListRepos(ctx context.Context, _ generated.ListReposRequestObject) (generated.ListReposResponseObject, error) {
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
			FullName:                d.FullName,
			DefaultBranch:           d.DefaultBranch,
			DefaultMergeStyle:       d.DefaultMergeStyle,
			Managed:                 d.Managed,
			Paused:                  d.Paused,
			DryRun:                  d.DryRun,
			PoolName:                d.PoolName,
			EnrollmentMode:          enrollMode,
			HasBranchProtection:     d.HasBranchProtection,
			StatusCheckEnabled:      d.StatusCheckEnabled,
			BlockOnOutdatedBranch:   d.BlockOnOutdatedBranch,
			BlockAdminMergeOverride: d.BlockAdminMergeOverride,
			StatusCheckContexts:     ctxs,
			HTMLURL:                 strPtrOrNil(d.HTMLURL),
		})
	}
	return generated.ListRepos200JSONResponse{Repos: out}, nil
}

func (s *Server) SyncRepoLabels(ctx context.Context, request generated.SyncRepoLabelsRequestObject) (generated.SyncRepoLabelsResponseObject, error) {
	created, existing, err := s.engine.SyncRepoLabels(ctx, request.Owner, request.Repo)
	if err != nil {
		return nil, err
	}
	return generated.SyncRepoLabels200JSONResponse{
		Created:  created,
		Existing: existing,
	}, nil
}
