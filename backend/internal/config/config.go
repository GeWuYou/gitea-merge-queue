package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/GeWuYou/gitea-merge-queue/internal/domain"
	"go.yaml.in/yaml/v3"
)

// Config holds static deployment configuration loaded from environment variables.
// Secrets are never exposed through APIs or default values.
type Config struct {
	HTTPAddr        string
	GiteaURL        string
	GiteaToken      string
	WebhookSecret   string
	AdminToken      string
	SQLitePath      string
	BootstrapConfig string
	LogLevel        string
	WebEnabled      bool
}

// BootstrapPolicy describes optional YAML policy seeded on initial database boot.
type BootstrapPolicy struct {
	Global domain.GlobalPolicy   `yaml:"global"`
	Pools  []domain.RunnerPool   `yaml:"pools"`
	Repos  []domain.RepoOverride `yaml:"repos"`
}

// Load parses and validates static deployment configuration from environment variables.
func Load() (Config, error) {
	cfg := Config{
		HTTPAddr:        envOrDefault("MQ_HTTP_ADDR", ":8090"),
		GiteaURL:        strings.TrimRight(strings.TrimSpace(os.Getenv("MQ_GITEA_URL")), "/"),
		GiteaToken:      strings.TrimSpace(os.Getenv("MQ_GITEA_TOKEN")),
		WebhookSecret:   strings.TrimSpace(os.Getenv("MQ_WEBHOOK_SECRET")),
		AdminToken:      strings.TrimSpace(os.Getenv("MQ_ADMIN_TOKEN")),
		SQLitePath:      envOrDefault("MQ_SQLITE_PATH", "./data/mergequeue.db"),
		BootstrapConfig: strings.TrimSpace(os.Getenv("MQ_BOOTSTRAP_CONFIG")),
		LogLevel:        envOrDefault("MQ_LOG_LEVEL", "info"),
		WebEnabled:      envBoolOrDefault("MQ_WEB_ENABLED", true),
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
