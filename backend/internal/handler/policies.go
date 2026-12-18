package handler

import (
	"context"

	"github.com/GeWuYou/gitea-merge-queue/internal/api/generated"
	"github.com/GeWuYou/gitea-merge-queue/internal/diagnostics"
	"github.com/GeWuYou/gitea-merge-queue/internal/domain"
)

func (s *Server) GetGlobalPolicy(_ context.Context, _ generated.GetGlobalPolicyRequestObject) (generated.GetGlobalPolicyResponseObject, error) {
	return generated.GetGlobalPolicy200JSONResponse(toGlobalPolicyDTO(s.policy.Global())), nil
}

func (s *Server) UpdateGlobalPolicy(ctx context.Context, request generated.UpdateGlobalPolicyRequestObject) (generated.UpdateGlobalPolicyResponseObject, error) {
	if request.Body == nil {
		return generated.UpdateGlobalPolicy400JSONResponse{
			Code:      "bad_request",
			Message:   "missing request body",
			RequestID: strPtrOrNil(diagnostics.RequestID(ctx)),
		}, nil
	}
	next := fromGlobalPolicyDTO(*request.Body)
	saved, err := s.policy.UpdateGlobal(ctx, next)
	if err != nil {
		if isErr(err, domain.ErrVersionConflict) {
			return generated.UpdateGlobalPolicy409JSONResponse{
				Code:      "version_conflict",
				Message:   "policy was modified concurrently; refresh and retry",
				RequestID: strPtrOrNil(diagnostics.RequestID(ctx)),
			}, nil
		}
		if isErr(err, domain.ErrInvalidPolicy) {
			return generated.UpdateGlobalPolicy400JSONResponse{
				Code:      "invalid_policy",
				Message:   err.Error(),
				RequestID: strPtrOrNil(diagnostics.RequestID(ctx)),
			}, nil
		}
		return nil, err
	}
	return generated.UpdateGlobalPolicy200JSONResponse(toGlobalPolicyDTO(saved)), nil
}

func (s *Server) ListRunnerPools(_ context.Context, _ generated.ListRunnerPoolsRequestObject) (generated.ListRunnerPoolsResponseObject, error) {
	pools := s.policy.Pools()
	out := make([]generated.RunnerPool, 0, len(pools))
	for _, p := range pools {
		out = append(out, toRunnerPoolDTO(p))
	}
	return generated.ListRunnerPools200JSONResponse{Pools: out}, nil
}

func (s *Server) UpsertRunnerPool(ctx context.Context, request generated.UpsertRunnerPoolRequestObject) (generated.UpsertRunnerPoolResponseObject, error) {
	if request.Body == nil {
		return nil, domain.ErrInvalidPolicy
	}
	pool := domain.RunnerPool{
		Name:         request.Name,
		MaxActive:    request.Body.MaxActive,
		RepoPatterns: request.Body.RepoPatterns,
		Enabled:      request.Body.Enabled,
	}
	saved, err := s.policy.UpsertPool(ctx, pool)
	if err != nil {
		return nil, err
	}
	return generated.UpsertRunnerPool200JSONResponse(toRunnerPoolDTO(saved)), nil
}

func (s *Server) DeleteRunnerPool(ctx context.Context, request generated.DeleteRunnerPoolRequestObject) (generated.DeleteRunnerPoolResponseObject, error) {
	if err := s.policy.DeletePool(ctx, request.Name); err != nil {
		return nil, err
	}
	return generated.DeleteRunnerPool200JSONResponse{Ok: true, Message: "runner pool deleted"}, nil
}

func (s *Server) ListRepoOverrides(_ context.Context, _ generated.ListRepoOverridesRequestObject) (generated.ListRepoOverridesResponseObject, error) {
	ovs := s.policy.RepoOverrides()
	out := make([]generated.RepoOverride, 0, len(ovs))
	for _, ov := range ovs {
		out = append(out, toRepoOverrideDTO(ov))
	}
	return generated.ListRepoOverrides200JSONResponse{Overrides: out}, nil
}

func (s *Server) UpsertRepoOverride(ctx context.Context, request generated.UpsertRepoOverrideRequestObject) (generated.UpsertRepoOverrideResponseObject, error) {
	if request.Body == nil {
		return nil, domain.ErrInvalidPolicy
	}
	ov := fromRepoOverrideDTO(request.Owner+"/"+request.Repo, *request.Body)
	saved, err := s.policy.UpsertRepoOverride(ctx, ov)
	if err != nil {
		return nil, err
	}
	return generated.UpsertRepoOverride200JSONResponse(toRepoOverrideDTO(saved)), nil
}

func (s *Server) DeleteRepoOverride(ctx context.Context, request generated.DeleteRepoOverrideRequestObject) (generated.DeleteRepoOverrideResponseObject, error) {
	if err := s.policy.DeleteRepoOverride(ctx, request.Owner+"/"+request.Repo); err != nil {
		return nil, err
	}
	return generated.DeleteRepoOverride200JSONResponse{Ok: true, Message: "repo override deleted"}, nil
}

func toGlobalPolicyDTO(p domain.GlobalPolicy) generated.GlobalPolicy {
	explicit := append([]string(nil), p.ExplicitRequiredChecks...)
	allow := append([]string(nil), p.RepoAllowlist...)
	if allow == nil {
		allow = []string{}
	}
	deny := append([]string(nil), p.RepoDenylist...)
	if deny == nil {
		deny = []string{}
	}
	wfs := append([]string(nil), p.SupersededMainWorkflow...)
	if wfs == nil {
		wfs = []string{}
	}
	holds := append([]string(nil), p.HoldLabels...)
	if holds == nil {
		holds = []string{}
	}
	weights := make(map[string]int, len(p.PriorityWeights))
	for k, v := range p.PriorityWeights {
		weights[k] = v
	}
	return generated.GlobalPolicy{
		Version:                 p.Version,
		Enabled:                 p.Enabled,
		DryRun:                  p.DryRun,
		EnrollmentMode:          generated.EnrollmentMode(p.EffectiveEnrollmentMode()),
		MergeMethod:             generated.GlobalPolicyMergeMethod(p.MergeMethod),
		UpdateStyle:             generated.GlobalPolicyUpdateStyle(p.UpdateStyle),
		DeleteBranchAfterMerge:  generated.GlobalPolicyDeleteBranchAfterMerge(p.DeleteBranchAfterMerge),
		RequiredChecksMode:      generated.GlobalPolicyRequiredChecksMode(p.RequiredChecksMode),
		ExplicitRequiredChecks:  &explicit,
		OnActivePush:            generated.GlobalPolicyOnActivePush(p.OnActivePush),
		MaxActivePushRetries:    p.MaxActivePushRetries,
		CiAppearTimeoutSec:      p.CIAppearTimeoutSec,
		CiTimeoutMin:            p.CITimeoutMin,
		ReconcileActiveSec:      p.ReconcileActiveSec,
		ReconcileIdleSec:        p.ReconcileIdleSec,
		CancelSupersededMainCi:  p.CancelSupersededMainCI,
		SupersededMainWorkflows: wfs,
		Labels: generated.LabelConfig{
			Queue:  p.Labels.Queue,
			Failed: p.Labels.Failed,
			Paused: strPtrOrNil(p.Labels.Paused),
		},
		HoldLabels:      holds,
		PriorityWeights: weights,
		RepoAllowlist:   allow,
		RepoDenylist:    deny,
	}
}

func fromGlobalPolicyDTO(dto generated.GlobalPolicy) domain.GlobalPolicy {
	var explicit []string
	if dto.ExplicitRequiredChecks != nil {
		explicit = append([]string(nil), (*dto.ExplicitRequiredChecks)...)
	}
	paused := ""
	if dto.Labels.Paused != nil {
		paused = *dto.Labels.Paused
	}
	weights := make(map[string]int, len(dto.PriorityWeights))
	for k, v := range dto.PriorityWeights {
		weights[k] = v
	}
	enrollmentMode := string(dto.EnrollmentMode)
	if enrollmentMode == "" {
		enrollmentMode = "label"
	}
	return domain.GlobalPolicy{
		Version:                dto.Version,
		Enabled:                dto.Enabled,
		DryRun:                 dto.DryRun,
		EnrollmentMode:         enrollmentMode,
		MergeMethod:            string(dto.MergeMethod),
		UpdateStyle:            string(dto.UpdateStyle),
		DeleteBranchAfterMerge: string(dto.DeleteBranchAfterMerge),
		RequiredChecksMode:     string(dto.RequiredChecksMode),
		ExplicitRequiredChecks: explicit,
		OnActivePush:           string(dto.OnActivePush),
		MaxActivePushRetries:   dto.MaxActivePushRetries,
		CIAppearTimeoutSec:     dto.CiAppearTimeoutSec,
		CITimeoutMin:           dto.CiTimeoutMin,
		ReconcileActiveSec:     dto.ReconcileActiveSec,
		ReconcileIdleSec:       dto.ReconcileIdleSec,
		CancelSupersededMainCI: dto.CancelSupersededMainCi,
		SupersededMainWorkflow: append([]string(nil), dto.SupersededMainWorkflows...),
		Labels: domain.LabelConfig{
			Queue:  dto.Labels.Queue,
			Failed: dto.Labels.Failed,
			Paused: paused,
		},
		HoldLabels:      append([]string(nil), dto.HoldLabels...),
		PriorityWeights: weights,
		RepoAllowlist:   append([]string(nil), dto.RepoAllowlist...),
		RepoDenylist:    append([]string(nil), dto.RepoDenylist...),
	}
}

func toRunnerPoolDTO(p domain.RunnerPool) generated.RunnerPool {
	patterns := append([]string(nil), p.RepoPatterns...)
	if patterns == nil {
		patterns = []string{}
	}
	upd := p.UpdatedAt
	return generated.RunnerPool{
		Name:         p.Name,
		MaxActive:    p.MaxActive,
		RepoPatterns: patterns,
		Enabled:      p.Enabled,
		UpdatedAt:    &upd,
	}
}

func toRepoOverrideDTO(ov domain.RepoOverride) generated.RepoOverride {
	var explicit, wfs *[]string
	if len(ov.ExplicitRequiredChecks) > 0 {
		cp := append([]string(nil), ov.ExplicitRequiredChecks...)
		explicit = &cp
	}
	if len(ov.SupersededMainWorkflow) > 0 {
		cp := append([]string(nil), ov.SupersededMainWorkflow...)
		wfs = &cp
	}
	upd := ov.UpdatedAt
	return generated.RepoOverride{
		RepoFullName:            ov.RepoFullName,
		Paused:                  ov.Paused,
		DryRun:                  ov.DryRun,
		EnrollmentMode:          strPtrOrNil(ov.EnrollmentMode),
		MergeMethod:             strPtrOrNil(ov.MergeMethod),
		UpdateStyle:             strPtrOrNil(ov.UpdateStyle),
		DeleteBranchAfterMerge:  strPtrOrNil(ov.DeleteBranchAfterMerge),
		RequiredChecksMode:      strPtrOrNil(ov.RequiredChecksMode),
		ExplicitRequiredChecks:  explicit,
		OnActivePush:            strPtrOrNil(ov.OnActivePush),
		CiTimeoutMin:            ov.CITimeoutMin,
		CancelSupersededMainCi:  ov.CancelSupersededMainCI,
		SupersededMainWorkflows: wfs,
		UpdatedAt:               &upd,
	}
}

func fromRepoOverrideDTO(fullName string, dto generated.RepoOverride) domain.RepoOverride {
	ov := domain.RepoOverride{
		RepoFullName:           fullName,
		Paused:                 dto.Paused,
		DryRun:                 dto.DryRun,
		CITimeoutMin:           dto.CiTimeoutMin,
		CancelSupersededMainCI: dto.CancelSupersededMainCi,
	}
	if dto.EnrollmentMode != nil {
		ov.EnrollmentMode = *dto.EnrollmentMode
	}
	if dto.MergeMethod != nil {
		ov.MergeMethod = *dto.MergeMethod
	}
	if dto.UpdateStyle != nil {
		ov.UpdateStyle = *dto.UpdateStyle
	}
	if dto.DeleteBranchAfterMerge != nil {
		ov.DeleteBranchAfterMerge = *dto.DeleteBranchAfterMerge
	}
	if dto.RequiredChecksMode != nil {
		ov.RequiredChecksMode = *dto.RequiredChecksMode
	}
	if dto.ExplicitRequiredChecks != nil {
		ov.ExplicitRequiredChecks = append([]string(nil), (*dto.ExplicitRequiredChecks)...)
	}
	if dto.OnActivePush != nil {
		ov.OnActivePush = *dto.OnActivePush
	}
	if dto.SupersededMainWorkflows != nil {
		ov.SupersededMainWorkflow = append([]string(nil), (*dto.SupersededMainWorkflows)...)
	}
	return ov
}
