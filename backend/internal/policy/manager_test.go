package policy

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/GeWuYou/gitea-merge-queue/internal/config"
	"github.com/GeWuYou/gitea-merge-queue/internal/domain"
	"github.com/GeWuYou/gitea-merge-queue/internal/store/sqlite"
)

func TestPolicyManagerHotReloadAndPoolMatching(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "policy.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = true
	bp := &config.BootstrapPolicy{
		Global: gp,
		Pools: []domain.RunnerPool{
			{Name: "default", MaxActive: 2, Enabled: true, RepoPatterns: []string{"*"}},
			{Name: "gewuyou-ci", MaxActive: 1, Enabled: true, RepoPatterns: []string{"gewuyou/CoreGrid", "gewuyou/NeonFrontline"}},
		},
	}
	mgr, err := NewManager(ctx, st, nil, bp)
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}

	// Specific pool takes precedence over catch-all "*".
	if pool := mgr.ResolvePool("gewuyou/CoreGrid"); pool == nil || pool.Name != "gewuyou-ci" || pool.MaxActive != 1 {
		t.Fatalf("expected gewuyou-ci pool, got %+v", pool)
	}
	if pool := mgr.ResolvePool("other/repo"); pool == nil || pool.Name != "default" || pool.MaxActive != 2 {
		t.Fatalf("expected default pool, got %+v", pool)
	}

	// Live override dry_run=false for CoreGrid without touching global.
	falseVal := false
	if _, err := mgr.UpsertRepoOverride(ctx, domain.RepoOverride{
		RepoFullName: "gewuyou/CoreGrid",
		DryRun:       &falseVal,
		MergeMethod:  "squash",
	}); err != nil {
		t.Fatalf("upsert override: %v", err)
	}
	eff := mgr.Effective(ctx, "gewuyou", "CoreGrid", "main")
	if eff.DryRun || eff.MergeMethod != "squash" || eff.PoolName != "gewuyou-ci" {
		t.Fatalf("unexpected effective policy: %+v", eff)
	}

	// Pause toggle preserves existing override fields.
	if err := mgr.SetRepoPaused(ctx, "gewuyou/CoreGrid", true); err != nil {
		t.Fatalf("set paused: %v", err)
	}
	eff = mgr.Effective(ctx, "gewuyou", "CoreGrid", "main")
	if !eff.Paused || eff.MergeMethod != "squash" {
		t.Fatalf("pause lost existing override fields: %+v", eff)
	}
}
