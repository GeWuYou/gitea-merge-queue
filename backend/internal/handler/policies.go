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
	ctx = requestContext(ctx)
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
	ctx = requestContext(ctx)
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
	ctx = requestContext(ctx)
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
	fullName := request.Owner + "/" + request.Repo
	actor, err := s.authorizeRepo(ctx, auth.CapPoliciesWrite, fullName)
	if err != nil {
		return nil, err
	}
	ctx = requestContext(ctx)
	if request.Body == nil {
		return nil, domain.ErrInvalidPolicy
	}
	ov := fromRepoOverrideDTO(fullName, *request.Body)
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
	fullName := request.Owner + "/" + request.Repo
	actor, err := s.authorizeRepo(ctx, auth.CapPoliciesWrite, fullName)
	if err != nil {
		return nil, err
	}
	ctx = requestContext(ctx)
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

// Policy DTO converters live in policies_dto.go.
