package railclient

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Supported CLI authentication modes stored in Config.AuthMode.
const (
	AuthModeStaticToken = "static_token"
	AuthModeOAuthCLI    = "oauth_cli"

	proactiveRefreshSkew = 60 * time.Second
)

// Config holds persisted mergerail CLI connection settings.
type Config struct {
	URL             string    `json:"url"`
	AuthMode        string    `json:"auth_mode,omitempty"` // "oauth_cli" | "static_token"
	Token           string    `json:"token,omitempty"`
	AccessToken     string    `json:"access_token,omitempty"`
	AccessExpiresAt time.Time `json:"access_expires_at,omitempty"`
	RefreshToken    string    `json:"refresh_token,omitempty"`
	Username        string    `json:"username,omitempty"`
	Role            string    `json:"role,omitempty"`
	Scopes          []string  `json:"scopes,omitempty"`
}

// EffectiveAuthMode infers the auth mode while remaining backward-compatible with legacy static-token configs.
func (cfg Config) EffectiveAuthMode() string {
	switch strings.ToLower(strings.TrimSpace(cfg.AuthMode)) {
	case AuthModeOAuthCLI:
		return AuthModeOAuthCLI
	case AuthModeStaticToken:
		return AuthModeStaticToken
	default:
		if strings.TrimSpace(cfg.Token) == "" && (strings.TrimSpace(cfg.RefreshToken) != "" || strings.TrimSpace(cfg.AccessToken) != "") {
			return AuthModeOAuthCLI
		}
		return AuthModeStaticToken
	}
}

// DefaultConfigPath returns ~/.config/mergerail/config.json (or XDG_CONFIG_HOME/mergerail/config.json).
func DefaultConfigPath() (string, error) {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "mergerail", "config.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "mergerail", "config.json"), nil
}

// LoadConfigFromPath reads mergerail configuration from path. Missing files return an empty Config without error.
func LoadConfigFromPath(p string) (Config, error) {
	raw, err := os.ReadFile(p) //nolint:gosec // G304: reads local CLI config file path
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse %s: %w", p, err)
	}
	return cfg, nil
}

// LoadConfig reads persisted mergerail configuration. Missing files return an empty Config without error.
func LoadConfig() (Config, error) {
	p, err := DefaultConfigPath()
	if err != nil {
		return Config{}, err
	}
	return LoadConfigFromPath(p)
}

// SaveConfigToPath atomically writes mergerail configuration to path with strict 0600 permissions.
func SaveConfigToPath(p string, cfg Config) error {
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	cfg.URL = strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	cfg.Token = strings.TrimSpace(cfg.Token)
	cfg.AccessToken = strings.TrimSpace(cfg.AccessToken)
	cfg.RefreshToken = strings.TrimSpace(cfg.RefreshToken)
	cfg.AuthMode = strings.TrimSpace(cfg.AuthMode)
	raw, err := json.MarshalIndent(cfg, "", "  ") //nolint:gosec // G117: intentional persistence of CLI credentials into 0600 user config file
	if err != nil {
		return err
	}
	raw = append(raw, '\n')

	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, p); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// SaveConfig writes mergerail configuration atomically with strict 0600 permissions.
func SaveConfig(cfg Config) error {
	p, err := DefaultConfigPath()
	if err != nil {
		return err
	}
	return withConfigLock(p, func() error {
		return SaveConfigToPath(p, cfg)
	})
}

// DeleteConfigAtPath removes the persisted mergerail configuration file at path.
func DeleteConfigAtPath(p string) error {
	err := os.Remove(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// DeleteConfig removes the persisted mergerail configuration file.
func DeleteConfig() error {
	p, err := DefaultConfigPath()
	if err != nil {
		return err
	}
	return withConfigLock(p, func() error {
		return DeleteConfigAtPath(p)
	})
}

// ResolveConnection resolves baseURL and token in priority order: explicit args > env > config file.
func ResolveConnection(flagURL, flagToken string) (string, string, error) {
	cfg, _ := LoadConfig()
	baseURL := firstNonEmpty(flagURL, os.Getenv("MERGERAIL_URL"), cfg.URL)
	cfgTok := cfg.Token
	if cfgTok == "" && cfg.EffectiveAuthMode() == AuthModeOAuthCLI {
		cfgTok = cfg.AccessToken
	}
	token := firstNonEmpty(flagToken, os.Getenv("MERGERAIL_TOKEN"), cfgTok)
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	token = strings.TrimSpace(token)
	if baseURL == "" {
		return "", "", fmt.Errorf("MergeRail server URL is not configured (set --url, MERGERAIL_URL, or run `mergerail auth login`)")
	}
	return baseURL, token, nil
}

// ResolveClient resolves a ready-to-use Client in priority order: explicit args > env > config file.
// When backed by an oauth_cli config, the returned client transparently auto-refreshes tokens under a file lock.
func ResolveClient(flagURL, flagToken string) (*Client, error) {
	cfgPath, pathErr := DefaultConfigPath()
	var cfg Config
	if pathErr == nil {
		cfg, _ = LoadConfigFromPath(cfgPath)
	}
	baseURL := strings.TrimRight(firstNonEmpty(flagURL, os.Getenv("MERGERAIL_URL"), cfg.URL), "/")
	if baseURL == "" {
		return nil, fmt.Errorf("MergeRail server URL is not configured (set --url, MERGERAIL_URL, or run `mergerail auth login`)")
	}
	// Explicit --token or MERGERAIL_TOKEN always uses static token mode without mutating config.json.
	if explicitTok := firstNonEmpty(flagToken, os.Getenv("MERGERAIL_TOKEN")); explicitTok != "" {
		return New(baseURL, explicitTok, nil), nil
	}
	if cfg.EffectiveAuthMode() == AuthModeOAuthCLI {
		// Only reuse saved OAuth CLI session if targeting the same server URL.
		if cfg.URL == "" || strings.EqualFold(strings.TrimRight(strings.TrimSpace(cfg.URL), "/"), baseURL) {
			cfg.URL = baseURL
			cfg.AuthMode = AuthModeOAuthCLI
			return NewWithConfig(cfg, cfgPath, nil), nil
		}
		return New(baseURL, "", nil), nil
	}
	return New(baseURL, cfg.Token, nil), nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
