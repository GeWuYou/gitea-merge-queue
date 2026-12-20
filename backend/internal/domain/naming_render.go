package domain

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	defaultMaxMembersShown = 5
	defaultFirstTitleCap   = 72
)

var (
	forgeHashRefPattern = regexp.MustCompile(`#([0-9]+)`)
	whitespaceRun       = regexp.MustCompile(`\s+`)
)

// NamingRenderContext carries all values available when rendering naming templates.
type NamingRenderContext struct {
	CandidateID string        `json:"candidate_id,omitempty"`
	AttemptID   string        `json:"attempt_id,omitempty"`
	Kind        CandidateKind `json:"kind"`
	BaseBranch  string        `json:"base_branch"`
	MemberPRs   []int         `json:"member_prs,omitempty"`
	FirstTitle  string        `json:"first_title,omitempty"`
	PRNumber    int           `json:"pr_number,omitempty"`
	Title       string        `json:"title,omitempty"`
	HeadBranch  string        `json:"head_branch,omitempty"`
}

// CandidateBodyMember describes one PR listed inside a candidate PR body.
type CandidateBodyMember struct {
	PRNumber int
	Title    string
	HeadSHA  string
}

// CandidateBodyInput carries data for rendering the fixed, safe candidate PR description.
type CandidateBodyInput struct {
	CandidateID string
	Kind        CandidateKind
	BaseBranch  string
	BaseSHA     string
	Members     []CandidateBodyMember
}

// ResolvedRef returns the canonical internal ref (B-<id> for candidates, A-<id> for serial attempts).
func (c NamingRenderContext) ResolvedRef() string {
	if strings.TrimSpace(c.CandidateID) != "" {
		return FormatCandidateRef(c.CandidateID)
	}
	if strings.TrimSpace(c.AttemptID) != "" {
		return FormatAttemptRef(c.AttemptID)
	}
	return FormatCandidateRef("")
}

// ResolvedTrailer returns the Git trailer line for commit bodies.
func (c NamingRenderContext) ResolvedTrailer() string {
	if strings.TrimSpace(c.CandidateID) != "" {
		return fmt.Sprintf("MergeRail-Candidate: %s", FormatCandidateRef(c.CandidateID))
	}
	if strings.TrimSpace(c.AttemptID) != "" {
		return fmt.Sprintf("MergeRail-Attempt: %s", FormatAttemptRef(c.AttemptID))
	}
	return ""
}

// DefaultNamingSampleContext returns a deterministic, product-neutral sample context for previews and docs.
func DefaultNamingSampleContext(kind CandidateKind) NamingRenderContext {
	if !IsActiveCandidateKind(kind) {
		kind = CandidateKindBatch
	}
	members := []int{495, 496}
	if kind == CandidateKindSingle {
		members = []int{495}
	}
	return NamingRenderContext{
		CandidateID: "11",
		Kind:        kind,
		BaseBranch:  "main",
		MemberPRs:   members,
		FirstTitle:  "feat(game): ship overdrive",
		PRNumber:    495,
		Title:       "feat(game): ship overdrive",
		HeadBranch:  "feat/overdrive",
	}
}

// ForgeInlineLiteral wraps untrusted text (such as a user PR title) in a CommonMark code span
// so Forge Markdown renderers never auto-link #N references or trigger issue-closing keywords.
func ForgeInlineLiteral(s string) string {
	cleaned := collapseSingleLine(s)
	if cleaned == "" {
		return "`(untitled)`"
	}
	maxTicks := 0
	run := 0
	for i := 0; i < len(cleaned); i++ {
		if cleaned[i] == '`' {
			run++
			if run > maxTicks {
				maxTicks = run
			}
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("`", maxTicks+1)
	if strings.HasPrefix(cleaned, "`") || strings.HasSuffix(cleaned, "`") {
		return fence + " " + cleaned + " " + fence
	}
	return fence + cleaned + fence
}

// NeutralizeForgeTitleRefs sanitizes untrusted text embedded in plain-text Forge PR titles
// by flattening whitespace and replacing ASCII #N references with fullwidth ＃N.
func NeutralizeForgeTitleRefs(s string) string {
	cleaned := collapseSingleLine(s)
	if cleaned == "" {
		return ""
	}
	return forgeHashRefPattern.ReplaceAllString(cleaned, "＃$1")
}

// FormatMemberPRList formats real member PR numbers ("#495, #496"), folding past maxShown items.
func FormatMemberPRList(prs []int, maxShown int) string {
	if len(prs) == 0 {
		return ""
	}
	if maxShown <= 0 {
		maxShown = defaultMaxMembersShown
	}
	limit := min(len(prs), maxShown)
	parts := make([]string, 0, limit+1)
	for i := range limit {
		parts = append(parts, fmt.Sprintf("#%d", prs[i]))
	}
	if rem := len(prs) - limit; rem > 0 {
		parts = append(parts, fmt.Sprintf("… +%d", rem))
	}
	return strings.Join(parts, ", ")
}

type normalizedNamingContext struct {
	kind      CandidateKind
	base      string
	head      string
	prRef     string
	rawTitle  string
	safeFirst string
}

func normalizeNamingContext(ctx NamingRenderContext) normalizedNamingContext {
	kind := ctx.Kind
	if !IsActiveCandidateKind(kind) {
		kind = CandidateKindBatch
	}
	base := strings.TrimSpace(ctx.BaseBranch)
	if base == "" {
		base = "main"
	}
	head := strings.TrimSpace(ctx.HeadBranch)
	if head == "" && ctx.PRNumber > 0 {
		head = fmt.Sprintf("pr-%d", ctx.PRNumber)
	}
	prRef := ""
	if ctx.PRNumber > 0 {
		prRef = fmt.Sprintf("#%d", ctx.PRNumber)
	} else if len(ctx.MemberPRs) > 0 {
		prRef = fmt.Sprintf("#%d", ctx.MemberPRs[0])
	}
	rawTitle := collapseSingleLine(ctx.Title)
	if rawTitle == "" {
		if ctx.PRNumber > 0 {
			rawTitle = fmt.Sprintf("PR #%d", ctx.PRNumber)
		} else {
			rawTitle = "pull request"
		}
	}
	firstTitleRaw := ctx.FirstTitle
	if strings.TrimSpace(firstTitleRaw) == "" {
		firstTitleRaw = ctx.Title
	}
	safeFirst := NeutralizeForgeTitleRefs(firstTitleRaw)
	if safeFirst == "" {
		safeFirst = "pull request"
	}
	return normalizedNamingContext{
		kind:      kind,
		base:      base,
		head:      head,
		prRef:     prRef,
		rawTitle:  rawTitle,
		safeFirst: safeFirst,
	}
}

// RenderNamingTemplate substitutes allowlisted {var} placeholders without text/template.
// It enforces slot length ceilings and returns whether truncation was required.
func RenderNamingTemplate(slot NamingSlot, tpl string, ctx NamingRenderContext) (string, bool) {
	spec, ok := LookupNamingSlotSpec(slot)
	if !ok {
		return "", false
	}
	norm := normalizeNamingContext(ctx)

	renderWith := func(firstCap, membersCap int) string {
		ft, _ := truncateRunes(norm.safeFirst, firstCap)
		values := map[string]string{
			"ref":         ctx.ResolvedRef(),
			"kind":        string(norm.kind),
			"members":     FormatMemberPRList(ctx.MemberPRs, membersCap),
			"count":       strconv.Itoa(len(ctx.MemberPRs)),
			"base":        norm.base,
			"pr":          norm.prRef,
			"title":       norm.rawTitle,
			"head":        norm.head,
			"first_title": ft,
			"trailers":    ctx.ResolvedTrailer(),
		}
		return substitutePlaceholders(tpl, values)
	}

	firstCap := defaultFirstTitleCap
	membersCap := defaultMaxMembersShown
	rendered := renderWith(firstCap, membersCap)

	if !spec.AllowNewlines {
		rendered = collapseSingleLine(rendered)
	} else {
		rendered = strings.TrimSpace(rendered)
	}

	if utf8.RuneCountInString(rendered) <= spec.MaxLength {
		return rendered, false
	}

	// For candidate PR titles, progressively tighten first_title and fold members before hard-truncating.
	if slot == SlotCandidatePRTitle {
		if strings.Contains(tpl, "{first_title}") {
			excess := utf8.RuneCountInString(rendered) - spec.MaxLength
			newCap := max(16, firstCap-excess)
			rendered = collapseSingleLine(renderWith(newCap, membersCap))
		}
		if utf8.RuneCountInString(rendered) > spec.MaxLength && len(ctx.MemberPRs) > 2 {
			rendered = collapseSingleLine(renderWith(32, 2))
		}
	}

	final, truncated := truncateRunes(rendered, spec.MaxLength)
	return final, truncated
}

// RenderCandidateBody builds the fixed, reference-safe Markdown body for ephemeral candidate PRs.
func RenderCandidateBody(in CandidateBodyInput) string {
	kind := in.Kind
	if !IsActiveCandidateKind(kind) {
		kind = CandidateKindBatch
	}
	baseSHA := shortCommitSHA(in.BaseSHA)
	var lines []string
	lines = append(lines, fmt.Sprintf("Automated MergeRail candidate **%s** (%s) targeting `%s` (`%s`).",
		FormatCandidateRef(in.CandidateID), kind, strings.TrimSpace(in.BaseBranch), baseSHA))
	lines = append(lines, "")
	lines = append(lines, "### Included Pull Requests")
	for _, m := range in.Members {
		lines = append(lines, fmt.Sprintf("- #%d — %s (`%s`)", m.PRNumber, ForgeInlineLiteral(m.Title), shortCommitSHA(m.HeadSHA)))
	}
	lines = append(lines, "")
	lines = append(lines, "<sub>Ephemeral verification PR managed by MergeRail; do not edit or merge manually.</sub>")
	return strings.Join(lines, "\n")
}

func substitutePlaceholders(tpl string, values map[string]string) string {
	var b strings.Builder
	b.Grow(len(tpl) + 32)
	for i := 0; i < len(tpl); {
		if tpl[i] == '{' {
			if end := strings.IndexByte(tpl[i+1:], '}'); end >= 0 {
				key := tpl[i+1 : i+1+end]
				if val, ok := values[key]; ok {
					b.WriteString(val)
					i = i + 2 + end
					continue
				}
			}
		}
		b.WriteByte(tpl[i])
		i++
	}
	return b.String()
}

func collapseSingleLine(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\t", " ")
	return strings.TrimSpace(whitespaceRun.ReplaceAllString(s, " "))
}

func truncateRunes(s string, maxRunes int) (string, bool) {
	if maxRunes <= 0 {
		return "", len(s) > 0
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s, false
	}
	if maxRunes == 1 {
		return "…", true
	}
	return strings.TrimRight(string(runes[:maxRunes-1]), " ") + "…", true
}

func shortCommitSHA(sha string) string {
	sha = strings.TrimSpace(sha)
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}
