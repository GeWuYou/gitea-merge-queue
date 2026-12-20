package handler

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/diagnostics"
	"github.com/GeWuYou/mergerail/internal/domain"
)

// GetNamingCatalog returns effective naming templates, variable specs, presets, and reference registries.
func (s *Server) GetNamingCatalog(ctx context.Context, request generated.GetNamingCatalogRequestObject) (generated.GetNamingCatalogResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapPoliciesRead); err != nil {
		return nil, err
	}
	reqCtx := requestContext(ctx)
	owner, repo, fullName, invalidMsg := parseOptionalRepoParam(request.Params.Repo)
	if invalidMsg != "" {
		return generated.GetNamingCatalog400JSONResponse{
			Code:      "bad_request",
			Message:   invalidMsg,
			RequestID: strPtrOrNil(diagnostics.RequestID(ctx)),
		}, nil
	}
	resolved := s.policy.ResolveNaming(reqCtx, owner, repo, "")
	return generated.GetNamingCatalog200JSONResponse(buildNamingCatalogResponse(resolved, fullName)), nil
}

// PreviewNaming validates and renders a naming template against a live or built-in sample context.
func (s *Server) PreviewNaming(ctx context.Context, request generated.PreviewNamingRequestObject) (generated.PreviewNamingResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapPoliciesRead); err != nil {
		return nil, err
	}
	if request.Body == nil {
		return generated.PreviewNaming400JSONResponse{
			Code:      "bad_request",
			Message:   "missing request body",
			RequestID: strPtrOrNil(diagnostics.RequestID(ctx)),
		}, nil
	}
	reqCtx := requestContext(ctx)
	slot := domain.NamingSlot(request.Body.Slot)
	valErrs := domain.ValidateNamingSlot(slot, request.Body.Template)

	kind := domain.CandidateKindBatch
	if request.Body.CandidateKind != nil && *request.Body.CandidateKind != "" {
		kind = domain.CandidateKind(*request.Body.CandidateKind)
	}
	sampleCtx, sampleSource := s.resolveNamingSampleContext(reqCtx, request.Body.Repo, request.Body.CandidateRef, kind)

	rendered := ""
	truncated := false
	if len(valErrs) == 0 {
		rendered, truncated = domain.RenderNamingTemplate(slot, request.Body.Template, sampleCtx)
	}

	return generated.PreviewNaming200JSONResponse{
		Valid:         len(valErrs) == 0,
		Slot:          request.Body.Slot,
		Rendered:      rendered,
		Truncated:     truncated,
		SampleSource:  sampleSource,
		SampleContext: toNamingSampleContextDTO(sampleCtx),
		Errors:        toNamingValidationErrorsDTO(valErrs),
	}, nil
}

// UpdateNaming validates, previews, or persists global or per-repository naming templates.
func (s *Server) UpdateNaming(ctx context.Context, request generated.UpdateNamingRequestObject) (generated.UpdateNamingResponseObject, error) {
	actor, err := s.authorize(ctx, auth.CapPoliciesWrite)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return generated.UpdateNaming400JSONResponse{
			Code:      "bad_request",
			Message:   "missing request body",
			RequestID: strPtrOrNil(diagnostics.RequestID(ctx)),
			Errors:    []generated.NamingValidationError{},
		}, nil
	}
	reqCtx := requestContext(ctx)
	body := *request.Body
	dryRun := body.DryRun != nil && *body.DryRun

	switch body.Scope {
	case generated.UpdateNamingRequestScopeGlobal:
		return s.updateGlobalNaming(ctx, reqCtx, actor, body, dryRun)
	case generated.UpdateNamingRequestScopeRepo:
		return s.updateRepoNaming(ctx, reqCtx, actor, body, dryRun)
	default:
		return generated.UpdateNaming400JSONResponse{
			Code:      "bad_request",
			Message:   fmt.Sprintf("invalid scope %q: expected global or repo", body.Scope),
			RequestID: strPtrOrNil(diagnostics.RequestID(ctx)),
			Errors:    []generated.NamingValidationError{},
		}, nil
	}
}

func (s *Server) updateGlobalNaming(
	ctx, reqCtx context.Context,
	actor *auth.Actor,
	body generated.UpdateNamingRequest,
	dryRun bool,
) (generated.UpdateNamingResponseObject, error) {
	for attempt := range 3 {
		cur := s.policy.Global()
		before := cur.Naming.Clone()
		after := applyNamingMutation(before, body.Templates, body.ResetSlots)
		if err := domain.ValidateNamingTemplates(after); err != nil {
			return namingValidation400(ctx, err), nil
		}

		sampleCtx := domain.DefaultNamingSampleContext(domain.CandidateKindBatch)
		changes := computeGlobalNamingChanges(before, after, sampleCtx)
		if dryRun {
			ver := cur.Version
			return generated.UpdateNaming200JSONResponse{
				Applied:       false,
				Scope:         generated.UpdateNamingResponseScopeGlobal,
				Changes:       changes,
				PolicyVersion: &ver,
			}, nil
		}

		next := cur
		next.Naming = after
		saved, err := s.policy.UpdateGlobal(reqCtx, next)
		if err != nil {
			if errors.Is(err, domain.ErrVersionConflict) && attempt < 2 {
				continue
			}
			if errors.Is(err, domain.ErrVersionConflict) {
				return generated.UpdateNaming409JSONResponse{
					Code:      "version_conflict",
					Message:   "policy was modified concurrently; refresh and retry",
					RequestID: strPtrOrNil(diagnostics.RequestID(ctx)),
				}, nil
			}
			if errors.Is(err, domain.ErrInvalidPolicy) {
				return namingValidation400(ctx, err), nil
			}
			return nil, err
		}
		if len(changes) > 0 {
			s.recordNamingAudit(ctx, actor, "global", "", changes)
		}
		ver := saved.Version
		return generated.UpdateNaming200JSONResponse{
			Applied:       true,
			Scope:         generated.UpdateNamingResponseScopeGlobal,
			Changes:       changes,
			PolicyVersion: &ver,
		}, nil
	}
	return generated.UpdateNaming409JSONResponse{
		Code:      "version_conflict",
		Message:   "policy was modified concurrently; refresh and retry",
		RequestID: strPtrOrNil(diagnostics.RequestID(ctx)),
	}, nil
}

func (s *Server) updateRepoNaming(
	ctx, reqCtx context.Context,
	actor *auth.Actor,
	body generated.UpdateNamingRequest,
	dryRun bool,
) (generated.UpdateNamingResponseObject, error) {
	owner, repo, fullName, invalidMsg := parseOptionalRepoParam(body.Repo)
	if invalidMsg != "" || fullName == "" {
		msg := "repo (owner/repo) is required when scope is repo"
		if invalidMsg != "" {
			msg = invalidMsg
		}
		return generated.UpdateNaming400JSONResponse{
			Code:      "bad_request",
			Message:   msg,
			RequestID: strPtrOrNil(diagnostics.RequestID(ctx)),
			Errors:    []generated.NamingValidationError{},
		}, nil
	}

	curOv := domain.RepoOverride{RepoFullName: fullName}
	for _, existing := range s.policy.RepoOverrides() {
		if strings.EqualFold(existing.RepoFullName, fullName) {
			curOv = existing
			break
		}
	}
	curOv.RepoFullName = fullName
	before := curOv.Naming.Clone()
	after := applyNamingMutation(before, body.Templates, body.ResetSlots)
	if err := domain.ValidateNamingTemplates(after); err != nil {
		return namingValidation400(ctx, err), nil
	}

	resolved := s.policy.ResolveNaming(reqCtx, owner, repo, "")
	sampleCtx, _ := s.resolveNamingSampleContext(reqCtx, &fullName, nil, domain.CandidateKindBatch)
	changes := computeRepoNamingChanges(before, after, resolved, sampleCtx)

	if dryRun {
		return generated.UpdateNaming200JSONResponse{
			Applied: false,
			Scope:   generated.UpdateNamingResponseScopeRepo,
			Repo:    &fullName,
			Changes: changes,
		}, nil
	}

	curOv.Naming = after
	if _, err := s.policy.UpsertRepoOverride(reqCtx, curOv); err != nil {
		if errors.Is(err, domain.ErrInvalidPolicy) {
			return namingValidation400(ctx, err), nil
		}
		return nil, err
	}
	if len(changes) > 0 {
		s.recordNamingAudit(ctx, actor, "repo", fullName, changes)
	}
	return generated.UpdateNaming200JSONResponse{
		Applied: true,
		Scope:   generated.UpdateNamingResponseScopeRepo,
		Repo:    &fullName,
		Changes: changes,
	}, nil
}

func (s *Server) recordNamingAudit(ctx context.Context, actor *auth.Actor, scope, repo string, changes []generated.NamingSlotChange) {
	targetID := "global"
	if scope == "repo" && repo != "" {
		targetID = repo
	}
	slotNames := make([]string, 0, len(changes))
	diffMeta := make([]map[string]any, 0, len(changes))
	for _, ch := range changes {
		slotNames = append(slotNames, string(ch.Slot))
		diffMeta = append(diffMeta, map[string]any{
			"slot":   ch.Slot,
			"before": ch.Before,
			"after":  ch.After,
		})
	}
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:   domain.AuditCategoryPolicy,
		Action:     domain.AuditActionPolicyNamingUpdated,
		TargetType: "naming",
		TargetID:   targetID,
		Summary:    fmt.Sprintf("Updated %s naming templates (%s)", targetID, strings.Join(slotNames, ", ")),
		SummaryKey: "audit_summary.naming_updated",
		SummaryParams: map[string]string{
			"target": targetID,
			"slots":  strings.Join(slotNames, ", "),
		},
		MetadataJSON: auth.MarshalAuditMetadata(map[string]any{
			"scope":   scope,
			"repo":    repo,
			"changes": diffMeta,
		}),
	})
}
