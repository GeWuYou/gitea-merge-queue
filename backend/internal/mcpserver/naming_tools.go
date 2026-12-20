package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
)

func namingToolDefinitions() []toolDefinition {
	slotEnum := []string{
		"candidate_pr_title",
		"merge_commit_title",
		"merge_commit_body",
		"squash_commit_title",
		"squash_commit_body",
	}
	templatesSchema := map[string]any{
		"type":        "object",
		"description": "Template slot overrides. Pass a string to set, or null to reset that slot back to inherit from the lower layer.",
		"properties": map[string]any{
			"candidate_pr_title":  map[string]any{"type": []string{"string", "null"}},
			"merge_commit_title":  map[string]any{"type": []string{"string", "null"}},
			"merge_commit_body":   map[string]any{"type": []string{"string", "null"}, "description": "Use empty string \"\" to omit MergeRail Git trailers."},
			"squash_commit_title": map[string]any{"type": []string{"string", "null"}},
			"squash_commit_body":  map[string]any{"type": []string{"string", "null"}, "description": "Use empty string \"\" to omit MergeRail Git trailers."},
		},
	}
	return []toolDefinition{
		{
			Name:        "mq_get_naming",
			Description: "Inspect effective MergeRail naming templates and their source layer (default/global/toml/override), the full allowlisted variable catalog, built-in presets, internal reference prefix registry (B-, A-, reserved Q-/E-/R-/P-/S-), candidate kinds, and frozen wire identifiers. Call this before editing templates.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"repo": map[string]any{"type": "string", "description": "Optional repository full name (owner/repo) to inspect 4-layer effective templates"},
				},
			},
		},
		{
			Name:        "mq_preview_naming",
			Description: "Validate and preview a naming template against a live recent candidate (when repo is supplied) or built-in sample context without mutating any policy. Returns rendered text or machine-readable validation errors with hints.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"slot", "template"},
				"properties": map[string]any{
					"slot":           map[string]any{"type": "string", "enum": slotEnum},
					"template":       map[string]any{"type": "string"},
					"repo":           map[string]any{"type": "string", "description": "Optional owner/repo to sample a real recent candidate"},
					"candidate_ref":  map[string]any{"type": "string", "description": "Optional candidate reference (e.g. B-11)"},
					"candidate_kind": map[string]any{"type": "string", "enum": []string{"batch", "train", "single"}},
				},
			},
		},
		{
			Name:        "mq_set_naming",
			Description: "Validate, dry-run diff, or update global or per-repository MergeRail naming templates with automatic CAS handling and security audit logging. Set any slot to null (or list it in reset_slots) to inherit from the lower layer; set commit body slots to \"\" to disable trailers.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"scope"},
				"properties": map[string]any{
					"scope":       map[string]any{"type": "string", "enum": []string{"global", "repo"}},
					"repo":        map[string]any{"type": "string", "description": "Repository full name (owner/repo), required when scope=repo"},
					"templates":   templatesSchema,
					"reset_slots": map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": slotEnum}},
					"dry_run":     map[string]any{"type": "boolean", "description": "Validate and compute diff/previews without saving"},
				},
			},
		},
	}
}

func (s *Server) callGetNaming(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		Repo string `json:"repo"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	return s.client.GetNamingCatalog(ctx, a.Repo)
}

func (s *Server) callPreviewNaming(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		Slot          string  `json:"slot"`
		Template      string  `json:"template"`
		Repo          *string `json:"repo"`
		CandidateRef  *string `json:"candidate_ref"`
		CandidateKind *string `json:"candidate_kind"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	req := generated.NamingPreviewRequest{
		Slot:         generated.NamingSlot(a.Slot),
		Template:     a.Template,
		Repo:         a.Repo,
		CandidateRef: a.CandidateRef,
	}
	if a.CandidateKind != nil && strings.TrimSpace(*a.CandidateKind) != "" {
		k := generated.CandidateKind(strings.TrimSpace(*a.CandidateKind))
		req.CandidateKind = &k
	}
	return s.client.PreviewNaming(ctx, req)
}

func (s *Server) callSetNaming(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		Scope      string                     `json:"scope"`
		Repo       *string                    `json:"repo"`
		Templates  map[string]json.RawMessage `json:"templates"`
		ResetSlots []string                   `json:"reset_slots"`
		DryRun     *bool                      `json:"dry_run"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	req := generated.UpdateNamingRequest{
		Scope:  generated.UpdateNamingRequestScope(strings.TrimSpace(a.Scope)),
		Repo:   a.Repo,
		DryRun: a.DryRun,
	}
	resets := collectUniqueNamingSlots(a.ResetSlots)
	tpls, resets, err := parseNamingTemplatesMap(a.Templates, resets)
	if err != nil {
		return nil, err
	}
	req.Templates = tpls
	if len(resets) > 0 {
		req.ResetSlots = &resets
	}
	return s.client.UpdateNaming(ctx, req)
}

func collectUniqueNamingSlots(rawSlots []string) []generated.NamingSlot {
	var resets []generated.NamingSlot
	for _, r := range rawSlots {
		slot := generated.NamingSlot(strings.TrimSpace(r))
		if slot != "" && !slices.Contains(resets, slot) {
			resets = append(resets, slot)
		}
	}
	return resets
}

func parseNamingTemplatesMap(
	rawTemplates map[string]json.RawMessage,
	resets []generated.NamingSlot,
) (*generated.NamingTemplates, []generated.NamingSlot, error) {
	if len(rawTemplates) == 0 {
		return nil, resets, nil
	}
	tpls := &generated.NamingTemplates{}
	hasValue := false
	for key, raw := range rawTemplates {
		trimmed := bytes.TrimSpace(raw)
		slot := generated.NamingSlot(strings.TrimSpace(key))
		if bytes.Equal(trimmed, []byte("null")) {
			if !slices.Contains(resets, slot) {
				resets = append(resets, slot)
			}
			continue
		}
		var val string
		if err := json.Unmarshal(trimmed, &val); err != nil {
			return nil, nil, fmt.Errorf("templates.%s: expected string or null: %w", key, err)
		}
		if err := assignNamingTemplateSlot(tpls, slot, key, val); err != nil {
			return nil, nil, err
		}
		hasValue = true
	}
	if !hasValue {
		return nil, resets, nil
	}
	return tpls, resets, nil
}

func assignNamingTemplateSlot(tpls *generated.NamingTemplates, slot generated.NamingSlot, rawKey, val string) error {
	v := val
	switch slot {
	case generated.CandidatePrTitle:
		tpls.CandidatePrTitle = &v
	case generated.MergeCommitTitle:
		tpls.MergeCommitTitle = &v
	case generated.MergeCommitBody:
		tpls.MergeCommitBody = &v
	case generated.SquashCommitTitle:
		tpls.SquashCommitTitle = &v
	case generated.SquashCommitBody:
		tpls.SquashCommitBody = &v
	default:
		return fmt.Errorf("unknown naming slot %q", rawKey)
	}
	return nil
}
