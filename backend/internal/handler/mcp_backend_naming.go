package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/domain"
)

func formatMCPBackendErr(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, domain.ErrUnauthorized):
		return fmt.Errorf("401 unauthorized: %w", err)
	case errors.Is(err, domain.ErrForbidden),
		errors.Is(err, domain.ErrSystemRoleProtected):
		return fmt.Errorf("403 forbidden: %w", err)
	case errors.Is(err, domain.ErrNotFound),
		errors.Is(err, domain.ErrRoleNotFound),
		errors.Is(err, domain.ErrUserNotFound):
		return fmt.Errorf("404 not found: %w", err)
	case errors.Is(err, domain.ErrInvalidPolicy):
		return fmt.Errorf("400 bad request: %w", err)
	case errors.Is(err, domain.ErrVersionConflict),
		errors.Is(err, domain.ErrAlreadyQueued),
		errors.Is(err, domain.ErrPRNotOpen),
		errors.Is(err, domain.ErrLastAdmin),
		errors.Is(err, domain.ErrRoleInUse),
		errors.Is(err, domain.ErrRoleAlreadyExists),
		errors.Is(err, domain.ErrUserAlreadyExists),
		errors.Is(err, domain.ErrSelfDelete),
		errors.Is(err, domain.ErrAdminLockout):
		return fmt.Errorf("409 conflict: %w", err)
	default:
		return err
	}
}

func (b *mcpBackend) GetNamingCatalog(ctx context.Context, repo string) (generated.NamingCatalogResponse, error) {
	var params generated.GetNamingCatalogParams
	if r := strings.TrimSpace(repo); r != "" {
		params.Repo = &r
	}
	resp, err := b.srv.GetNamingCatalog(ctx, generated.GetNamingCatalogRequestObject{Params: params})
	if err != nil {
		return generated.NamingCatalogResponse{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.GetNamingCatalog200JSONResponse:
		return generated.NamingCatalogResponse(r), nil
	case generated.GetNamingCatalog400JSONResponse:
		return generated.NamingCatalogResponse{}, fmt.Errorf("400 bad request (%s): %s", r.Code, r.Message)
	default:
		return generated.NamingCatalogResponse{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) PreviewNaming(ctx context.Context, req generated.NamingPreviewRequest) (generated.NamingPreviewResponse, error) {
	body := req
	resp, err := b.srv.PreviewNaming(ctx, generated.PreviewNamingRequestObject{Body: &body})
	if err != nil {
		return generated.NamingPreviewResponse{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.PreviewNaming200JSONResponse:
		return generated.NamingPreviewResponse(r), nil
	case generated.PreviewNaming400JSONResponse:
		return generated.NamingPreviewResponse{}, fmt.Errorf("400 bad request (%s): %s", r.Code, r.Message)
	default:
		return generated.NamingPreviewResponse{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) UpdateNaming(ctx context.Context, req generated.UpdateNamingRequest) (generated.UpdateNamingResponse, error) {
	body := req
	resp, err := b.srv.UpdateNaming(ctx, generated.UpdateNamingRequestObject{Body: &body})
	if err != nil {
		return generated.UpdateNamingResponse{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.UpdateNaming200JSONResponse:
		return generated.UpdateNamingResponse(r), nil
	case generated.UpdateNaming400JSONResponse:
		raw, _ := json.Marshal(generated.NamingValidationErrorResponse(r))
		return generated.UpdateNamingResponse{}, fmt.Errorf("400 bad request (%s): %s", r.Code, string(raw))
	case generated.UpdateNaming409JSONResponse:
		return generated.UpdateNamingResponse{}, fmt.Errorf("409 conflict (%s): %s", r.Code, r.Message)
	default:
		return generated.UpdateNamingResponse{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func applyNamingTemplatesPatch(dst **generated.NamingTemplates, patch *generated.NamingTemplates) {
	if patch == nil {
		return
	}
	if *dst == nil {
		*dst = &generated.NamingTemplates{}
	}
	if patch.CandidatePrTitle != nil {
		v := *patch.CandidatePrTitle
		(*dst).CandidatePrTitle = &v
	}
	if patch.MergeCommitTitle != nil {
		v := *patch.MergeCommitTitle
		(*dst).MergeCommitTitle = &v
	}
	if patch.MergeCommitBody != nil {
		v := *patch.MergeCommitBody
		(*dst).MergeCommitBody = &v
	}
	if patch.SquashCommitTitle != nil {
		v := *patch.SquashCommitTitle
		(*dst).SquashCommitTitle = &v
	}
	if patch.SquashCommitBody != nil {
		v := *patch.SquashCommitBody
		(*dst).SquashCommitBody = &v
	}
}
