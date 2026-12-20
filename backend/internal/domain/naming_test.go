package domain

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateNamingSlotAllErrorCodes(t *testing.T) {
	cases := []struct {
		name     string
		slot     NamingSlot
		tpl      string
		wantCode string
		wantHint string
	}{
		{
			name:     "empty title rejected",
			slot:     SlotCandidatePRTitle,
			tpl:      "   ",
			wantCode: "naming.empty",
		},
		{
			name:     "newline in title rejected",
			slot:     SlotCandidatePRTitle,
			tpl:      "[MergeRail] {members}\nline2",
			wantCode: "naming.newline_in_title",
		},
		{
			name:     "malformed unclosed brace",
			slot:     SlotCandidatePRTitle,
			tpl:      "[MergeRail] {members} {ref",
			wantCode: "naming.malformed_placeholder",
		},
		{
			name:     "malformed stray closing brace",
			slot:     SlotCandidatePRTitle,
			tpl:      "[MergeRail] {members} }",
			wantCode: "naming.malformed_placeholder",
		},
		{
			name:     "unknown variable with alias hint",
			slot:     SlotCandidatePRTitle,
			tpl:      "[MergeRail] {batch_id} {members}",
			wantCode: "naming.unknown_variable",
			wantHint: "{ref}",
		},
		{
			name:     "variable not allowed in slot",
			slot:     SlotMergeCommitTitle,
			tpl:      "Merge {members} {pr}",
			wantCode: "naming.variable_not_allowed_in_slot",
		},
		{
			name:     "hash before internal ref forbidden",
			slot:     SlotCandidatePRTitle,
			tpl:      "[MergeRail] #{ref} ({members})",
			wantCode: "naming.hash_before_internal_ref",
		},
		{
			name:     "hash before count forbidden",
			slot:     SlotCandidatePRTitle,
			tpl:      "[MergeRail] #{count} ({members})",
			wantCode: "naming.hash_before_internal_ref",
		},
		{
			name:     "missing required members in PR title",
			slot:     SlotCandidatePRTitle,
			tpl:      "[MergeRail] {kind} {ref} -> {base}",
			wantCode: "naming.missing_required_variable",
		},
		{
			name:     "missing required pr in commit title",
			slot:     SlotMergeCommitTitle,
			tpl:      "Merge {title} into {base}",
			wantCode: "naming.missing_required_variable",
		},
		{
			name:     "template too long",
			slot:     SlotCandidatePRTitle,
			tpl:      strings.Repeat("a", 205) + " {members}",
			wantCode: "naming.too_long",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertNamingSlotError(t, tc.slot, tc.tpl, tc.wantCode, tc.wantHint)
		})
	}

	// Empty commit body is explicitly allowed (disables trailers).
	if errs := ValidateNamingSlot(SlotMergeCommitBody, ""); len(errs) != 0 {
		t.Fatalf("empty merge_commit_body must be valid, got %+v", errs)
	}
	if errs := ValidateNamingSlot(SlotSquashCommitBody, ""); len(errs) != 0 {
		t.Fatalf("empty squash_commit_body must be valid, got %+v", errs)
	}

	// ValidateNamingTemplates wraps ErrInvalidPolicy.
	bad := "no members here"
	err := ValidateNamingTemplates(NamingTemplates{CandidatePRTitle: &bad})
	if !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("expected error wrapping ErrInvalidPolicy, got %v", err)
	}
}

func assertNamingSlotError(t *testing.T, slot NamingSlot, tpl, wantCode, wantHint string) {
	t.Helper()
	errs := ValidateNamingSlot(slot, tpl)
	if len(errs) == 0 {
		t.Fatalf("expected validation error %q, got none", wantCode)
	}
	for _, e := range errs {
		if e.Code != wantCode {
			continue
		}
		if wantHint != "" && !strings.Contains(e.Hint, wantHint) {
			t.Errorf("expected hint containing %q, got %q", wantHint, e.Hint)
		}
		return
	}
	t.Errorf("expected code %q in %+v", wantCode, errs)
}

func TestNamingPresetsValidAndSnapshots(t *testing.T) {
	sample := DefaultNamingSampleContext(CandidateKindBatch)
	presets := NamingPresets()
	if len(presets) != 4 {
		t.Fatalf("expected 4 presets, got %d", len(presets))
	}
	wantPRTitle := map[string]string{
		"mergerail_default": "[MergeRail] batch B-11 · #495, #496 → main",
		"conventional":      "chore(merge-queue): verify #495, #496 on main (B-11)",
		"passthrough":       "[MergeRail] feat(game): ship overdrive (#495, #496)",
		"minimal_clean":     "[MergeRail] B-11 (#495, #496) -> main",
	}
	for _, p := range presets {
		if err := ValidateNamingTemplates(p.Templates); err != nil {
			t.Errorf("preset %q failed validation: %v", p.ID, err)
		}
		got, _ := RenderNamingTemplate(SlotCandidatePRTitle, *p.Templates.CandidatePRTitle, sample)
		if got != wantPRTitle[p.ID] {
			t.Errorf("preset %q candidate_pr_title = %q, want %q", p.ID, got, wantPRTitle[p.ID])
		}
	}
}

func TestForgeSanitizersAndMemberFolding(t *testing.T) {
	if got := ForgeInlineLiteral("fix(ui): Closes #12\noverflow"); got != "`fix(ui): Closes #12 overflow`" {
		t.Fatalf("unexpected ForgeInlineLiteral: %q", got)
	}
	if got := ForgeInlineLiteral("fix `code` and #99"); got != "``fix `code` and #99``" {
		t.Fatalf("unexpected nested-backtick ForgeInlineLiteral: %q", got)
	}
	if got := ForgeInlineLiteral("`leading`"); got != "`` `leading` ``" {
		t.Fatalf("unexpected edge-backtick ForgeInlineLiteral: %q", got)
	}

	if got := NeutralizeForgeTitleRefs("fix(ui): Fixes #12 & #34\nnow"); got != "fix(ui): Fixes ＃12 & ＃34 now" {
		t.Fatalf("unexpected NeutralizeForgeTitleRefs: %q", got)
	}

	if got := FormatMemberPRList([]int{1, 2, 3, 4, 5, 6, 7}, 5); got != "#1, #2, #3, #4, #5, … +2" {
		t.Fatalf("unexpected folded members: %q", got)
	}

	// RenderCandidateBody must use B-N, code-span member titles, and never emit #<candidateID>.
	body := RenderCandidateBody(CandidateBodyInput{
		CandidateID: "11",
		Kind:        CandidateKindSingle,
		BaseBranch:  "main",
		BaseSHA:     "1234567890abcdef",
		Members: []CandidateBodyMember{
			{PRNumber: 495, Title: "fix: Closes #12 crash", HeadSHA: "abcdef1234567"},
		},
	})
	if strings.Contains(body, "#11") {
		t.Fatalf("candidate body must never contain internal #11: %s", body)
	}
	if !strings.Contains(body, "**B-11**") || !strings.Contains(body, "- #495 — `fix: Closes #12 crash` (`abcdef1`)") {
		t.Fatalf("unexpected candidate body:\n%s", body)
	}

	// Truncation guard on candidate_pr_title > 200 runes.
	longCtx := NamingRenderContext{
		CandidateID: "11",
		Kind:        CandidateKindBatch,
		BaseBranch:  "release/very-long-branch-name",
		MemberPRs:   []int{101, 102, 103, 104, 105, 106, 107},
		FirstTitle:  strings.Repeat("x", 180),
	}
	rendered, _ := RenderNamingTemplate(SlotCandidatePRTitle, "[MergeRail] {first_title} ({members}) -> {base} {ref}", longCtx)
	if len([]rune(rendered)) > 200 {
		t.Fatalf("expected <= 200 runes, got %d: %q", len([]rune(rendered)), rendered)
	}
}

func TestNamingTemplatesOverlayEmptyBodyVsInherit(t *testing.T) {
	globalBody := "{trailers}"
	empty := ""
	base := NamingTemplates{MergeCommitBody: &globalBody}
	// nil in overlay inherits global.
	inherited := base.Overlay(NamingTemplates{})
	if inherited.MergeCommitBody == nil || *inherited.MergeCommitBody != "{trailers}" {
		t.Fatalf("expected nil overlay slot to inherit, got %+v", inherited.MergeCommitBody)
	}
	// explicit "" in overlay overrides global to disable trailers.
	disabled := base.Overlay(NamingTemplates{MergeCommitBody: &empty})
	if disabled.MergeCommitBody == nil || *disabled.MergeCommitBody != "" {
		t.Fatalf("expected empty overlay slot to override global, got %+v", disabled.MergeCommitBody)
	}
}
