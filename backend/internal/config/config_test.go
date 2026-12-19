package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadValidation(t *testing.T) {
	t.Setenv("MERGERAIL_FORGE_URL", "")
	t.Setenv("MERGERAIL_FORGE_TOKEN", "")
	if _, err := Load(); err == nil {
		t.Fatal("expected error when MERGERAIL_FORGE_URL is missing")
	}

	t.Setenv("MERGERAIL_FORGE_TYPE", "forgejo")
	t.Setenv("MERGERAIL_FORGE_URL", "http://forge:3000/")
	t.Setenv("MERGERAIL_FORGE_TOKEN", "secret-token")
	t.Setenv("MERGERAIL_HTTP_ADDR", ":9090")
	t.Setenv("MERGERAIL_WEB_ENABLED", "false")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.ForgeType != "forgejo" || cfg.ForgeURL != "http://forge:3000" {
		t.Fatalf("expected forgejo and trimmed URL, got %+v", cfg)
	}
	if cfg.HTTPAddr != ":9090" || cfg.WebEnabled || cfg.UpdateRepo != "GeWuYou/mergerail" {
		t.Fatalf("unexpected config: %+v", cfg)
	}

	t.Setenv("MERGERAIL_FORGE_TYPE", "unsupported")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for unsupported MERGERAIL_FORGE_TYPE")
	}
}

func TestPRStatusReposRequiresExactOptIn(t *testing.T) {
	t.Setenv("MERGERAIL_FORGE_URL", "http://forge.example")
	t.Setenv("MERGERAIL_FORGE_TOKEN", "local-fixture")
	t.Setenv("MERGERAIL_PR_STATUS_REPOS", "")
	cfg, err := Load()
	if err != nil || len(cfg.PRStatusRepos) != 0 {
		t.Fatalf("PR statuses must default to disabled: %v, %v", cfg.PRStatusRepos, err)
	}

	t.Setenv("MERGERAIL_PR_STATUS_REPOS", "Acme/App, other/.profile")
	cfg, err = Load()
	if err != nil || len(cfg.PRStatusRepos) != 2 || cfg.PRStatusRepos[0] != "Acme/App" || cfg.PRStatusRepos[1] != "other/.profile" {
		t.Fatalf("exact repository opt-in not loaded: %v, %v", cfg.PRStatusRepos, err)
	}

	for _, invalid := range []string{"Acme/*", "Acme/App/extra", "Acme/.."} {
		t.Setenv("MERGERAIL_PR_STATUS_REPOS", invalid)
		if _, err := Load(); err == nil {
			t.Fatalf("accepted invalid repository option %q", invalid)
		}
	}
}

func TestLoadBootstrapPolicy(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	content := `
global:
  dry_run: false
  merge_method: merge
  repo_allowlist:
    - "gewuyou/*"
pools:
  - name: gewuyou-ci
    max_active: 1
    enabled: true
    repo_patterns:
      - "gewuyou/CoreGrid"
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	bp, err := LoadBootstrapPolicy(path)
	if err != nil {
		t.Fatalf("load bootstrap: %v", err)
	}
	if bp.Global.DryRun {
		t.Fatal("expected dry_run=false")
	}
	if len(bp.Pools) != 1 || bp.Pools[0].Name != "gewuyou-ci" {
		t.Fatalf("unexpected pools: %+v", bp.Pools)
	}
}
