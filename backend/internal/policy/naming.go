package policy

import (
	"context"
	"strings"

	"github.com/GeWuYou/mergerail/internal/domain"
)

// ResolveNaming resolves effective naming templates across all 4 layers:
// default -> global policy -> optional in-repo TOML -> live DB repo override.
func (m *Manager) ResolveNaming(ctx context.Context, owner, repo, defaultBranch string) domain.ResolvedNaming {
	m.mu.RLock()
	gp := m.global
	var dbOv domain.RepoOverride
	var hasDBOv bool
	fullName := ""
	if strings.TrimSpace(owner) != "" && strings.TrimSpace(repo) != "" {
		fullName = strings.TrimSpace(owner) + "/" + strings.TrimSpace(repo)
		dbOv, hasDBOv = m.overrides[strings.ToLower(fullName)]
	}
	m.mu.RUnlock()

	var tomlOv *domain.RepoOverride
	if fullName != "" {
		branch := strings.TrimSpace(defaultBranch)
		if branch == "" {
			branch = m.resolveKnownDefaultBranch(ctx, fullName)
		}
		tomlOv = m.repoCache.Fetch(ctx, m.forge, strings.TrimSpace(owner), strings.TrimSpace(repo), branch)
	}

	out := domain.ResolvedNaming{
		Scope: "global",
		Repo:  fullName,
		Slots: make([]domain.ResolvedNamingSlot, 0, len(domain.AllNamingSlots())),
	}
	if fullName != "" {
		out.Scope = "repo"
	}

	for _, slot := range domain.AllNamingSlots() {
		defTpl := domain.DefaultNamingTemplate(slot)
		resolved := domain.ResolvedNamingSlot{
			Slot:            slot,
			Template:        defTpl,
			DefaultTemplate: defTpl,
			Source:          domain.NamingSourceDefault,
		}
		if v := gp.Naming.Get(slot); v != nil {
			cp := *v
			resolved.RawGlobal = &cp
			resolved.Template = cp
			resolved.Source = domain.NamingSourceGlobal
		}
		if tomlOv != nil {
			if v := tomlOv.Naming.Get(slot); v != nil {
				cp := *v
				resolved.RawTOML = &cp
				resolved.Template = cp
				resolved.Source = domain.NamingSourceTOML
			}
		}
		if hasDBOv {
			if v := dbOv.Naming.Get(slot); v != nil {
				cp := *v
				resolved.RawOverride = &cp
				resolved.Template = cp
				resolved.Source = domain.NamingSourceOverride
			}
		}
		out.Slots = append(out.Slots, resolved)
	}
	return out
}

func (m *Manager) resolveKnownDefaultBranch(ctx context.Context, fullName string) string {
	if m.store != nil {
		if repos, err := m.store.ListKnownRepos(ctx); err == nil {
			for _, r := range repos {
				if strings.EqualFold(r.FullName, fullName) && strings.TrimSpace(r.DefaultBranch) != "" {
					return r.DefaultBranch
				}
			}
		}
	}
	return "main"
}
