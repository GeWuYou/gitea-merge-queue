package railclient

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
)

// GetNamingCatalog fetches effective naming templates, provenance, allowlisted variables, presets, and ref registry.
func (c *Client) GetNamingCatalog(ctx context.Context, repo string) (generated.NamingCatalogResponse, error) {
	var out generated.NamingCatalogResponse
	p := "/api/v1/naming/catalog"
	if r := strings.TrimSpace(repo); r != "" {
		p += "?repo=" + url.QueryEscape(r)
	}
	err := c.doJSON(ctx, http.MethodGet, p, nil, &out)
	return out, err
}

// PreviewNaming validates and previews a naming template without mutating policy state.
func (c *Client) PreviewNaming(ctx context.Context, req generated.NamingPreviewRequest) (generated.NamingPreviewResponse, error) {
	var out generated.NamingPreviewResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/naming/preview", req, &out)
	return out, err
}

// UpdateNaming validates, dry-runs, or persists global or per-repository naming templates.
func (c *Client) UpdateNaming(ctx context.Context, req generated.UpdateNamingRequest) (generated.UpdateNamingResponse, error) {
	var out generated.UpdateNamingResponse
	err := c.doJSON(ctx, http.MethodPatch, "/api/v1/naming", req, &out)
	return out, err
}

func mergeNamingTemplatesDTO(dst **generated.NamingTemplates, patch *generated.NamingTemplates) {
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
