package handler

import (
	"context"
	"fmt"
	"strconv"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/diagnostics"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
)

// GetGlobalPolicy returns the current global merge queue policy.
func (s *Server) GetGlobalPolicy(ctx context.Context, _ generated.GetGlobalPolicyRequestObject) (generated.GetGlobalPolicyResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapPoliciesRead); err != nil {
		return nil, err
	}
	return generated.GetGlobalPolicy200JSONResponse(toGlobalPolicyDTO(s.policy.Global())), nil
}

// UpdateGlobalPolicy persists a new global merge queue policy with optimistic CAS versioning.
func (s *Server) UpdateGlobalPolicy(ctx context.Context, request generated.UpdateGlobalPolicyRequestObject) (generated.UpdateGlobalPolicyResponseObject, error) {
	actor, err := s.authorize(ctx, auth.CapPoliciesWrite)
	if err != nil {
		return nil, err
	}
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
			httpresponse.RecordRejection(ctx, "invalid_policy", err)
			return generated.UpdateGlobalPolicy400JSONResponse{
				Code:      "invalid_policy",
				Message:   "invalid global policy configuration",
				RequestID: strPtrOrNil(diagnostics.RequestID(ctx)),
			}, nil
		}
		return nil, err
	}
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryPolicy,
		Action:        domain.AuditActionPolicyGlobalUpdated,
		TargetType:    "policy",
		TargetID:      "global",
		Summary:       fmt.Sprintf("Updated global policy to v%d (enabled=%v, dry_run=%v, batch=%v)", saved.Version, saved.Enabled, saved.DryRun, saved.BatchEnabled),
		SummaryKey:    "audit_summary.global_policy_updated",
		SummaryParams: map[string]string{"version": strconv.Itoa(saved.Version), "enabled": strconv.FormatBool(saved.Enabled), "dry_run": strconv.FormatBool(saved.DryRun), "batch": strconv.FormatBool(saved.BatchEnabled)},
		MetadataJSON:  auth.MarshalAuditMetadata(map[string]any{"version": saved.Version, "enabled": saved.Enabled, "dry_run": saved.DryRun, "batch_enabled": saved.BatchEnabled}),
	})
	return generated.UpdateGlobalPolicy200JSONResponse(toGlobalPolicyDTO(saved)), nil
}

// ListRunnerPools lists configured CI runner concurrency pools.
func (s *Server) ListRunnerPools(ctx context.Context, _ generated.ListRunnerPoolsRequestObject) (generated.ListRunnerPoolsResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapPoliciesRead); err != nil {
		return nil, err
	}
	pools := s.policy.Pools()
	out := make([]generated.RunnerPool, 0, len(pools))
	for _, p := range pools {
		out = append(out, toRunnerPoolDTO(p))
	}
	return generated.ListRunnerPools200JSONResponse{Pools: out}, nil
}

// UpsertRunnerPool creates or updates a named CI runner pool.
func (s *Server) UpsertRunnerPool(ctx context.Context, request generated.UpsertRunnerPoolRequestObject) (generated.UpsertRunnerPoolResponseObject, error) {
	actor, err := s.authorize(ctx, auth.CapPoliciesWrite)
	if err != nil {
		return nil, err
	}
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
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryPolicy,
		Action:        domain.AuditActionPolicyPoolUpdated,
		TargetType:    "pool",
		TargetID:      saved.Name,
		Summary:       fmt.Sprintf("Saved runner pool %q (max_active=%d, enabled=%v)", saved.Name, saved.MaxActive, saved.Enabled),
		SummaryKey:    "audit_summary.pool_updated",
		SummaryParams: map[string]string{"pool": saved.Name, "max_active": strconv.Itoa(saved.MaxActive), "enabled": strconv.FormatBool(saved.Enabled)},
		MetadataJSON:  auth.MarshalAuditMetadata(map[string]any{"pool": saved.Name, "max_active": saved.MaxActive, "enabled": saved.Enabled, "repo_patterns": saved.RepoPatterns}),
	})
	return generated.UpsertRunnerPool200JSONResponse(toRunnerPoolDTO(saved)), nil
}

// DeleteRunnerPool removes a named CI runner pool.
func (s *Server) DeleteRunnerPool(ctx context.Context, request generated.DeleteRunnerPoolRequestObject) (generated.DeleteRunnerPoolResponseObject, error) {
	actor, err := s.authorize(ctx, auth.CapPoliciesWrite)
	if err != nil {
		return nil, err
	}
	if err := s.policy.DeletePool(ctx, request.Name); err != nil {
		return nil, err
	}
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryPolicy,
		Action:        domain.AuditActionPolicyPoolDeleted,
		TargetType:    "pool",
		TargetID:      request.Name,
		Summary:       fmt.Sprintf("Deleted runner pool %q", request.Name),
		SummaryKey:    "audit_summary.pool_deleted",
		SummaryParams: map[string]string{"pool": request.Name},
		MetadataJSON:  auth.MarshalAuditMetadata(map[string]any{"pool": request.Name}),
	})
	return generated.DeleteRunnerPool200JSONResponse{Ok: true, Message: "runner pool deleted"}, nil
}

// ListRepoOverrides lists all per-repository policy overrides.
func (s *Server) ListRepoOverrides(ctx context.Context, _ generated.ListRepoOverridesRequestObject) (generated.ListRepoOverridesResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapPoliciesRead); err != nil {
		return nil, err
	}
	ovs := s.policy.RepoOverrides()
	out := make([]generated.RepoOverride, 0, len(ovs))
	for _, ov := range ovs {
		out = append(out, toRepoOverrideDTO(ov))
	}
	return generated.ListRepoOverrides200JSONResponse{Overrides: out}, nil
}

// UpsertRepoOverride creates or updates a per-repository policy override.
func (s *Server) UpsertRepoOverride(ctx context.Context, request generated.UpsertRepoOverrideRequestObject) (generated.UpsertRepoOverrideResponseObject, error) {
	actor, err := s.authorize(ctx, auth.CapPoliciesWrite)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, domain.ErrInvalidPolicy
	}
	ov := fromRepoOverrideDTO(request.Owner+"/"+request.Repo, *request.Body)
	saved, err := s.policy.UpsertRepoOverride(ctx, ov)
	if err != nil {
		return nil, err
	}
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryPolicy,
		Action:        domain.AuditActionPolicyRepoOverrideUpdated,
		TargetType:    "repo",
		TargetID:      saved.RepoFullName,
		Summary:       fmt.Sprintf("Updated repository policy override for %s", saved.RepoFullName),
		SummaryKey:    "audit_summary.repo_override_updated",
		SummaryParams: map[string]string{"repo": saved.RepoFullName},
		MetadataJSON:  auth.MarshalAuditMetadata(map[string]any{"repo": saved.RepoFullName, "paused": saved.Paused, "dry_run": saved.DryRun, "batch_enabled": saved.BatchEnabled}),
	})
	return generated.UpsertRepoOverride200JSONResponse(toRepoOverrideDTO(saved)), nil
}

// DeleteRepoOverride deletes a per-repository policy override.
func (s *Server) DeleteRepoOverride(ctx context.Context, request generated.DeleteRepoOverrideRequestObject) (generated.DeleteRepoOverrideResponseObject, error) {
	actor, err := s.authorize(ctx, auth.CapPoliciesWrite)
	if err != nil {
		return nil, err
	}
	fullName := request.Owner + "/" + request.Repo
	if err := s.policy.DeleteRepoOverride(ctx, fullName); err != nil {
		return nil, err
	}
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryPolicy,
		Action:        domain.AuditActionPolicyRepoOverrideDeleted,
		TargetType:    "repo",
		TargetID:      fullName,
		Summary:       fmt.Sprintf("Deleted repository policy override for %s", fullName),
		SummaryKey:    "audit_summary.repo_override_deleted",
		SummaryParams: map[string]string{"repo": fullName},
		MetadataJSON:  auth.MarshalAuditMetadata(map[string]any{"repo": fullName}),
	})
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
	flakyPatterns := append([]string(nil), p.CIFlakyRetryJobPatterns...)
	if flakyPatterns == nil {
		flakyPatterns = []string{}
	}
	weights := make(map[string]int, len(p.PriorityWeights))
	for k, v := range p.PriorityWeights {
		weights[k] = v
	}
	fallback := generated.GlobalPolicyBatchFallbackStrategy(p.EffectiveBatchFallbackStrategy())
	commitStyle := generated.GlobalPolicyBatchCommitStyle(p.EffectiveBatchCommitStyle())
	return generated.GlobalPolicy{
		Version:                            p.Version,
		Enabled:                            p.Enabled,
		DryRun:                             p.DryRun,
		EnrollmentMode:                     generated.EnrollmentMode(p.EffectiveEnrollmentMode()),
		MergeMethod:                        generated.GlobalPolicyMergeMethod(p.MergeMethod),
		UpdateStyle:                        generated.GlobalPolicyUpdateStyle(p.UpdateStyle),
		DeleteBranchAfterMerge:             generated.GlobalPolicyDeleteBranchAfterMerge(p.DeleteBranchAfterMerge),
		RequiredChecksMode:                 generated.GlobalPolicyRequiredChecksMode(p.RequiredChecksMode),
		ExplicitRequiredChecks:             &explicit,
		OnActivePush:                       generated.GlobalPolicyOnActivePush(p.OnActivePush),
		MaxActivePushRetries:               p.MaxActivePushRetries,
		CiAppearTimeoutSec:                 p.CIAppearTimeoutSec,
		CiTimeoutMin:                       p.CITimeoutMin,
		CiQueueWaitTimeoutMin:              intPtr(p.CIQueueWaitTimeoutMin),
		CiEarlyFailFast:                    boolPtr(p.CIEarlyFailFast),
		CiFlakyRetryMax:                    intPtr(p.CIFlakyRetryMax),
		CiFlakyRetryMaxFailedJobs:          intPtr(p.EffectiveCIFlakyRetryMaxFailedJobs()),
		CiFlakyRetryJobPatterns:            &flakyPatterns,
		ReconcileActiveSec:                 p.ReconcileActiveSec,
		ReconcileIdleSec:                   p.ReconcileIdleSec,
		CancelSupersededMainCi:             p.CancelSupersededMainCI,
		CancelQueuedPrCi:                   boolPtr(p.CancelQueuedPRCI),
		PrStatusCommentEnabled:             boolPtr(p.PRStatusCommentEnabled),
		SupersededMainWorkflows:            wfs,
		BatchEnabled:                       boolPtr(p.BatchEnabled),
		BatchMaxSize:                       intPtr(p.EffectiveBatchMaxSize()),
		BatchMinWaitSec:                    intPtr(p.BatchMinWaitSec),
		BatchFallbackStrategy:              &fallback,
		BatchCommitStyle:                   &commitStyle,
		SpeculativeDepth:                   intPtr(p.EffectiveSpeculativeDepth()),
		RunnerBackpressureEnabled:          boolPtr(p.RunnerBackpressureEnabled),
		RunnerBackpressureWaitingThreshold: intPtr(p.EffectiveRunnerBackpressureWaitingThreshold()),
		Naming:                             toNamingTemplatesDTO(p.Naming),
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
	batchFallback := "bisect"
	if dto.BatchFallbackStrategy != nil && string(*dto.BatchFallbackStrategy) != "" {
		batchFallback = string(*dto.BatchFallbackStrategy)
	}
	batchStyle := "merge"
	if dto.BatchCommitStyle != nil && string(*dto.BatchCommitStyle) != "" {
		batchStyle = string(*dto.BatchCommitStyle)
	}
	var ciFlakyPatterns []string
	if dto.CiFlakyRetryJobPatterns != nil {
		ciFlakyPatterns = append([]string(nil), (*dto.CiFlakyRetryJobPatterns)...)
	}
	return domain.GlobalPolicy{
		Version:                            dto.Version,
		Enabled:                            dto.Enabled,
		DryRun:                             dto.DryRun,
		EnrollmentMode:                     enrollmentMode,
		MergeMethod:                        string(dto.MergeMethod),
		UpdateStyle:                        string(dto.UpdateStyle),
		DeleteBranchAfterMerge:             string(dto.DeleteBranchAfterMerge),
		RequiredChecksMode:                 string(dto.RequiredChecksMode),
		ExplicitRequiredChecks:             explicit,
		OnActivePush:                       string(dto.OnActivePush),
		MaxActivePushRetries:               dto.MaxActivePushRetries,
		CIAppearTimeoutSec:                 dto.CiAppearTimeoutSec,
		CITimeoutMin:                       dto.CiTimeoutMin,
		CIQueueWaitTimeoutMin:              derefInt(dto.CiQueueWaitTimeoutMin, 0),
		CIEarlyFailFast:                    derefBool(dto.CiEarlyFailFast, false),
		CIFlakyRetryMax:                    derefInt(dto.CiFlakyRetryMax, 0),
		CIFlakyRetryMaxFailedJobs:          derefInt(dto.CiFlakyRetryMaxFailedJobs, 2),
		CIFlakyRetryJobPatterns:            ciFlakyPatterns,
		ReconcileActiveSec:                 dto.ReconcileActiveSec,
		ReconcileIdleSec:                   dto.ReconcileIdleSec,
		CancelSupersededMainCI:             dto.CancelSupersededMainCi,
		CancelQueuedPRCI:                   derefBool(dto.CancelQueuedPrCi, false),
		PRStatusCommentEnabled:             derefBool(dto.PrStatusCommentEnabled, false),
		SupersededMainWorkflow:             append([]string(nil), dto.SupersededMainWorkflows...),
		BatchEnabled:                       derefBool(dto.BatchEnabled, false),
		BatchMaxSize:                       derefInt(dto.BatchMaxSize, 3),
		BatchMinWaitSec:                    derefInt(dto.BatchMinWaitSec, 15),
		BatchFallbackStrategy:              batchFallback,
		BatchCommitStyle:                   batchStyle,
		SpeculativeDepth:                   derefInt(dto.SpeculativeDepth, 1),
		RunnerBackpressureEnabled:          derefBool(dto.RunnerBackpressureEnabled, false),
		RunnerBackpressureWaitingThreshold: derefInt(dto.RunnerBackpressureWaitingThreshold, 4),
		Naming:                             fromNamingTemplatesDTO(dto.Naming),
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
	var explicit, wfs, flakyPatterns *[]string
	if len(ov.ExplicitRequiredChecks) > 0 {
		cp := append([]string(nil), ov.ExplicitRequiredChecks...)
		explicit = &cp
	}
	if len(ov.SupersededMainWorkflow) > 0 {
		cp := append([]string(nil), ov.SupersededMainWorkflow...)
		wfs = &cp
	}
	if len(ov.CIFlakyRetryJobPatterns) > 0 {
		cp := append([]string(nil), ov.CIFlakyRetryJobPatterns...)
		flakyPatterns = &cp
	}
	upd := ov.UpdatedAt
	return generated.RepoOverride{
		RepoFullName:                       ov.RepoFullName,
		Paused:                             ov.Paused,
		DryRun:                             ov.DryRun,
		EnrollmentMode:                     strPtrOrNil(ov.EnrollmentMode),
		MergeMethod:                        strPtrOrNil(ov.MergeMethod),
		UpdateStyle:                        strPtrOrNil(ov.UpdateStyle),
		DeleteBranchAfterMerge:             strPtrOrNil(ov.DeleteBranchAfterMerge),
		RequiredChecksMode:                 strPtrOrNil(ov.RequiredChecksMode),
		ExplicitRequiredChecks:             explicit,
		OnActivePush:                       strPtrOrNil(ov.OnActivePush),
		CiTimeoutMin:                       ov.CITimeoutMin,
		CiQueueWaitTimeoutMin:              ov.CIQueueWaitTimeoutMin,
		CiEarlyFailFast:                    ov.CIEarlyFailFast,
		CiFlakyRetryMax:                    ov.CIFlakyRetryMax,
		CiFlakyRetryMaxFailedJobs:          ov.CIFlakyRetryMaxFailedJobs,
		CiFlakyRetryJobPatterns:            flakyPatterns,
		CancelSupersededMainCi:             ov.CancelSupersededMainCI,
		CancelQueuedPrCi:                   ov.CancelQueuedPRCI,
		PrStatusCommentEnabled:             ov.PRStatusCommentEnabled,
		SupersededMainWorkflows:            wfs,
		BatchEnabled:                       ov.BatchEnabled,
		BatchMaxSize:                       ov.BatchMaxSize,
		BatchMinWaitSec:                    ov.BatchMinWaitSec,
		BatchFallbackStrategy:              strPtrOrNil(ov.BatchFallbackStrategy),
		BatchCommitStyle:                   strPtrOrNil(ov.BatchCommitStyle),
		SpeculativeDepth:                   ov.SpeculativeDepth,
		RunnerBackpressureEnabled:          ov.RunnerBackpressureEnabled,
		RunnerBackpressureWaitingThreshold: ov.RunnerBackpressureWaitingThreshold,
		Naming:                             toNamingTemplatesDTO(ov.Naming),
		UpdatedAt:                          &upd,
	}
}

func fromRepoOverrideDTO(fullName string, dto generated.RepoOverride) domain.RepoOverride {
	ov := domain.RepoOverride{
		RepoFullName:                       fullName,
		Paused:                             dto.Paused,
		DryRun:                             dto.DryRun,
		CITimeoutMin:                       dto.CiTimeoutMin,
		CIQueueWaitTimeoutMin:              dto.CiQueueWaitTimeoutMin,
		CIEarlyFailFast:                    dto.CiEarlyFailFast,
		CIFlakyRetryMax:                    dto.CiFlakyRetryMax,
		CIFlakyRetryMaxFailedJobs:          dto.CiFlakyRetryMaxFailedJobs,
		CancelSupersededMainCI:             dto.CancelSupersededMainCi,
		CancelQueuedPRCI:                   dto.CancelQueuedPrCi,
		PRStatusCommentEnabled:             dto.PrStatusCommentEnabled,
		BatchEnabled:                       dto.BatchEnabled,
		BatchMaxSize:                       dto.BatchMaxSize,
		BatchMinWaitSec:                    dto.BatchMinWaitSec,
		SpeculativeDepth:                   dto.SpeculativeDepth,
		RunnerBackpressureEnabled:          dto.RunnerBackpressureEnabled,
		RunnerBackpressureWaitingThreshold: dto.RunnerBackpressureWaitingThreshold,
	}
	if dto.BatchFallbackStrategy != nil {
		ov.BatchFallbackStrategy = *dto.BatchFallbackStrategy
	}
	if dto.BatchCommitStyle != nil {
		ov.BatchCommitStyle = *dto.BatchCommitStyle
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
	if dto.CiFlakyRetryJobPatterns != nil {
		ov.CIFlakyRetryJobPatterns = append([]string(nil), (*dto.CiFlakyRetryJobPatterns)...)
	}
	ov.Naming = fromNamingTemplatesDTO(dto.Naming)
	return ov
}

func derefInt(p *int, def int) int {
	if p == nil {
		return def
	}
	return *p
}

func derefBool(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}
