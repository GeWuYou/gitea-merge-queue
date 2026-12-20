package handler

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/diagnostics"
	"github.com/GeWuYou/mergerail/internal/domain"
)

func (s *Server) resolveNamingSampleContext(
	ctx context.Context,
	repoPtr, candidateRefPtr *string,
	kind domain.CandidateKind,
) (domain.NamingRenderContext, generated.NamingPreviewResponseSampleSource) {
	fallback := domain.DefaultNamingSampleContext(kind)
	if s.store == nil {
		return fallback, generated.BuiltinSample
	}
	_, _, fullName, invalidMsg := parseOptionalRepoParam(repoPtr)
	if invalidMsg != "" || fullName == "" {
		return fallback, generated.BuiltinSample
	}

	targetID := parseCandidateRefTargetID(candidateRefPtr)
	chosen := s.findSampleCandidateBatch(ctx, fullName, targetID)
	if chosen == nil {
		return fallback, generated.BuiltinSample
	}

	resolvedKind := resolveBatchCandidateKind(chosen)
	firstPR := 0
	if len(chosen.MemberPRs) > 0 {
		firstPR = chosen.MemberPRs[0]
	}
	title, headBranch := s.resolveFirstPRSampleDetails(ctx, fullName, firstPR, fallback.Title, fallback.HeadBranch)
	return domain.NamingRenderContext{
		CandidateID: chosen.ID,
		Kind:        resolvedKind,
		BaseBranch:  chosen.BaseBranch,
		MemberPRs:   append([]int(nil), chosen.MemberPRs...),
		FirstTitle:  title,
		PRNumber:    firstPR,
		Title:       title,
		HeadBranch:  headBranch,
	}, generated.LiveCandidate
}

func parseCandidateRefTargetID(candidateRefPtr *string) string {
	if candidateRefPtr == nil || strings.TrimSpace(*candidateRefPtr) == "" {
		return ""
	}
	if space, id, err := domain.ParseRef(*candidateRefPtr); err == nil && space == domain.RefSpaceCandidate {
		return id
	}
	return ""
}

func (s *Server) findSampleCandidateBatch(ctx context.Context, fullName, targetID string) *domain.QueueBatch {
	if active, err := s.store.ListActiveBatchesByRepo(ctx, fullName); err == nil {
		for i := range active {
			if targetID == "" || active[i].ID == targetID {
				return &active[i]
			}
		}
	}
	since := time.Now().Add(-7 * 24 * time.Hour)
	recent, err := s.store.ListBatchesSince(ctx, &since, fullName)
	if err != nil {
		return nil
	}
	for i := len(recent) - 1; i >= 0; i-- {
		if targetID == "" || recent[i].ID == targetID {
			return &recent[i]
		}
	}
	return nil
}

func resolveBatchCandidateKind(chosen *domain.QueueBatch) domain.CandidateKind {
	if chosen.TrainPosition > 0 {
		return domain.CandidateKindTrain
	}
	if len(chosen.MemberPRs) <= 1 {
		return domain.CandidateKindSingle
	}
	return domain.CandidateKindBatch
}

func (s *Server) resolveFirstPRSampleDetails(ctx context.Context, fullName string, firstPR int, fallbackTitle, fallbackHead string) (string, string) {
	if firstPR <= 0 {
		return fallbackTitle, fallbackHead
	}
	items, err := s.store.ListOpenQueueItemsByRepo(ctx, fullName)
	if err != nil {
		return fallbackTitle, fallbackHead
	}
	title, headBranch := fallbackTitle, fallbackHead
	for _, it := range items {
		if it.PRNumber != firstPR {
			continue
		}
		if strings.TrimSpace(it.Title) != "" {
			title = it.Title
		}
		if strings.TrimSpace(it.HeadBranch) != "" {
			headBranch = it.HeadBranch
		}
		break
	}
	return title, headBranch
}

func buildNamingCatalogResponse(resolved domain.ResolvedNaming, fullName string) generated.NamingCatalogResponse {
	effective := make([]generated.ResolvedNamingSlot, 0, len(resolved.Slots))
	for _, slot := range resolved.Slots {
		effective = append(effective, generated.ResolvedNamingSlot{
			Slot:            generated.NamingSlot(slot.Slot),
			Template:        slot.Template,
			DefaultTemplate: slot.DefaultTemplate,
			Source:          generated.NamingSource(slot.Source),
			RawGlobal:       slot.RawGlobal,
			RawToml:         slot.RawTOML,
			RawOverride:     slot.RawOverride,
		})
	}
	refDTOs, kindDTOs, frozenDTOs := buildNamingRegistryDTOs()
	scope := generated.NamingCatalogResponseScopeGlobal
	var repoPtr *string
	if fullName != "" {
		scope = generated.NamingCatalogResponseScopeRepo
		repoPtr = &fullName
	}
	return generated.NamingCatalogResponse{
		Scope:             scope,
		Repo:              repoPtr,
		Effective:         effective,
		Slots:             buildNamingSlotSpecDTOs(),
		Variables:         buildNamingVariableDTOs(),
		Presets:           buildNamingPresetDTOs(),
		Refs:              refDTOs,
		CandidateKinds:    kindDTOs,
		FrozenIdentifiers: frozenDTOs,
	}
}

func buildNamingSlotSpecDTOs() []generated.NamingSlotSpec {
	specs := domain.NamingSlotSpecs()
	slotDTOs := make([]generated.NamingSlotSpec, 0, len(specs))
	for _, spec := range specs {
		slotDTOs = append(slotDTOs, generated.NamingSlotSpec{
			Slot:              generated.NamingSlot(spec.Slot),
			Label:             spec.Label,
			Description:       spec.Description,
			DefaultTemplate:   spec.DefaultTemplate,
			RequiredVariables: spec.RequiredVariables,
			AllowedVariables:  spec.AllowedVariables,
			MaxLength:         spec.MaxLength,
			AllowEmpty:        spec.AllowEmpty,
			AllowNewlines:     spec.AllowNewlines,
			AppliesTo:         spec.AppliesTo,
		})
	}
	return slotDTOs
}

func buildNamingVariableDTOs() []generated.NamingVariableSpec {
	vars := domain.NamingVariables()
	varDTOs := make([]generated.NamingVariableSpec, 0, len(vars))
	for _, v := range vars {
		allowed := make([]generated.NamingSlot, 0, len(v.AllowedSlots))
		for _, s := range v.AllowedSlots {
			allowed = append(allowed, generated.NamingSlot(s))
		}
		varDTOs = append(varDTOs, generated.NamingVariableSpec{
			Key:          v.Key,
			Name:         v.Name,
			Example:      v.Example,
			Description:  v.Description,
			AllowedSlots: allowed,
			Sanitized:    v.Sanitized,
		})
	}
	return varDTOs
}

func buildNamingPresetDTOs() []generated.NamingPreset {
	sample := domain.DefaultNamingSampleContext(domain.CandidateKindBatch)
	presets := domain.NamingPresets()
	presetDTOs := make([]generated.NamingPreset, 0, len(presets))
	for _, p := range presets {
		examples := make(map[string]string, len(domain.AllNamingSlots()))
		for _, slot := range domain.AllNamingSlots() {
			tpl := domain.DefaultNamingTemplate(slot)
			if v := p.Templates.Get(slot); v != nil {
				tpl = *v
			}
			rendered, _ := domain.RenderNamingTemplate(slot, tpl, sample)
			examples[string(slot)] = rendered
		}
		presetDTOs = append(presetDTOs, generated.NamingPreset{
			ID:          p.ID,
			Name:        p.Name,
			Description: p.Description,
			Templates:   toNamingTemplatesValueDTO(p.Templates),
			Examples:    examples,
		})
	}
	return presetDTOs
}

func buildNamingRegistryDTOs() (
	[]generated.RefRegistryEntry,
	[]generated.CandidateKindEntry,
	[]generated.FrozenIdentifierEntry,
) {
	refs := domain.RefRegistry()
	refDTOs := make([]generated.RefRegistryEntry, 0, len(refs))
	for _, r := range refs {
		refDTOs = append(refDTOs, generated.RefRegistryEntry{
			Prefix:      string(r.Prefix),
			Entity:      r.Entity,
			Status:      generated.RegistryStatus(r.Status),
			IDSource:    r.IDSource,
			Description: r.Description,
			Example:     r.Example,
		})
	}
	kinds := domain.CandidateKindRegistry()
	kindDTOs := make([]generated.CandidateKindEntry, 0, len(kinds))
	for _, k := range kinds {
		kindDTOs = append(kindDTOs, generated.CandidateKindEntry{
			Kind:        string(k.Kind),
			Status:      generated.RegistryStatus(k.Status),
			Description: k.Description,
		})
	}
	frozen := domain.FrozenIdentifiers()
	frozenDTOs := make([]generated.FrozenIdentifierEntry, 0, len(frozen))
	for _, f := range frozen {
		frozenDTOs = append(frozenDTOs, generated.FrozenIdentifierEntry{
			Identifier:  f.Identifier,
			Kind:        f.Kind,
			Description: f.Description,
		})
	}
	return refDTOs, kindDTOs, frozenDTOs
}

func applyNamingMutation(base domain.NamingTemplates, patch *generated.NamingTemplates, resetSlots *[]generated.NamingSlot) domain.NamingTemplates {
	out := base.Clone()
	if patch != nil {
		out = out.Overlay(fromNamingTemplatesDTO(patch))
	}
	if resetSlots != nil {
		for _, slot := range *resetSlots {
			out.Set(domain.NamingSlot(slot), nil)
		}
	}
	return out
}

func computeGlobalNamingChanges(before, after domain.NamingTemplates, sample domain.NamingRenderContext) []generated.NamingSlotChange {
	changes := make([]generated.NamingSlotChange, 0)
	for _, slot := range domain.AllNamingSlots() {
		b := before.Get(slot)
		a := after.Get(slot)
		if ptrStringEqual(b, a) {
			continue
		}
		eff := domain.DefaultNamingTemplate(slot)
		src := generated.NamingSourceDefault
		if a != nil {
			eff = *a
			src = generated.NamingSourceGlobal
		}
		preview, _ := domain.RenderNamingTemplate(slot, eff, sample)
		changes = append(changes, generated.NamingSlotChange{
			Slot:           generated.NamingSlot(slot),
			Before:         copyStrPtr(b),
			After:          copyStrPtr(a),
			EffectiveAfter: eff,
			SourceAfter:    src,
			Preview:        preview,
		})
	}
	return changes
}

func computeRepoNamingChanges(before, after domain.NamingTemplates, resolved domain.ResolvedNaming, sample domain.NamingRenderContext) []generated.NamingSlotChange {
	bySlot := make(map[domain.NamingSlot]domain.ResolvedNamingSlot, len(resolved.Slots))
	for _, r := range resolved.Slots {
		bySlot[r.Slot] = r
	}
	changes := make([]generated.NamingSlotChange, 0)
	for _, slot := range domain.AllNamingSlots() {
		b := before.Get(slot)
		a := after.Get(slot)
		if ptrStringEqual(b, a) {
			continue
		}
		eff := domain.DefaultNamingTemplate(slot)
		src := generated.NamingSourceDefault
		if r, ok := bySlot[slot]; ok {
			if r.RawGlobal != nil {
				eff = *r.RawGlobal
				src = generated.NamingSourceGlobal
			}
			if r.RawTOML != nil {
				eff = *r.RawTOML
				src = generated.NamingSourceToml
			}
		}
		if a != nil {
			eff = *a
			src = generated.NamingSourceOverride
		}
		preview, _ := domain.RenderNamingTemplate(slot, eff, sample)
		changes = append(changes, generated.NamingSlotChange{
			Slot:           generated.NamingSlot(slot),
			Before:         copyStrPtr(b),
			After:          copyStrPtr(a),
			EffectiveAfter: eff,
			SourceAfter:    src,
			Preview:        preview,
		})
	}
	return changes
}

func namingValidation400(ctx context.Context, err error) generated.UpdateNaming400JSONResponse {
	var valErrs domain.NamingValidationErrors
	var errDTOs []generated.NamingValidationError
	if errors.As(err, &valErrs) {
		errDTOs = toNamingValidationErrorsDTO(valErrs)
	} else {
		errDTOs = []generated.NamingValidationError{}
	}
	return generated.UpdateNaming400JSONResponse{
		Code:      "invalid_naming",
		Message:   err.Error(),
		RequestID: strPtrOrNil(diagnostics.RequestID(ctx)),
		Errors:    errDTOs,
	}
}

func toNamingValidationErrorsDTO(errs []domain.NamingError) []generated.NamingValidationError {
	out := make([]generated.NamingValidationError, 0, len(errs))
	for _, e := range errs {
		var allowed *[]string
		if len(e.AllowedVariables) > 0 {
			cp := append([]string(nil), e.AllowedVariables...)
			allowed = &cp
		}
		out = append(out, generated.NamingValidationError{
			Code:             e.Code,
			Slot:             e.Slot,
			Variable:         strPtrOrNil(e.Variable),
			Offset:           e.Offset,
			Message:          e.Message,
			Hint:             strPtrOrNil(e.Hint),
			AllowedVariables: allowed,
		})
	}
	return out
}

func toNamingSampleContextDTO(c domain.NamingRenderContext) generated.NamingSampleContext {
	members := append([]int(nil), c.MemberPRs...)
	if members == nil {
		members = []int{}
	}
	return generated.NamingSampleContext{
		Ref:        c.ResolvedRef(),
		Kind:       string(c.Kind),
		BaseBranch: c.BaseBranch,
		MemberPrs:  members,
		PrNumber:   c.PRNumber,
		Title:      c.Title,
		HeadBranch: c.HeadBranch,
	}
}

func toNamingTemplatesDTO(t domain.NamingTemplates) *generated.NamingTemplates {
	if t.IsZero() {
		return nil
	}
	v := toNamingTemplatesValueDTO(t)
	return &v
}

func toNamingTemplatesValueDTO(t domain.NamingTemplates) generated.NamingTemplates {
	return generated.NamingTemplates{
		CandidatePrTitle:  copyStrPtr(t.CandidatePRTitle),
		MergeCommitTitle:  copyStrPtr(t.MergeCommitTitle),
		MergeCommitBody:   copyStrPtr(t.MergeCommitBody),
		SquashCommitTitle: copyStrPtr(t.SquashCommitTitle),
		SquashCommitBody:  copyStrPtr(t.SquashCommitBody),
	}
}

func fromNamingTemplatesDTO(dto *generated.NamingTemplates) domain.NamingTemplates {
	if dto == nil {
		return domain.NamingTemplates{}
	}
	return domain.NamingTemplates{
		CandidatePRTitle:  copyStrPtr(dto.CandidatePrTitle),
		MergeCommitTitle:  copyStrPtr(dto.MergeCommitTitle),
		MergeCommitBody:   copyStrPtr(dto.MergeCommitBody),
		SquashCommitTitle: copyStrPtr(dto.SquashCommitTitle),
		SquashCommitBody:  copyStrPtr(dto.SquashCommitBody),
	}
}

func parseOptionalRepoParam(raw *string) (owner, repo, fullName, invalidMsg string) {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return "", "", "", ""
	}
	trimmed := strings.TrimSpace(*raw)
	parts := strings.Split(trimmed, "/")
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return "", "", "", fmt.Sprintf("invalid repo %q: expected owner/repo", trimmed)
	}
	owner = strings.TrimSpace(parts[0])
	repo = strings.TrimSpace(parts[1])
	return owner, repo, owner + "/" + repo, ""
}

func ptrStringEqual(a, b *string) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func copyStrPtr(s *string) *string {
	if s == nil {
		return nil
	}
	cp := *s
	return &cp
}
