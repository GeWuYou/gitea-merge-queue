package domain

import "strings"

// IsBotAuthor reports whether author matches any entry in BotAuthors (case-insensitive).
func (p GlobalPolicy) IsBotAuthor(author string) bool {
	target := strings.TrimSpace(author)
	if target == "" {
		return false
	}
	for _, bot := range p.BotAuthors {
		if b := strings.TrimSpace(bot); b != "" && strings.EqualFold(b, target) {
			return true
		}
	}
	return false
}

// ResolveAuthorPriority resolves an author-based priority override or bot default weight.
// AuthorPriorityWeights takes precedence over BotAuthors; both match logins case-insensitively.
func (p GlobalPolicy) ResolveAuthorPriority(author string) (int, string, bool) {
	target := strings.TrimSpace(author)
	if target != "" {
		for k, w := range p.AuthorPriorityWeights {
			trimmed := strings.TrimSpace(k)
			if trimmed != "" && strings.EqualFold(trimmed, target) {
				return w, "author/" + trimmed, true
			}
		}
		if p.IsBotAuthor(target) {
			return DefaultBotPriorityWeight, "bot/default", true
		}
	}
	return 0, "", false
}

// ResolvePriorityForPR computes the scheduling weight and priority label for a PR.
// Explicit priority labels take precedence over author_priority_weights, which take precedence
// over bot_authors deprioritization (DefaultBotPriorityWeight), falling back to DefaultPriorityWeight.
func (p GlobalPolicy) ResolvePriorityForPR(labels []string, author string) (int, string) {
	if w, lbl := p.ResolvePriority(labels); lbl != "" {
		return w, lbl
	}
	if w, lbl, ok := p.ResolveAuthorPriority(author); ok {
		return w, lbl
	}
	return DefaultPriorityWeight, ""
}

func cloneIntMap(src map[string]int) map[string]int {
	if src == nil {
		return nil
	}
	out := make(map[string]int, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}
