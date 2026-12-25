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

func TestLoadFailFastOnMalformedEnvValues(t *testing.T) {
	setBaseEnv := func(t *testing.T) {
		t.Helper()
		t.Setenv("MERGERAIL_FORGE_URL", "http://forge.example")
		t.Setenv("MERGERAIL_FORGE_TOKEN", "local-fixture")
	}

	boolCases := []struct {
		key string
		val string
	}{
		{"MERGERAIL_WEB_ENABLED", "ture"},
		{"MERGERAIL_METRICS_ENABLED", "maybe"},
		{"MERGERAIL_WEBAUTHN_ENABLED", "2"},
		{"MERGERAIL_UPDATE_CHECK_ENABLED", "enabled"},
		{"MERGERAIL_UPDATE_CLEANUP_ENABLED", "nah"},
	}
	for _, tc := range boolCases {
		t.Run(tc.key+"="+tc.val, func(t *testing.T) {
			setBaseEnv(t)
			t.Setenv(tc.key, tc.val)
			if _, err := Load(); err == nil {
				t.Fatalf("expected fail-fast error for %s=%q", tc.key, tc.val)
			}
		})
	}

	intCases := []struct {
		key string
		val string
	}{
		{"MERGERAIL_ACCESS_TOKEN_TTL_MIN", "abc"},
		{"MERGERAIL_ACCESS_TOKEN_TTL_MIN", "15m"},
		{"MERGERAIL_REFRESH_TOKEN_TTL_DAYS", "seven"},
	}
	for _, tc := range intCases {
		t.Run(tc.key+"="+tc.val, func(t *testing.T) {
			setBaseEnv(t)
			t.Setenv(tc.key, tc.val)
			if _, err := Load(); err == nil {
				t.Fatalf("expected fail-fast error for %s=%q", tc.key, tc.val)
			}
		})
	}

	for _, badLevel := range []string{"verbose", "trace", "fatal", "all"} {
		t.Run("MERGERAIL_LOG_LEVEL="+badLevel, func(t *testing.T) {
			setBaseEnv(t)
			t.Setenv("MERGERAIL_LOG_LEVEL", badLevel)
			if _, err := Load(); err == nil {
				t.Fatalf("expected fail-fast error for MERGERAIL_LOG_LEVEL=%q", badLevel)
			}
		})
	}

	t.Run("valid bool/int/log_level values accepted", func(t *testing.T) {
		setBaseEnv(t)
		t.Setenv("MERGERAIL_WEB_ENABLED", "off")
		t.Setenv("MERGERAIL_METRICS_ENABLED", "yes")
		t.Setenv("MERGERAIL_ACCESS_TOKEN_TTL_MIN", "30")
		t.Setenv("MERGERAIL_REFRESH_TOKEN_TTL_DAYS", "14")
		t.Setenv("MERGERAIL_LOG_LEVEL", "WARNING")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("unexpected error for valid env values: %v", err)
		}
		if cfg.WebEnabled || !cfg.MetricsEnabled || cfg.AccessTokenTTLMin != 30 || cfg.RefreshTokenTTLDays != 14 || cfg.LogLevel != "warn" {
			t.Fatalf("unexpected parsed config: %+v", cfg)
		}
	})
}

func TestConfigTokenTTLBoundsMatchSystemSettings(t *testing.T) {
	setBase := func(t *testing.T) {
		t.Helper()
		t.Setenv("MERGERAIL_FORGE_URL", "http://forge.example")
		t.Setenv("MERGERAIL_FORGE_TOKEN", "local-fixture")
	}

	for _, badAccess := range []string{"4", "121"} {
		t.Run("reject_access_ttl_"+badAccess, func(t *testing.T) {
			setBase(t)
			t.Setenv("MERGERAIL_ACCESS_TOKEN_TTL_MIN", badAccess)
			if _, err := Load(); err == nil {
				t.Fatalf("expected validation error for MERGERAIL_ACCESS_TOKEN_TTL_MIN=%s", badAccess)
			}
		})
	}
	for _, badRefresh := range []string{"0", "366"} {
		t.Run("reject_refresh_ttl_"+badRefresh, func(t *testing.T) {
			setBase(t)
			t.Setenv("MERGERAIL_REFRESH_TOKEN_TTL_DAYS", badRefresh)
			if _, err := Load(); err == nil {
				t.Fatalf("expected validation error for MERGERAIL_REFRESH_TOKEN_TTL_DAYS=%s", badRefresh)
			}
		})
	}

	t.Run("accept_min_and_max_bounds", func(t *testing.T) {
		setBase(t)
		t.Setenv("MERGERAIL_ACCESS_TOKEN_TTL_MIN", "5")
		t.Setenv("MERGERAIL_REFRESH_TOKEN_TTL_DAYS", "1")
		cfg, err := Load()
		if err != nil || cfg.AccessTokenTTLMin != 5 || cfg.RefreshTokenTTLDays != 1 {
			t.Fatalf("expected lower bounds accepted, got cfg=%+v err=%v", cfg, err)
		}

		setBase(t)
		t.Setenv("MERGERAIL_ACCESS_TOKEN_TTL_MIN", "120")
		t.Setenv("MERGERAIL_REFRESH_TOKEN_TTL_DAYS", "365")
		cfg, err = Load()
		if err != nil || cfg.AccessTokenTTLMin != 120 || cfg.RefreshTokenTTLDays != 365 {
			t.Fatalf("expected upper bounds accepted, got cfg=%+v err=%v", cfg, err)
		}
	})
}

func TestTrustedProxiesConfig(t *testing.T) {
	t.Run("defaults to loopback proxies", func(t *testing.T) {
		cfg := loadConfigWithProxies(t, "")
		if len(cfg.TrustedProxies) != 2 || cfg.TrustedProxies[0] != "127.0.0.1" || cfg.TrustedProxies[1] != "::1" {
			t.Fatalf("expected loopback defaults, got %v", cfg.TrustedProxies)
		}
	})

	for _, disableVal := range []string{"none", "NONE", "off", "Off"} {
		t.Run("disable_"+disableVal, func(t *testing.T) {
			if cfg := loadConfigWithProxies(t, disableVal); cfg.TrustedProxies != nil {
				t.Fatalf("expected nil TrustedProxies for %q, got %v", disableVal, cfg.TrustedProxies)
			}
		})
	}

	t.Run("custom IPs and CIDRs", func(t *testing.T) {
		cfg := loadConfigWithProxies(t, "10.0.0.0/8, 172.16.0.5, fd00::/8")
		if len(cfg.TrustedProxies) != 3 || cfg.TrustedProxies[0] != "10.0.0.0/8" || cfg.TrustedProxies[1] != "172.16.0.5" || cfg.TrustedProxies[2] != "fd00::/8" {
			t.Fatalf("unexpected custom proxies: %v", cfg.TrustedProxies)
		}
	})

	for _, badVal := range []string{"not-an-ip", "10.0.0.0/99", "127.0.0.1,bad"} {
		t.Run("reject_invalid_"+badVal, func(t *testing.T) {
			t.Setenv("MERGERAIL_FORGE_URL", "http://forge.example")
			t.Setenv("MERGERAIL_FORGE_TOKEN", "local-fixture")
			t.Setenv("MERGERAIL_TRUSTED_PROXIES", badVal)
			if _, err := Load(); err == nil {
				t.Fatalf("expected validation error for MERGERAIL_TRUSTED_PROXIES=%q", badVal)
			}
		})
	}
}

func loadConfigWithProxies(t *testing.T, proxies string) Config {
	t.Helper()
	t.Setenv("MERGERAIL_FORGE_URL", "http://forge.example")
	t.Setenv("MERGERAIL_FORGE_TOKEN", "local-fixture")
	t.Setenv("MERGERAIL_TRUSTED_PROXIES", proxies)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load(%q): %v", proxies, err)
	}
	return cfg
}

func TestConflictResolverConfig(t *testing.T) {
	setBase := func(t *testing.T) {
		t.Helper()
		t.Setenv("MERGERAIL_FORGE_URL", "http://forge.example")
		t.Setenv("MERGERAIL_FORGE_TOKEN", "local-fixture")
	}

	t.Run("defaults to disabled", func(t *testing.T) {
		setBase(t)
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.ConflictResolver != "" || cfg.AutoResolveLockfiles {
			t.Fatalf("expected default resolver disabled, got %+v", cfg)
		}
	})

	t.Run("accepts lockfile mode and opt-in bool", func(t *testing.T) {
		setBase(t)
		t.Setenv("MERGERAIL_CONFLICT_RESOLVER", "LockFile")
		t.Setenv("MERGERAIL_AUTO_RESOLVE_LOCKFILES", "true")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.ConflictResolver != "lockfile" || !cfg.AutoResolveLockfiles {
			t.Fatalf("unexpected resolver config: %+v", cfg)
		}
	})

	t.Run("rejects unknown resolver mode", func(t *testing.T) {
		setBase(t)
		t.Setenv("MERGERAIL_CONFLICT_RESOLVER", "unsupported")
		if _, err := Load(); err == nil {
			t.Fatal("expected error for unsupported MERGERAIL_CONFLICT_RESOLVER")
		}
	})

	t.Run("rejects malformed MERGERAIL_AUTO_RESOLVE_LOCKFILES", func(t *testing.T) {
		setBase(t)
		t.Setenv("MERGERAIL_AUTO_RESOLVE_LOCKFILES", "maybe")
		if _, err := Load(); err == nil {
			t.Fatal("expected error for malformed MERGERAIL_AUTO_RESOLVE_LOCKFILES")
		}
	})
}
