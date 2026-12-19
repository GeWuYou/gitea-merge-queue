package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/GeWuYou/gitea-merge-queue/internal/domain"
	"go.yaml.in/yaml/v3"
)

// Config holds static deployment configuration loaded from environment variables.
// Secrets are never exposed through APIs or default values.
type Config struct {
	HTTPAddr                string
	GiteaURL                string
	GiteaPublicURL          string
	GiteaToken              string
	WebhookSecret           string
	AdminToken              string
	PublicURL               string
	GiteaOAuthClientID      string
	GiteaOAuthClientSecret  string
	JWTSecret               string
	TrustedOrigins          []string
	AccessTokenTTLMin       int
	RefreshTokenTTLDays     int
	SQLitePath              string
	GitCacheDir             string
	BootstrapConfig         string
	LogLevel                string
	WebEnabled              bool
	MetricsEnabled          bool
	UpdateCheckEnabled      bool
	UpdateRepo              string
	UpdateChannel           string
	UpdateGitHubToken       string
	UpdateExecutorURL       string
	UpdateExecutorToken     string
	UpdateExecutorMode      string
	UpdateStateDir          string
}

// BootstrapPolicy describes optional YAML policy seeded on initial database boot.
type BootstrapPolicy struct {
	Global domain.GlobalPolicy   `yaml:"global"`
	Pools  []domain.RunnerPool   `yaml:"pools"`
	Repos  []domain.RepoOverride `yaml:"repos"`
}

// Load parses and validates static deployment configuration from environment variables.
func Load() (Config, error) {
	giteaURL := strings.TrimRight(strings.TrimSpace(os.Getenv("MQ_GITEA_URL")), "/")
	giteaPublicURL := strings.TrimRight(strings.TrimSpace(os.Getenv("MQ_GITEA_PUBLIC_URL")), "/")
	if giteaPublicURL == "" {
		giteaPublicURL = giteaURL
	}
	publicURL := strings.TrimRight(strings.TrimSpace(os.Getenv("MQ_PUBLIC_URL")), "/")
	cfg := Config{
		HTTPAddr:               envOrDefault("MQ_HTTP_ADDR", ":8090"),
		GiteaURL:               giteaURL,
		GiteaPublicURL:         giteaPublicURL,
		GiteaToken:             strings.TrimSpace(os.Getenv("MQ_GITEA_TOKEN")),
		WebhookSecret:          strings.TrimSpace(os.Getenv("MQ_WEBHOOK_SECRET")),
		AdminToken:             strings.TrimSpace(os.Getenv("MQ_ADMIN_TOKEN")),
		PublicURL:              publicURL,
		GiteaOAuthClientID:     strings.TrimSpace(os.Getenv("MQ_GITEA_OAUTH_CLIENT_ID")),
		GiteaOAuthClientSecret: strings.TrimSpace(os.Getenv("MQ_GITEA_OAUTH_CLIENT_SECRET")),
		JWTSecret:              strings.TrimSpace(os.Getenv("MQ_JWT_SECRET")),
		TrustedOrigins:         envCSV("MQ_TRUSTED_ORIGINS"),
		AccessTokenTTLMin:      envIntOrDefault("MQ_ACCESS_TOKEN_TTL_MIN", 15),
		RefreshTokenTTLDays:    envIntOrDefault("MQ_REFRESH_TOKEN_TTL_DAYS", 7),
		SQLitePath:             envOrDefault("MQ_SQLITE_PATH", "./data/mergequeue.db"),
		GitCacheDir:            strings.TrimSpace(os.Getenv("MQ_GIT_CACHE_DIR")),
		BootstrapConfig:        strings.TrimSpace(os.Getenv("MQ_BOOTSTRAP_CONFIG")),
		LogLevel:               envOrDefault("MQ_LOG_LEVEL", "info"),
		WebEnabled:             envBoolOrDefault("MQ_WEB_ENABLED", true),
		MetricsEnabled:         envBoolOrDefault("MQ_METRICS_ENABLED", true),
		UpdateCheckEnabled:     envBoolOrDefault("MQ_UPDATE_CHECK_ENABLED", true),
		UpdateRepo:             envOrDefault("MQ_UPDATE_REPO", "GeWuYou/gitea-merge-queue"),
		UpdateChannel:          strings.ToLower(envOrDefault("MQ_UPDATE_CHANNEL", "stable")),
		UpdateGitHubToken:      strings.TrimSpace(os.Getenv("MQ_UPDATE_GITHUB_TOKEN")),
		UpdateExecutorURL:      strings.TrimSpace(os.Getenv("MQ_UPDATE_EXECUTOR_URL")),
		UpdateExecutorToken:    strings.TrimSpace(os.Getenv("MQ_UPDATE_EXECUTOR_TOKEN")),
		UpdateExecutorMode:     strings.ToLower(strings.TrimSpace(os.Getenv("MQ_UPDATE_EXECUTOR_MODE"))),
		UpdateStateDir:         strings.TrimSpace(os.Getenv("MQ_UPDATE_STATE_DIR")),
	}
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
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Validate checks required static deployment settings.
func (c Config) Validate() error {
	if c.GiteaURL == "" {
		return errors.New("MQ_GITEA_URL is required")
	}
	parsed, err := url.Parse(c.GiteaURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("MQ_GITEA_URL must be a valid http(s) URL: %q", c.GiteaURL)
	}
	if c.GiteaToken == "" {
		return errors.New("MQ_GITEA_TOKEN is required")
	}
	if strings.TrimSpace(c.SQLitePath) == "" {
		return errors.New("MQ_SQLITE_PATH is required")
	}
	if c.UpdateChannel != "stable" && c.UpdateChannel != "beta" {
		return fmt.Errorf("MQ_UPDATE_CHANNEL must be stable or beta: %q", c.UpdateChannel)
	}
	if c.UpdateExecutorMode != "disabled" && c.UpdateExecutorMode != "sidecar" && c.UpdateExecutorMode != "webhook" {
		return fmt.Errorf("MQ_UPDATE_EXECUTOR_MODE must be disabled, sidecar, or webhook: %q", c.UpdateExecutorMode)
	}
	if c.UpdateExecutorURL != "" {
		u, err := url.Parse(c.UpdateExecutorURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("MQ_UPDATE_EXECUTOR_URL must be a valid http(s) URL: %q", c.UpdateExecutorURL)
		}
	}
	if c.PublicURL != "" {
		u, err := url.Parse(c.PublicURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("MQ_PUBLIC_URL must be a valid http(s) URL: %q", c.PublicURL)
		}
	}
	if c.GiteaPublicURL != "" {
		u, err := url.Parse(c.GiteaPublicURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("MQ_GITEA_PUBLIC_URL must be a valid http(s) URL: %q", c.GiteaPublicURL)
		}
	}
	if c.AccessTokenTTLMin < 1 || c.AccessTokenTTLMin > 1440 {
		return fmt.Errorf("MQ_ACCESS_TOKEN_TTL_MIN must be in 1..1440: %d", c.AccessTokenTTLMin)
	}
	if c.RefreshTokenTTLDays < 1 || c.RefreshTokenTTLDays > 90 {
		return fmt.Errorf("MQ_REFRESH_TOKEN_TTL_DAYS must be in 1..90: %d", c.RefreshTokenTTLDays)
	}
	return nil
}

// LoadBootstrapPolicy reads and validates an optional YAML bootstrap policy file.
func LoadBootstrapPolicy(path string) (*BootstrapPolicy, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(path)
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

func envBoolOrDefault(key string, fallback bool) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	if v == "" {
		return fallback
	}
	return v == "1" || v == "true" || v == "yes" || v == "on"
}

func envIntOrDefault(key string, fallback int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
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
