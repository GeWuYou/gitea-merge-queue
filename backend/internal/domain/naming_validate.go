package domain

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// ValidateNamingTemplates validates every non-nil slot in t.
func ValidateNamingTemplates(t NamingTemplates) error {
	var allErrs NamingValidationErrors
	for _, slot := range allNamingSlots {
		if v := t.Get(slot); v != nil {
			allErrs = append(allErrs, ValidateNamingSlot(slot, *v)...)
		}
	}
	if len(allErrs) > 0 {
		return allErrs
	}
	return nil
}

// ValidateNamingSlot validates a single template string against the slot's rules.
func ValidateNamingSlot(slot NamingSlot, tpl string) []NamingError {
	spec, ok := LookupNamingSlotSpec(slot)
	if !ok {
		return []NamingError{{
			Code:    "naming.unknown_slot",
			Slot:    string(slot),
			Message: fmt.Sprintf("unknown naming slot %q", slot),
		}}
	}

	var errs []NamingError
	if !spec.AllowEmpty && strings.TrimSpace(tpl) == "" {
		errs = append(errs, NamingError{
			Code:             "naming.empty",
			Slot:             string(slot),
			Offset:           0,
			Message:          fmt.Sprintf("%s template cannot be empty", slot),
			Hint:             fmt.Sprintf("Default: %s", spec.DefaultTemplate),
			AllowedVariables: spec.AllowedVariables,
		})
		return errs
	}

	if !spec.AllowNewlines {
		if idx := strings.IndexAny(tpl, "\r\n"); idx >= 0 {
			errs = append(errs, NamingError{
				Code:             "naming.newline_in_title",
				Slot:             string(slot),
				Offset:           idx,
				Message:          fmt.Sprintf("%s template must be a single line", slot),
				Hint:             "Remove newline characters from title templates.",
				AllowedVariables: spec.AllowedVariables,
			})
		}
	}

	if utf8.RuneCountInString(tpl) > spec.MaxLength {
		errs = append(errs, NamingError{
			Code:             "naming.too_long",
			Slot:             string(slot),
			Offset:           spec.MaxLength,
			Message:          fmt.Sprintf("%s template exceeds maximum length of %d characters", slot, spec.MaxLength),
			Hint:             fmt.Sprintf("Shorten the template to <= %d characters.", spec.MaxLength),
			AllowedVariables: spec.AllowedVariables,
		})
	}

	seen, placeholderErrs := scanNamingPlaceholders(slot, spec, tpl)
	errs = append(errs, placeholderErrs...)

	for _, req := range spec.RequiredVariables {
		if !seen[req] {
			errs = append(errs, NamingError{
				Code:             "naming.missing_required_variable",
				Slot:             string(slot),
				Variable:         "{" + req + "}",
				Offset:           0,
				Message:          fmt.Sprintf("slot %s must include {%s}", slot, req),
				Hint:             fmt.Sprintf("Include {%s} so changes remain traceable to real PRs.", req),
				AllowedVariables: spec.AllowedVariables,
			})
		}
	}

	return errs
}

func scanNamingPlaceholders(slot NamingSlot, spec NamingSlotSpec, tpl string) (map[string]bool, []NamingError) {
	seen := make(map[string]bool)
	var errs []NamingError
	for i := 0; i < len(tpl); {
		switch tpl[i] {
		case '}':
			errs = append(errs, NamingError{
				Code:             "naming.malformed_placeholder",
				Slot:             string(slot),
				Variable:         "}",
				Offset:           i,
				Message:          "unmatched closing brace '}'",
				Hint:             "Use {variable} placeholders from the allowed variable list.",
				AllowedVariables: spec.AllowedVariables,
			})
			i++
		case '{':
			next, pErrs := validatePlaceholderAt(slot, spec, tpl, i, seen)
			errs = append(errs, pErrs...)
			i = next
		default:
			i++
		}
	}
	return seen, errs
}

func validatePlaceholderAt(slot NamingSlot, spec NamingSlotSpec, tpl string, i int, seen map[string]bool) (int, []NamingError) {
	end := strings.IndexByte(tpl[i+1:], '}')
	if end < 0 {
		return len(tpl), []NamingError{{
			Code:             "naming.malformed_placeholder",
			Slot:             string(slot),
			Variable:         tpl[i:],
			Offset:           i,
			Message:          "unclosed placeholder '{'",
			Hint:             "Close placeholder with '}' using an allowed variable.",
			AllowedVariables: spec.AllowedVariables,
		}}
	}
	inner := tpl[i+1 : i+1+end]
	token := tpl[i : i+2+end]
	next := i + 2 + end
	if strings.ContainsAny(inner, "{ \t\r\n") || inner == "" {
		return next, []NamingError{{
			Code:             "naming.malformed_placeholder",
			Slot:             string(slot),
			Variable:         token,
			Offset:           i,
			Message:          fmt.Sprintf("malformed placeholder %q", token),
			Hint:             "Placeholders must be bare lowercase variable names like {ref} or {members}.",
			AllowedVariables: spec.AllowedVariables,
		}}
	}
	var errs []NamingError
	if (inner == "ref" || inner == "count") && i > 0 && tpl[i-1] == '#' {
		errs = append(errs, NamingError{
			Code:             "naming.hash_before_internal_ref",
			Slot:             string(slot),
			Variable:         "#" + token,
			Offset:           i - 1,
			Message:          fmt.Sprintf("forbidden '#' immediately before %s (would trigger false Forge issue references)", token),
			Hint:             fmt.Sprintf("Use %s without a leading '#'. Only real PR/issue numbers may use '#'.", token),
			AllowedVariables: spec.AllowedVariables,
		})
	}
	if !isKnownVariable(inner) {
		errs = append(errs, NamingError{
			Code:             "naming.unknown_variable",
			Slot:             string(slot),
			Variable:         token,
			Offset:           i,
			Message:          fmt.Sprintf("unknown variable %s", token),
			Hint:             suggestVariableHint(inner, spec.AllowedVariables),
			AllowedVariables: spec.AllowedVariables,
		})
	} else if !slices.Contains(spec.AllowedVariables, inner) {
		errs = append(errs, NamingError{
			Code:             "naming.variable_not_allowed_in_slot",
			Slot:             string(slot),
			Variable:         token,
			Offset:           i,
			Message:          fmt.Sprintf("variable %s is not allowed in slot %s", token, slot),
			Hint:             fmt.Sprintf("Allowed in %s: %s", slot, formatAllowedVars(spec.AllowedVariables)),
			AllowedVariables: spec.AllowedVariables,
		})
	} else {
		seen[inner] = true
	}
	return next, errs
}

func isKnownVariable(key string) bool {
	for _, v := range namingVariables {
		if v.Key == key {
			return true
		}
	}
	return false
}

func formatAllowedVars(keys []string) string {
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, "{"+k+"}")
	}
	return strings.Join(parts, ", ")
}

func suggestVariableHint(unknown string, allowed []string) string {
	lower := strings.ToLower(strings.TrimSpace(unknown))
	if alias, ok := variableAliasHints[lower]; ok && slices.Contains(allowed, alias) {
		return fmt.Sprintf("Did you mean {%s}? Allowed: %s", alias, formatAllowedVars(allowed))
	}
	best := ""
	bestDist := 3
	for _, cand := range allowed {
		if d := levenshtein(lower, cand); d < bestDist {
			bestDist = d
			best = cand
		}
	}
	if best != "" {
		return fmt.Sprintf("Did you mean {%s}? Allowed: %s", best, formatAllowedVars(allowed))
	}
	return fmt.Sprintf("Allowed: %s", formatAllowedVars(allowed))
}

func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	if len(ra) == 0 {
		return len(rb)
	}
	if len(rb) == 0 {
		return len(ra)
	}
	prev := make([]int, len(rb)+1)
	curr := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		curr[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			curr[j] = min(prev[j]+1, curr[j-1]+1, prev[j-1]+cost)
		}
		prev, curr = curr, prev
	}
	return prev[len(rb)]
}
