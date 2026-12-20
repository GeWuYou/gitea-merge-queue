package domain

import (
	"fmt"
	"strings"
)

// NamingSlot identifies a configurable MergeRail text template slot.
type NamingSlot string

// Supported configurable MergeRail text template slots.
const (
	SlotCandidatePRTitle  NamingSlot = "candidate_pr_title"
	SlotMergeCommitTitle  NamingSlot = "merge_commit_title"
	SlotMergeCommitBody   NamingSlot = "merge_commit_body"
	SlotSquashCommitTitle NamingSlot = "squash_commit_title"
	SlotSquashCommitBody  NamingSlot = "squash_commit_body"
)

// NamingSource identifies which configuration layer provided a resolved template.
type NamingSource string

// Configuration layers that can supply a resolved naming template.
const (
	NamingSourceDefault  NamingSource = "default"
	NamingSourceGlobal   NamingSource = "global"
	NamingSourceTOML     NamingSource = "toml"
	NamingSourceOverride NamingSource = "override"
)

// NamingTemplates holds optional template overrides for each naming slot.
// Pointer fields distinguish unset/inherit (nil) from explicit empty string (e.g. "" to disable trailers).
type NamingTemplates struct {
	CandidatePRTitle  *string `json:"candidate_pr_title,omitempty" yaml:"candidate_pr_title,omitempty" toml:"candidate_pr_title"`
	MergeCommitTitle  *string `json:"merge_commit_title,omitempty" yaml:"merge_commit_title,omitempty" toml:"merge_commit_title"`
	MergeCommitBody   *string `json:"merge_commit_body,omitempty" yaml:"merge_commit_body,omitempty" toml:"merge_commit_body"`
	SquashCommitTitle *string `json:"squash_commit_title,omitempty" yaml:"squash_commit_title,omitempty" toml:"squash_commit_title"`
	SquashCommitBody  *string `json:"squash_commit_body,omitempty" yaml:"squash_commit_body,omitempty" toml:"squash_commit_body"`
}

// NamingSlotSpec describes rules and metadata for a single naming slot.
type NamingSlotSpec struct {
	Slot              NamingSlot `json:"slot"`
	Label             string     `json:"label"`
	Description       string     `json:"description"`
	DefaultTemplate   string     `json:"default_template"`
	RequiredVariables []string   `json:"required_variables"`
	AllowedVariables  []string   `json:"allowed_variables"`
	MaxLength         int        `json:"max_length"`
	AllowEmpty        bool       `json:"allow_empty"`
	AllowNewlines     bool       `json:"allow_newlines"`
	AppliesTo         string     `json:"applies_to"`
}

// NamingVariableSpec describes an allowlisted placeholder variable.
type NamingVariableSpec struct {
	Key          string       `json:"key"`
	Name         string       `json:"name"`
	Example      string       `json:"example"`
	Description  string       `json:"description"`
	AllowedSlots []NamingSlot `json:"allowed_slots"`
	Sanitized    bool         `json:"sanitized"`
}

// NamingPreset describes a curated bundle of naming templates.
type NamingPreset struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Templates   NamingTemplates `json:"templates"`
}

// ResolvedNamingSlot captures the effective value and provenance of one slot.
type ResolvedNamingSlot struct {
	Slot            NamingSlot   `json:"slot"`
	Template        string       `json:"template"`
	DefaultTemplate string       `json:"default_template"`
	Source          NamingSource `json:"source"`
	RawGlobal       *string      `json:"raw_global,omitempty"`
	RawTOML         *string      `json:"raw_toml,omitempty"`
	RawOverride     *string      `json:"raw_override,omitempty"`
}

// ResolvedNaming captures all resolved slots for a global or repository scope.
type ResolvedNaming struct {
	Scope string               `json:"scope"`
	Repo  string               `json:"repo,omitempty"`
	Slots []ResolvedNamingSlot `json:"slots"`
}

// NamingError is a machine-readable validation failure for a naming template.
type NamingError struct {
	Code             string   `json:"code"`
	Slot             string   `json:"slot"`
	Variable         string   `json:"variable,omitempty"`
	Offset           int      `json:"offset"`
	Message          string   `json:"message"`
	Hint             string   `json:"hint,omitempty"`
	AllowedVariables []string `json:"allowed_variables,omitempty"`
}

// NamingValidationErrors aggregates one or more NamingError values and wraps ErrInvalidPolicy.
type NamingValidationErrors []NamingError

func (e NamingValidationErrors) Error() string {
	if len(e) == 0 {
		return ErrInvalidPolicy.Error()
	}
	parts := make([]string, 0, len(e))
	for _, item := range e {
		if item.Hint != "" {
			parts = append(parts, fmt.Sprintf("%s (%s): %s (%s)", item.Slot, item.Code, item.Message, item.Hint))
		} else {
			parts = append(parts, fmt.Sprintf("%s (%s): %s", item.Slot, item.Code, item.Message))
		}
	}
	return fmt.Sprintf("%s: %s", ErrInvalidPolicy.Error(), strings.Join(parts, "; "))
}

// Unwrap lets errors.Is(err, ErrInvalidPolicy) match structured naming validation errors.
func (e NamingValidationErrors) Unwrap() error {
	return ErrInvalidPolicy
}

// Built-in default template strings for each naming slot.
const (
	DefaultCandidatePRTitleTemplate  = "[MergeRail] {kind} {ref} · {members} → {base}"
	DefaultMergeCommitTitleTemplate  = "Merge pull request '{title}' ({pr}) from {head} into {base}"
	DefaultMergeCommitBodyTemplate   = "{trailers}"
	DefaultSquashCommitTitleTemplate = "{title} ({pr})"
	DefaultSquashCommitBodyTemplate  = "{trailers}"
)

var (
	allNamingSlots = []NamingSlot{
		SlotCandidatePRTitle,
		SlotMergeCommitTitle,
		SlotMergeCommitBody,
		SlotSquashCommitTitle,
		SlotSquashCommitBody,
	}

	namingSlotSpecs = []NamingSlotSpec{
		{
			Slot:              SlotCandidatePRTitle,
			Label:             "Candidate PR Title",
			Description:       "Title of ephemeral verification PRs created by MergeRail for batch, train, or single candidates.",
			DefaultTemplate:   DefaultCandidatePRTitleTemplate,
			RequiredVariables: []string{"members"},
			AllowedVariables:  []string{"ref", "kind", "members", "count", "base", "first_title"},
			MaxLength:         200,
			AllowEmpty:        false,
			AllowNewlines:     false,
			AppliesTo:         "ephemeral candidate PRs (batch / train / single)",
		},
		{
			Slot:              SlotMergeCommitTitle,
			Label:             "Merge Commit Title",
			Description:       "First line (subject) of merge commits created in batch/single/train mode or serial merge/rebase-merge mode.",
			DefaultTemplate:   DefaultMergeCommitTitleTemplate,
			RequiredVariables: []string{"pr"},
			AllowedVariables:  []string{"ref", "kind", "base", "pr", "title", "head"},
			MaxLength:         256,
			AllowEmpty:        false,
			AllowNewlines:     false,
			AppliesTo:         "batch/single/train merge commits & serial merge/rebase-merge",
		},
		{
			Slot:              SlotMergeCommitBody,
			Label:             "Merge Commit Body",
			Description:       "Optional commit body appended after a blank line on merge commits. Set to empty string to omit trailers.",
			DefaultTemplate:   DefaultMergeCommitBodyTemplate,
			RequiredVariables: []string{},
			AllowedVariables:  []string{"ref", "kind", "base", "pr", "title", "head", "trailers"},
			MaxLength:         2000,
			AllowEmpty:        true,
			AllowNewlines:     true,
			AppliesTo:         "batch/single/train merge commits & serial merge/rebase-merge",
		},
		{
			Slot:              SlotSquashCommitTitle,
			Label:             "Squash Commit Title",
			Description:       "First line (subject) of squash commits created in batch squash mode or serial squash mode.",
			DefaultTemplate:   DefaultSquashCommitTitleTemplate,
			RequiredVariables: []string{"pr"},
			AllowedVariables:  []string{"ref", "kind", "base", "pr", "title", "head"},
			MaxLength:         256,
			AllowEmpty:        false,
			AllowNewlines:     false,
			AppliesTo:         "batch squash commits & serial squash merges",
		},
		{
			Slot:              SlotSquashCommitBody,
			Label:             "Squash Commit Body",
			Description:       "Optional commit body appended after a blank line on squash commits. Set to empty string to omit trailers.",
			DefaultTemplate:   DefaultSquashCommitBodyTemplate,
			RequiredVariables: []string{},
			AllowedVariables:  []string{"ref", "kind", "base", "pr", "title", "head", "trailers"},
			MaxLength:         2000,
			AllowEmpty:        true,
			AllowNewlines:     true,
			AppliesTo:         "batch squash commits & serial squash merges",
		},
	}

	namingVariables = []NamingVariableSpec{
		{
			Key:          "ref",
			Name:         "{ref}",
			Example:      "B-11",
			Description:  "Internal MergeRail reference (B-<id> for candidates, A-<id> for serial attempts); never uses #N.",
			AllowedSlots: []NamingSlot{SlotCandidatePRTitle, SlotMergeCommitTitle, SlotMergeCommitBody, SlotSquashCommitTitle, SlotSquashCommitBody},
			Sanitized:    false,
		},
		{
			Key:          "kind",
			Name:         "{kind}",
			Example:      "batch",
			Description:  "Active candidate kind (batch, train, or single).",
			AllowedSlots: []NamingSlot{SlotCandidatePRTitle, SlotMergeCommitTitle, SlotMergeCommitBody, SlotSquashCommitTitle, SlotSquashCommitBody},
			Sanitized:    false,
		},
		{
			Key:          "members",
			Name:         "{members}",
			Example:      "#495, #496",
			Description:  "Real member PR numbers (folds beyond 5 items as '… +N').",
			AllowedSlots: []NamingSlot{SlotCandidatePRTitle},
			Sanitized:    false,
		},
		{
			Key:          "count",
			Name:         "{count}",
			Example:      "2",
			Description:  "Number of included member PRs in the candidate.",
			AllowedSlots: []NamingSlot{SlotCandidatePRTitle},
			Sanitized:    false,
		},
		{
			Key:          "base",
			Name:         "{base}",
			Example:      "main",
			Description:  "Target base branch name.",
			AllowedSlots: []NamingSlot{SlotCandidatePRTitle, SlotMergeCommitTitle, SlotMergeCommitBody, SlotSquashCommitTitle, SlotSquashCommitBody},
			Sanitized:    false,
		},
		{
			Key:          "pr",
			Name:         "{pr}",
			Example:      "#495",
			Description:  "Real member PR number formatted as #N.",
			AllowedSlots: []NamingSlot{SlotMergeCommitTitle, SlotMergeCommitBody, SlotSquashCommitTitle, SlotSquashCommitBody},
			Sanitized:    false,
		},
		{
			Key:          "title",
			Name:         "{title}",
			Example:      "feat(game): ship overdrive",
			Description:  "Original member PR title preserved verbatim in commit messages so author issue keywords remain intact.",
			AllowedSlots: []NamingSlot{SlotMergeCommitTitle, SlotMergeCommitBody, SlotSquashCommitTitle, SlotSquashCommitBody},
			Sanitized:    false,
		},
		{
			Key:          "head",
			Name:         "{head}",
			Example:      "feat/overdrive",
			Description:  "Member PR head branch name.",
			AllowedSlots: []NamingSlot{SlotMergeCommitTitle, SlotMergeCommitBody, SlotSquashCommitTitle, SlotSquashCommitBody},
			Sanitized:    false,
		},
		{
			Key:          "first_title",
			Name:         "{first_title}",
			Example:      "feat(game): ship overdrive",
			Description:  "First member PR title sanitized for PR titles (single line, #N neutralized to ＃N, capped at 72 chars).",
			AllowedSlots: []NamingSlot{SlotCandidatePRTitle},
			Sanitized:    true,
		},
		{
			Key:          "trailers",
			Name:         "{trailers}",
			Example:      "MergeRail-Candidate: B-11",
			Description:  "Standard Git trailer identifying the MergeRail candidate (MergeRail-Candidate: B-N) or serial attempt (MergeRail-Attempt: A-N).",
			AllowedSlots: []NamingSlot{SlotMergeCommitBody, SlotSquashCommitBody},
			Sanitized:    false,
		},
	}

	variableAliasHints = map[string]string{
		"batch":       "ref",
		"batch_id":    "ref",
		"batch_ref":   "ref",
		"candidate":   "ref",
		"id":          "ref",
		"attempt":     "ref",
		"prs":         "members",
		"member_prs":  "members",
		"pr_list":     "members",
		"pr_number":   "pr",
		"pr_num":      "pr",
		"number":      "pr",
		"pr_title":    "title",
		"branch":      "head",
		"head_branch": "head",
		"base_branch": "base",
		"target":      "base",
		"trailer":     "trailers",
		"type":        "kind",
	}
)

func strPtrCopy(s *string) *string {
	if s == nil {
		return nil
	}
	v := *s
	return &v
}

func strPtrVal(s string) *string {
	return &s
}

// AllNamingSlots returns all supported naming slots in canonical order.
func AllNamingSlots() []NamingSlot {
	out := make([]NamingSlot, len(allNamingSlots))
	copy(out, allNamingSlots)
	return out
}

// LookupNamingSlotSpec returns the specification for a slot.
func LookupNamingSlotSpec(slot NamingSlot) (NamingSlotSpec, bool) {
	for _, spec := range namingSlotSpecs {
		if spec.Slot == slot {
			spec.RequiredVariables = append([]string(nil), spec.RequiredVariables...)
			spec.AllowedVariables = append([]string(nil), spec.AllowedVariables...)
			return spec, true
		}
	}
	return NamingSlotSpec{}, false
}

// NamingSlotSpecs returns fresh copies of all slot specifications.
func NamingSlotSpecs() []NamingSlotSpec {
	out := make([]NamingSlotSpec, 0, len(namingSlotSpecs))
	for _, spec := range namingSlotSpecs {
		spec.RequiredVariables = append([]string(nil), spec.RequiredVariables...)
		spec.AllowedVariables = append([]string(nil), spec.AllowedVariables...)
		out = append(out, spec)
	}
	return out
}

// NamingVariables returns fresh copies of all allowlisted variable specs.
func NamingVariables() []NamingVariableSpec {
	out := make([]NamingVariableSpec, 0, len(namingVariables))
	for _, v := range namingVariables {
		v.AllowedSlots = append([]NamingSlot(nil), v.AllowedSlots...)
		out = append(out, v)
	}
	return out
}

// DefaultNamingTemplate returns the built-in default template string for slot.
func DefaultNamingTemplate(slot NamingSlot) string {
	if spec, ok := LookupNamingSlotSpec(slot); ok {
		return spec.DefaultTemplate
	}
	return ""
}

// DefaultNamingTemplates returns all built-in default templates populated as non-nil strings.
func DefaultNamingTemplates() NamingTemplates {
	return NamingTemplates{
		CandidatePRTitle:  strPtrVal(DefaultCandidatePRTitleTemplate),
		MergeCommitTitle:  strPtrVal(DefaultMergeCommitTitleTemplate),
		MergeCommitBody:   strPtrVal(DefaultMergeCommitBodyTemplate),
		SquashCommitTitle: strPtrVal(DefaultSquashCommitTitleTemplate),
		SquashCommitBody:  strPtrVal(DefaultSquashCommitBodyTemplate),
	}
}

// NamingPresets returns all built-in curated naming presets.
func NamingPresets() []NamingPreset {
	return []NamingPreset{
		{
			ID:          "mergerail_default",
			Name:        "MergeRail Default",
			Description: "Clear MergeRail prefix with kind, safe B-N reference, member PRs, Gitea-native merge subjects, and Git trailers.",
			Templates:   DefaultNamingTemplates(),
		},
		{
			ID:          "conventional",
			Name:        "Conventional Commits",
			Description: "Conventional Commit titles for repositories enforcing PR title or commit subject linting.",
			Templates: NamingTemplates{
				CandidatePRTitle:  strPtrVal("chore(merge-queue): verify {members} on {base} ({ref})"),
				MergeCommitTitle:  strPtrVal("chore(merge): {title} ({pr})"),
				MergeCommitBody:   strPtrVal(DefaultMergeCommitBodyTemplate),
				SquashCommitTitle: strPtrVal(DefaultSquashCommitTitleTemplate),
				SquashCommitBody:  strPtrVal(DefaultSquashCommitBodyTemplate),
			},
		},
		{
			ID:          "passthrough",
			Name:        "Single-PR Passthrough",
			Description: "Surfaces the sanitized first member PR title directly in candidate PR titles.",
			Templates: NamingTemplates{
				CandidatePRTitle:  strPtrVal("[MergeRail] {first_title} ({members})"),
				MergeCommitTitle:  strPtrVal(DefaultMergeCommitTitleTemplate),
				MergeCommitBody:   strPtrVal(DefaultMergeCommitBodyTemplate),
				SquashCommitTitle: strPtrVal(DefaultSquashCommitTitleTemplate),
				SquashCommitBody:  strPtrVal(DefaultSquashCommitBodyTemplate),
			},
		},
		{
			ID:          "minimal_clean",
			Name:        "Minimal (No Trailers)",
			Description: "Compact ASCII candidate PR titles and clean commit subjects with no trailers appended.",
			Templates: NamingTemplates{
				CandidatePRTitle:  strPtrVal("[MergeRail] {ref} ({members}) -> {base}"),
				MergeCommitTitle:  strPtrVal(DefaultMergeCommitTitleTemplate),
				MergeCommitBody:   strPtrVal(""),
				SquashCommitTitle: strPtrVal(DefaultSquashCommitTitleTemplate),
				SquashCommitBody:  strPtrVal(""),
			},
		},
	}
}

// Get returns the pointer value for a given slot (nil means unset/inherit).
func (t NamingTemplates) Get(slot NamingSlot) *string {
	switch slot {
	case SlotCandidatePRTitle:
		return t.CandidatePRTitle
	case SlotMergeCommitTitle:
		return t.MergeCommitTitle
	case SlotMergeCommitBody:
		return t.MergeCommitBody
	case SlotSquashCommitTitle:
		return t.SquashCommitTitle
	case SlotSquashCommitBody:
		return t.SquashCommitBody
	default:
		return nil
	}
}

// Set sets a slot to a copy of val (or nil to clear/inherit).
func (t *NamingTemplates) Set(slot NamingSlot, val *string) bool {
	cp := strPtrCopy(val)
	switch slot {
	case SlotCandidatePRTitle:
		t.CandidatePRTitle = cp
	case SlotMergeCommitTitle:
		t.MergeCommitTitle = cp
	case SlotMergeCommitBody:
		t.MergeCommitBody = cp
	case SlotSquashCommitTitle:
		t.SquashCommitTitle = cp
	case SlotSquashCommitBody:
		t.SquashCommitBody = cp
	default:
		return false
	}
	return true
}

// Clone returns a deep copy of NamingTemplates.
func (t NamingTemplates) Clone() NamingTemplates {
	return NamingTemplates{
		CandidatePRTitle:  strPtrCopy(t.CandidatePRTitle),
		MergeCommitTitle:  strPtrCopy(t.MergeCommitTitle),
		MergeCommitBody:   strPtrCopy(t.MergeCommitBody),
		SquashCommitTitle: strPtrCopy(t.SquashCommitTitle),
		SquashCommitBody:  strPtrCopy(t.SquashCommitBody),
	}
}

// IsZero reports whether all 5 slots are nil (unset/inherit).
func (t NamingTemplates) IsZero() bool {
	return t.CandidatePRTitle == nil &&
		t.MergeCommitTitle == nil &&
		t.MergeCommitBody == nil &&
		t.SquashCommitTitle == nil &&
		t.SquashCommitBody == nil
}

// Overlay returns a copy of t with every non-nil slot in other taking precedence.
func (t NamingTemplates) Overlay(other NamingTemplates) NamingTemplates {
	out := t.Clone()
	for _, slot := range allNamingSlots {
		if v := other.Get(slot); v != nil {
			out.Set(slot, v)
		}
	}
	return out
}
