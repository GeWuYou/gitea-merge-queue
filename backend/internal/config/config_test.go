package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadValidation(t *testing.T) {
	t.Setenv("MQ_GITEA_URL", "")
	t.Setenv("MQ_GITEA_TOKEN", "")
	if _, err := Load(); err == nil {
		t.Fatal("expected error when MQ_GITEA_URL is missing")
	}

	t.Setenv("MQ_GITEA_URL", "http://gitea:3000/")
	t.Setenv("MQ_GITEA_TOKEN", "secret-token")
	t.Setenv("MQ_HTTP_ADDR", ":9090")
	t.Setenv("MQ_WEB_ENABLED", "false")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.GiteaURL != "http://gitea:3000" {
		t.Fatalf("expected trimmed URL, got %q", cfg.GiteaURL)
	}
	if cfg.HTTPAddr != ":9090" || cfg.WebEnabled {
		t.Fatalf("unexpected config: %+v", cfg)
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
