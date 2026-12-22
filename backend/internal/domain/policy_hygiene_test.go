package domain

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestHygienePolicyDefaultsAndOverrideMerge(t *testing.T) {
	gp := DefaultGlobalPolicy()
	if !gp.PRCommandsEnabled {
		t.Fatalf("expected PRCommandsEnabled default true")
	}
	if gp.AutoReadySkipFailedCI {
		t.Fatalf("expected AutoReadySkipFailedCI default false")
	}
	if len(gp.BotAuthors) != 0 || len(gp.AuthorPriorityWeights) != 0 {
		t.Fatalf("expected empty BotAuthors and AuthorPriorityWeights by default")
	}

	eff := EffectivePolicy{GlobalPolicy: gp}
	skipTrue := true
	cmdFalse := false
	eff = eff.ApplyOverride(&RepoOverride{
		AutoReadySkipFailedCI: &skipTrue,
		PRCommandsEnabled:     &cmdFalse,
		BotAuthors:            []string{"renovate[bot]", "dependabot[bot]"},
		AuthorPriorityWeights: map[string]int{"release-bot": 5, "renovate[bot]": 95},
	})
	if !eff.AutoReadySkipFailedCI || eff.PRCommandsEnabled {
		t.Fatalf("expected override booleans applied, got skip=%v cmd=%v", eff.AutoReadySkipFailedCI, eff.PRCommandsEnabled)
	}
	if len(eff.BotAuthors) != 2 || eff.AuthorPriorityWeights["release-bot"] != 5 {
		t.Fatalf("expected override author config applied, got bots=%v weights=%v", eff.BotAuthors, eff.AuthorPriorityWeights)
	}

	// Nil/empty override preserves prior effective values.
	eff2 := eff.ApplyOverride(&RepoOverride{})
	if !eff2.AutoReadySkipFailedCI || eff2.PRCommandsEnabled || len(eff2.BotAuthors) != 2 || eff2.AuthorPriorityWeights["release-bot"] != 5 {
		t.Fatalf("empty override unexpectedly mutated effective policy: %+v", eff2)
	}
}

func TestResolvePriorityForPRPrecedence(t *testing.T) {
	gp := DefaultGlobalPolicy()
	gp.BotAuthors = []string{"Renovate[bot]", "dependabot[bot]"}
	gp.AuthorPriorityWeights = map[string]int{
		"Renovate[bot]": 95,
		"Release-Bot":   15,
	}

	// Explicit priority label beats author weights and bot default.
	if w, lbl := gp.ResolvePriorityForPR([]string{"priority/urgent"}, "renovate[bot]"); w != 0 || lbl != "priority/urgent" {
		t.Fatalf("expected label priority/urgent=0, got %d (%q)", w, lbl)
	}
	// author_priority_weights beats bot_authors (case-insensitive).
	if w, lbl := gp.ResolvePriorityForPR(nil, "renovate[bot]"); w != 95 || lbl != "author/Renovate[bot]" {
		t.Fatalf("expected author weight 95, got %d (%q)", w, lbl)
	}
	// author_priority_weights works for non-bot authors too (case-insensitive).
	if w, lbl := gp.ResolvePriorityForPR(nil, "release-bot"); w != 15 || lbl != "author/Release-Bot" {
		t.Fatalf("expected author weight 15, got %d (%q)", w, lbl)
	}
	// bot_authors without explicit weight receives DefaultBotPriorityWeight (90, lower priority than 50).
	if w, lbl := gp.ResolvePriorityForPR(nil, "Dependabot[bot]"); w != DefaultBotPriorityWeight || lbl != "bot/default" {
		t.Fatalf("expected bot default weight %d, got %d (%q)", DefaultBotPriorityWeight, w, lbl)
	}
	// Normal human PR receives DefaultPriorityWeight (50).
	if w, lbl := gp.ResolvePriorityForPR(nil, "alice"); w != DefaultPriorityWeight || lbl != "" {
		t.Fatalf("expected default weight %d, got %d (%q)", DefaultPriorityWeight, w, lbl)
	}
}

func TestHygienePolicyValidation(t *testing.T) {
	t.Run("rejects empty author weight key", func(t *testing.T) {
		gp := DefaultGlobalPolicy()
		gp.AuthorPriorityWeights = map[string]int{"   ": 10}
		if err := gp.Validate(); !errors.Is(err, ErrInvalidPolicy) {
			t.Fatalf("expected ErrInvalidPolicy, got %v", err)
		}
	})

	t.Run("rejects out-of-range author weight", func(t *testing.T) {
		for _, bad := range []int{-1, 1001} {
			gp := DefaultGlobalPolicy()
			gp.AuthorPriorityWeights = map[string]int{"alice": bad}
			if err := gp.Validate(); !errors.Is(err, ErrInvalidPolicy) {
				t.Fatalf("weight %d: expected ErrInvalidPolicy, got %v", bad, err)
			}
		}
	})

	t.Run("rejects duplicate case-insensitive author weight keys", func(t *testing.T) {
		gp := DefaultGlobalPolicy()
		gp.AuthorPriorityWeights = map[string]int{"Alice": 10, "alice": 20}
		if err := gp.Validate(); !errors.Is(err, ErrInvalidPolicy) {
			t.Fatalf("expected ErrInvalidPolicy for duplicate author key, got %v", err)
		}
	})

	t.Run("rejects too many author weight entries", func(t *testing.T) {
		gp := DefaultGlobalPolicy()
		gp.AuthorPriorityWeights = make(map[string]int, MaxPolicyAuthorEntries+1)
		for i := range MaxPolicyAuthorEntries + 1 {
			gp.AuthorPriorityWeights[fmt.Sprintf("user-%d", i)] = 50
		}
		if err := gp.Validate(); !errors.Is(err, ErrInvalidPolicy) {
			t.Fatalf("expected ErrInvalidPolicy for >%d entries, got %v", MaxPolicyAuthorEntries, err)
		}
	})
}

func TestBotAuthorsValidation(t *testing.T) {
	ov := RepoOverride{BotAuthors: []string{"renovate[bot]", "  "}}
	if err := ov.Validate(); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("expected ErrInvalidPolicy for blank bot author, got %v", err)
	}
	ov2 := RepoOverride{BotAuthors: []string{strings.Repeat("a", MaxPolicyAuthorNameLen+1)}}
	if err := ov2.Validate(); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("expected ErrInvalidPolicy for long bot author, got %v", err)
	}
	many := make([]string, MaxPolicyAuthorEntries+1)
	for i := range many {
		many[i] = fmt.Sprintf("bot-%d", i)
	}
	if err := (RepoOverride{BotAuthors: many}).Validate(); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("expected ErrInvalidPolicy for too many bot_authors, got %v", err)
	}
}
