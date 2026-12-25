// Package config loads and validates static MergeRail deployment configuration.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/GeWuYou/mergerail/internal/diagnostics"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"go.yaml.in/yaml/v3"
)

// Config holds static deployment configuration loaded from environment variables.
// Secrets are never exposed through APIs or default values.
type Config struct {
	HTTPAddr               string
	ForgeType              string
	ForgeURL               string
	ForgePublicURL         string
	ForgeToken             string
	PRStatusRepos          []string
	WebhookSecret          string
	AdminToken             string
	PublicURL              string
	ForgeOAuthClientID     string
	ForgeOAuthClientSecret string
	JWTSecret              string
	TrustedOrigins         []string
	TrustedProxies         []string
	WebAuthnEnabled        bool
	WebAuthnRPID           string
	WebAuthnRPName         string
	WebAuthnRPOrigins      []string
	AccessTokenTTLMin      int
	RefreshTokenTTLDays    int
	SQLitePath             string
	GitCacheDir            string
	BootstrapConfig        string
	ConflictResolver       string
	AutoResolveLockfiles   bool
	LogLevel               string
	WebEnabled             bool
	MetricsEnabled         bool
	UpdateCheckEnabled     bool
	UpdateCleanupEnabled   bool
	UpdateRepo             string
	UpdateChannel          string
	UpdateGitHubToken      string
	UpdateExecutorURL      string
	UpdateExecutorToken    string
	UpdateExecutorMode     string
	UpdateStateDir         string
}

// BootstrapPolicy describes optional YAML policy seeded on initial database boot.
type BootstrapPolicy struct {
	Global domain.GlobalPolicy   `yaml:"global"`
	Pools  []domain.RunnerPool   `yaml:"pools"`
	Repos  []domain.RepoOverride `yaml:"repos"`
}

// Load parses and validates static deployment configuration from environment variables.
func Load() (Config, error) {
	forgeType, err := forge.ParseType(os.Getenv("MERGERAIL_FORGE_TYPE"))
	if err != nil {
		return Config{}, fmt.Errorf("MERGERAIL_FORGE_TYPE: %w", err)
	}
	forgeURL := strings.TrimRight(strings.TrimSpace(os.Getenv("MERGERAIL_FORGE_URL")), "/")
	forgePublicURL := strings.TrimRight(strings.TrimSpace(os.Getenv("MERGERAIL_FORGE_PUBLIC_URL")), "/")
	if forgePublicURL == "" {
		forgePublicURL = forgeURL
	}
	publicURL := strings.TrimRight(strings.TrimSpace(os.Getenv("MERGERAIL_PUBLIC_URL")), "/")
	webAuthnEnabled, err := envBoolOrDefault("MERGERAIL_WEBAUTHN_ENABLED", true)
	if err != nil {
		return Config{}, err
	}
	accessTokenTTLMin, err := envIntOrDefault("MERGERAIL_ACCESS_TOKEN_TTL_MIN", 15)
	if err != nil {
		return Config{}, err
	}
	refreshTokenTTLDays, err := envIntOrDefault("MERGERAIL_REFRESH_TOKEN_TTL_DAYS", 7)
	if err != nil {
		return Config{}, err
	}
	webEnabled, err := envBoolOrDefault("MERGERAIL_WEB_ENABLED", true)
	if err != nil {
		return Config{}, err
	}
	metricsEnabled, err := envBoolOrDefault("MERGERAIL_METRICS_ENABLED", true)
	if err != nil {
		return Config{}, err
	}
	updateCheckEnabled, err := envBoolOrDefault("MERGERAIL_UPDATE_CHECK_ENABLED", true)
	if err != nil {
		return Config{}, err
	}
	updateCleanupEnabled, err := envBoolOrDefault("MERGERAIL_UPDATE_CLEANUP_ENABLED", true)
	if err != nil {
		return Config{}, err
	}
	autoResolveLockfiles, err := envBoolOrDefault("MERGERAIL_AUTO_RESOLVE_LOCKFILES", false)
	if err != nil {
		return Config{}, err
	}
	conflictResolver := strings.ToLower(strings.TrimSpace(os.Getenv("MERGERAIL_CONFLICT_RESOLVER")))
	logLevel := strings.ToLower(envOrDefault("MERGERAIL_LOG_LEVEL", "info"))
	if logLevel == "warning" {
		logLevel = "warn"
	}
	cfg := Config{
		HTTPAddr:               envOrDefault("MERGERAIL_HTTP_ADDR", ":8090"),
		ForgeType:              forgeType,
		ForgeURL:               forgeURL,
		ForgePublicURL:         forgePublicURL,
		ForgeToken:             strings.TrimSpace(os.Getenv("MERGERAIL_FORGE_TOKEN")),
		PRStatusRepos:          envCSV("MERGERAIL_PR_STATUS_REPOS"),
		WebhookSecret:          strings.TrimSpace(os.Getenv("MERGERAIL_WEBHOOK_SECRET")),
		AdminToken:             strings.TrimSpace(os.Getenv("MERGERAIL_ADMIN_TOKEN")),
		PublicURL:              publicURL,
		ForgeOAuthClientID:     strings.TrimSpace(os.Getenv("MERGERAIL_FORGE_OAUTH_CLIENT_ID")),
		ForgeOAuthClientSecret: strings.TrimSpace(os.Getenv("MERGERAIL_FORGE_OAUTH_CLIENT_SECRET")),
		JWTSecret:              strings.TrimSpace(os.Getenv("MERGERAIL_JWT_SECRET")),
		TrustedOrigins:         envCSV("MERGERAIL_TRUSTED_ORIGINS"),
		TrustedProxies:         parseTrustedProxies(os.Getenv("MERGERAIL_TRUSTED_PROXIES")),
		WebAuthnEnabled:        webAuthnEnabled,
		WebAuthnRPID:           strings.TrimSpace(os.Getenv("MERGERAIL_WEBAUTHN_RP_ID")),
		WebAuthnRPName:         envOrDefault("MERGERAIL_WEBAUTHN_RP_NAME", "MergeRail"),
		WebAuthnRPOrigins:      envCSV("MERGERAIL_WEBAUTHN_RP_ORIGINS"),
		AccessTokenTTLMin:      accessTokenTTLMin,
		RefreshTokenTTLDays:    refreshTokenTTLDays,
		SQLitePath:             envOrDefault("MERGERAIL_SQLITE_PATH", "./data/mergerail.db"),
		GitCacheDir:            strings.TrimSpace(os.Getenv("MERGERAIL_GIT_CACHE_DIR")),
		BootstrapConfig:        strings.TrimSpace(os.Getenv("MERGERAIL_BOOTSTRAP_CONFIG")),
		ConflictResolver:       conflictResolver,
		AutoResolveLockfiles:   autoResolveLockfiles,
		LogLevel:               logLevel,
		WebEnabled:             webEnabled,
		MetricsEnabled:         metricsEnabled,
		UpdateCheckEnabled:     updateCheckEnabled,
		UpdateCleanupEnabled:   updateCleanupEnabled,
		UpdateRepo:             envOrDefault("MERGERAIL_UPDATE_REPO", "GeWuYou/mergerail"),
		UpdateChannel:          strings.ToLower(envOrDefault("MERGERAIL_UPDATE_CHANNEL", "stable")),
		UpdateGitHubToken:      strings.TrimSpace(os.Getenv("MERGERAIL_UPDATE_GITHUB_TOKEN")),
		UpdateExecutorURL:      strings.TrimSpace(os.Getenv("MERGERAIL_UPDATE_EXECUTOR_URL")),
		UpdateExecutorToken:    strings.TrimSpace(os.Getenv("MERGERAIL_UPDATE_EXECUTOR_TOKEN")),
		UpdateExecutorMode:     strings.ToLower(strings.TrimSpace(os.Getenv("MERGERAIL_UPDATE_EXECUTOR_MODE"))),
		UpdateStateDir:         strings.TrimSpace(os.Getenv("MERGERAIL_UPDATE_STATE_DIR")),
	}
	applyDefaultPaths(&cfg)
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func applyDefaultPaths(cfg *Config) {
	if cfg.UpdateStateDir == "" {
		cfg.UpdateStateDir = filepath.Join(filepath.Dir(cfg.SQLitePath), "update")
	}
	if cfg.GitCacheDir == "" {
		cfg.GitCacheDir = filepath.Join(filepath.Dir(cfg.SQLitePath), "git-cache")
	}
	if cfg.UpdateExecutorMode == "" {
		if cfg.UpdateExecutorURL != "" {
			cfg.UpdateExecutorMode = "sidecar"
		} else {
			cfg.UpdateExecutorMode = "disabled"
		}
	}
}

var explicitStatusRepo = regexp.MustCompile(`^[a-zA-Z0-9_.-]+/[a-zA-Z0-9_.-]+$`)

// Validate checks required static deployment settings.
func (c Config) Validate() error {
	if _, err := forge.ParseType(c.ForgeType); err != nil {
		return fmt.Errorf("MERGERAIL_FORGE_TYPE: %w", err)
	}
	if err := validateHTTPURL("MERGERAIL_FORGE_URL", c.ForgeURL, true); err != nil {
		return err
	}
	if c.ForgeToken == "" {
		return errors.New("MERGERAIL_FORGE_TOKEN is required")
	}
	if err := validatePRStatusRepos(c.PRStatusRepos); err != nil {
		return err
	}
	if strings.TrimSpace(c.SQLitePath) == "" {
		return errors.New("MERGERAIL_SQLITE_PATH is required")
	}
	if err := c.validateUpdateSettings(); err != nil {
		return err
	}
	if err := validateHTTPURL("MERGERAIL_PUBLIC_URL", c.PublicURL, false); err != nil {
		return err
	}
	if err := validateHTTPURL("MERGERAIL_FORGE_PUBLIC_URL", c.ForgePublicURL, false); err != nil {
		return err
	}
	if c.AccessTokenTTLMin < domain.MinAccessTokenTTLMin || c.AccessTokenTTLMin > domain.MaxAccessTokenTTLMin {
		return fmt.Errorf("MERGERAIL_ACCESS_TOKEN_TTL_MIN must be in %d..%d: %d",
			domain.MinAccessTokenTTLMin, domain.MaxAccessTokenTTLMin, c.AccessTokenTTLMin)
	}
	if c.RefreshTokenTTLDays < domain.MinRefreshTokenTTLDays || c.RefreshTokenTTLDays > domain.MaxRefreshTokenTTLDays {
		return fmt.Errorf("MERGERAIL_REFRESH_TOKEN_TTL_DAYS must be in %d..%d: %d",
			domain.MinRefreshTokenTTLDays, domain.MaxRefreshTokenTTLDays, c.RefreshTokenTTLDays)
	}
	if _, ok := diagnostics.ParseLevel(c.LogLevel); !ok {
		return fmt.Errorf("MERGERAIL_LOG_LEVEL must be debug, info, warn, or error: %q", c.LogLevel)
	}
	if c.ConflictResolver != "" && c.ConflictResolver != "noop" && c.ConflictResolver != "lockfile" {
		return fmt.Errorf("MERGERAIL_CONFLICT_RESOLVER must be noop or lockfile: %q", c.ConflictResolver)
	}
	if err := validateTrustedProxies(c.TrustedProxies); err != nil {
		return err
	}
	return nil
}

func (c Config) validateUpdateSettings() error {
	if c.UpdateChannel != "stable" && c.UpdateChannel != "beta" {
		return fmt.Errorf("MERGERAIL_UPDATE_CHANNEL must be stable or beta: %q", c.UpdateChannel)
	}
	if c.UpdateExecutorMode != "disabled" && c.UpdateExecutorMode != "sidecar" && c.UpdateExecutorMode != "webhook" {
		return fmt.Errorf("MERGERAIL_UPDATE_EXECUTOR_MODE must be disabled, sidecar, or webhook: %q", c.UpdateExecutorMode)
	}
	return validateHTTPURL("MERGERAIL_UPDATE_EXECUTOR_URL", c.UpdateExecutorURL, false)
}

func validateHTTPURL(envName, raw string, required bool) error {
	if raw == "" {
		if required {
			return fmt.Errorf("%s is required", envName)
		}
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%s must be a valid http(s) URL: %q", envName, raw)
	}
	return nil
}

func validatePRStatusRepos(repos []string) error {
	for _, repo := range repos {
		owner, name, _ := strings.Cut(repo, "/")
		if !explicitStatusRepo.MatchString(repo) || owner == "." || owner == ".." || name == "." || name == ".." {
			return errors.New("MERGERAIL_PR_STATUS_REPOS must contain explicit owner/repo names")
		}
	}
	return nil
}

// LoadBootstrapPolicy reads and validates an optional YAML bootstrap policy file.
func LoadBootstrapPolicy(path string) (*BootstrapPolicy, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(path) //nolint:gosec // G304: reads operator-configured bootstrap policy YAML file
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read bootstrap policy %s: %w", path, err)
	}
	bp := &BootstrapPolicy{
		Global: domain.DefaultGlobalPolicy(),
	}
	if err := yaml.Unmarshal(raw, bp); err != nil {
		return nil, fmt.Errorf("parse bootstrap policy %s: %w", path, err)
	}
	if err := bp.Global.Validate(); err != nil {
		return nil, fmt.Errorf("validate bootstrap global policy: %w", err)
	}
	for _, pool := range bp.Pools {
		if err := pool.Validate(); err != nil {
			return nil, fmt.Errorf("validate bootstrap pool %q: %w", pool.Name, err)
		}
	}
	for _, ro := range bp.Repos {
		if err := ro.Validate(); err != nil {
			return nil, fmt.Errorf("validate bootstrap repo %q: %w", ro.RepoFullName, err)
		}
	}
	return bp, nil
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envBoolOrDefault(key string, fallback bool) (bool, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	switch strings.ToLower(raw) {
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	default:
		return false, fmt.Errorf("%s: invalid boolean value %q", key, raw)
	}
}

func envIntOrDefault(key string, fallback int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%s: invalid integer value %q: %w", key, raw, err)
	}
	return n, nil
}

func parseTrustedProxies(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return []string{"127.0.0.1", "::1"}
	}
	switch strings.ToLower(trimmed) {
	case "none", "off":
		return nil
	}
	parts := strings.Split(trimmed, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func validateTrustedProxies(proxies []string) error {
	for _, entry := range proxies {
		if net.ParseIP(entry) != nil {
			continue
		}
		if _, _, err := net.ParseCIDR(entry); err != nil {
			return fmt.Errorf("MERGERAIL_TRUSTED_PROXIES: invalid IP or CIDR %q", entry)
		}
	}
	return nil
}

func envCSV(key string) []string {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimRight(strings.TrimSpace(p), "/"); s != "" {
			out = append(out, s)
		}
	}
	return out
}
