package railclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
)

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

// APIError represents an HTTP error returned by the MergeRail REST API.
type APIError struct {
	StatusCode int
	Code       string
	Message    string
	RequestID  string
}

func (e *APIError) Error() string {
	if e.Code != "" && e.Message != "" {
		return fmt.Sprintf("HTTP %d (%s): %s", e.StatusCode, e.Code, e.Message)
	}
	if e.Message != "" {
		return fmt.Sprintf("HTTP %d: %s", e.StatusCode, e.Message)
	}
	return fmt.Sprintf("HTTP %d", e.StatusCode)
}

// Client is a typed stdlib HTTP client for the MergeRail REST API.
type Client struct {
	baseURL    string
	httpClient *http.Client

	mu              sync.Mutex
	refreshMu       sync.Mutex
	authMode        string
	token           string
	accessToken     string
	accessExpiresAt time.Time
	refreshToken    string
	configPath      string
	now             func() time.Time
}

// New constructs a Client targeting baseURL with an optional static Bearer token.
func New(baseURL, token string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{
		baseURL:    strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		httpClient: httpClient,
		authMode:   AuthModeStaticToken,
		token:      strings.TrimSpace(token),
		now:        func() time.Time { return time.Now().UTC() },
	}
}

// NewWithConfig constructs a Client from a persisted Config (supporting oauth_cli auto-refresh).
func NewWithConfig(cfg Config, configPath string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	mode := cfg.EffectiveAuthMode()
	return &Client{
		baseURL:         strings.TrimRight(strings.TrimSpace(cfg.URL), "/"),
		httpClient:      httpClient,
		authMode:        mode,
		token:           strings.TrimSpace(cfg.Token),
		accessToken:     strings.TrimSpace(cfg.AccessToken),
		accessExpiresAt: cfg.AccessExpiresAt,
		refreshToken:    strings.TrimSpace(cfg.RefreshToken),
		configPath:      strings.TrimSpace(configPath),
		now:             func() time.Time { return time.Now().UTC() },
	}
}

// BaseURL returns the configured server base URL.
func (c *Client) BaseURL() string {
	return c.baseURL
}

// AuthMode returns the active client auth mode ("oauth_cli" or "static_token").
func (c *Client) AuthMode() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.authMode
}

// PolicyPatch describes partial updates applied to GlobalPolicy via read-modify-write CAS.
type PolicyPatch struct {
	Enabled                *bool
	DryRun                 *bool
	EnrollmentMode         *string
	MergeMethod            *string
	UpdateStyle            *string
	DeleteBranchAfterMerge *string
	OnActivePush           *string
	CancelSupersededMainCI *bool
	CancelQueuedPRCI       *bool
	BatchEnabled           *bool
	BatchMaxSize           *int
	BatchMinWaitSec        *int
	BatchFallbackStrategy  *string
	BatchCommitStyle       *string
	RepoAllowlist          *[]string
	RepoDenylist           *[]string
}

// RepoOverridePatch describes partial updates applied to a repository policy override.
type RepoOverridePatch struct {
	Paused                  *bool
	DryRun                  *bool
	EnrollmentMode          *string
	MergeMethod             *string
	UpdateStyle             *string
	DeleteBranchAfterMerge  *string
	RequiredChecksMode      *string
	ExplicitRequiredChecks  *[]string
	OnActivePush            *string
	CITimeoutMin            *int
	CancelSupersededMainCI  *bool
	CancelQueuedPRCI        *bool
	SupersededMainWorkflows *[]string
	BatchEnabled            *bool
	BatchMaxSize            *int
	BatchMinWaitSec         *int
	BatchFallbackStrategy   *string
	BatchCommitStyle        *string
}

func (c *Client) Health(ctx context.Context) (generated.HealthResponse, error) {
	var out generated.HealthResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/health", nil, &out)
	return out, err
}

func (c *Client) AuthStatus(ctx context.Context) (generated.AuthStatusResponse, error) {
	var out generated.AuthStatusResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/auth/me", nil, &out)
	return out, err
}

func (c *Client) Logout(ctx context.Context) (generated.ActionResult, error) {
	var out generated.ActionResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/auth/logout", nil, &out)
	return out, err
}

func (c *Client) CLIAuthStart(ctx context.Context, req generated.CLIAuthStartRequest) (generated.CLIAuthStartResponse, error) {
	var out generated.CLIAuthStartResponse
	err := c.doJSONNoAuth(ctx, http.MethodPost, "/api/v1/auth/cli/start", req, &out)
	return out, err
}

func (c *Client) CLIAuthExchange(ctx context.Context, req generated.CLIAuthExchangeRequest) (generated.CLITokenResponse, error) {
	var out generated.CLITokenResponse
	err := c.doJSONNoAuth(ctx, http.MethodPost, "/api/v1/auth/cli/exchange", req, &out)
	return out, err
}

func (c *Client) CLIAuthPoll(ctx context.Context, req generated.CLIAuthPollRequest) (generated.CLIAuthPollResponse, error) {
	var out generated.CLIAuthPollResponse
	err := c.doJSONNoAuth(ctx, http.MethodPost, "/api/v1/auth/cli/poll", req, &out)
	return out, err
}

func (c *Client) CLIAuthRefresh(ctx context.Context, refreshToken string) (generated.CLITokenResponse, error) {
	var out generated.CLITokenResponse
	err := c.doJSONNoAuth(ctx, http.MethodPost, "/api/v1/auth/cli/refresh", generated.CLIRefreshRequest{
		RefreshToken: strings.TrimSpace(refreshToken),
	}, &out)
	return out, err
}

func (c *Client) DiagnosticBrief(ctx context.Context, window, repo string) (generated.DiagnosticBriefResponse, error) {
	q := url.Values{}
	if strings.TrimSpace(window) != "" {
		q.Set("window", strings.TrimSpace(window))
	}
	if strings.TrimSpace(repo) != "" {
		q.Set("repo", strings.TrimSpace(repo))
	}
	var out generated.DiagnosticBriefResponse
	err := c.doJSON(ctx, http.MethodGet, withQuery("/api/v1/diagnostics/brief", q), nil, &out)
	return out, err
}

func (c *Client) Overview(ctx context.Context) (generated.OverviewResponse, error) {
	var out generated.OverviewResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/overview", nil, &out)
	return out, err
}

func (c *Client) Analytics(ctx context.Context, window, repo string) (generated.AnalyticsResponse, error) {
	q := url.Values{}
	if strings.TrimSpace(window) != "" {
		q.Set("window", strings.TrimSpace(window))
	}
	if strings.TrimSpace(repo) != "" {
		q.Set("repo", strings.TrimSpace(repo))
	}
	var out generated.AnalyticsResponse
	err := c.doJSON(ctx, http.MethodGet, withQuery("/api/v1/analytics", q), nil, &out)
	return out, err
}

func (c *Client) ListQueues(ctx context.Context) (generated.QueueListResponse, error) {
	var out generated.QueueListResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/queues", nil, &out)
	return out, err
}

func (c *Client) GetRepoQueue(ctx context.Context, owner, repo string) (generated.RepoQueueView, error) {
	var out generated.RepoQueueView
	p := fmt.Sprintf("/api/v1/queues/%s/%s", url.PathEscape(owner), url.PathEscape(repo))
	err := c.doJSON(ctx, http.MethodGet, p, nil, &out)
	return out, err
}

func (c *Client) QueueItemDiagnostics(ctx context.Context, owner, repo string, pr int, attemptID int64) (generated.QueueItemDiagnostics, error) {
	var out generated.QueueItemDiagnostics
	path := fmt.Sprintf("/api/v1/queues/%s/%s/items/%d/diagnostics", url.PathEscape(owner), url.PathEscape(repo), pr)
	query := url.Values{}
	if attemptID > 0 {
		query.Set("attempt_id", strconv.FormatInt(attemptID, 10))
	}
	err := c.doJSON(ctx, http.MethodGet, withQuery(path, query), nil, &out)
	return out, err
}

func (c *Client) ListQueueHistory(ctx context.Context, repo, state string, limit, offset int) (generated.QueueHistoryResponse, error) {
	q := url.Values{}
	if strings.TrimSpace(repo) != "" {
		q.Set("repo", strings.TrimSpace(repo))
	}
	if strings.TrimSpace(state) != "" {
		q.Set("state", strings.TrimSpace(state))
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if offset > 0 {
		q.Set("offset", strconv.Itoa(offset))
	}
	var out generated.QueueHistoryResponse
	err := c.doJSON(ctx, http.MethodGet, withQuery("/api/v1/queues/history", q), nil, &out)
	return out, err
}

func (c *Client) ReconcileAll(ctx context.Context) (generated.ActionResult, error) {
	var out generated.ActionResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/queues/reconcile-all", nil, &out)
	return out, err
}

func (c *Client) ReconcileRepo(ctx context.Context, owner, repo string) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/queues/%s/%s/reconcile", url.PathEscape(owner), url.PathEscape(repo))
	err := c.doJSON(ctx, http.MethodPost, p, nil, &out)
	return out, err
}

func (c *Client) PauseRepo(ctx context.Context, owner, repo string) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/queues/%s/%s/pause", url.PathEscape(owner), url.PathEscape(repo))
	err := c.doJSON(ctx, http.MethodPost, p, nil, &out)
	return out, err
}

func (c *Client) ResumeRepo(ctx context.Context, owner, repo string) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/queues/%s/%s/resume", url.PathEscape(owner), url.PathEscape(repo))
	err := c.doJSON(ctx, http.MethodPost, p, nil, &out)
	return out, err
}

func (c *Client) AbortRepoBatch(ctx context.Context, owner, repo string) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/queues/%s/%s/batch/abort", url.PathEscape(owner), url.PathEscape(repo))
	err := c.doJSON(ctx, http.MethodPost, p, nil, &out)
	return out, err
}

func (c *Client) RetryPR(ctx context.Context, owner, repo string, pr int) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/queues/%s/%s/items/%d/retry", url.PathEscape(owner), url.PathEscape(repo), pr)
	err := c.doJSON(ctx, http.MethodPost, p, nil, &out)
	return out, err
}

func (c *Client) PromotePR(ctx context.Context, owner, repo string, pr int) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/queues/%s/%s/items/%d/promote", url.PathEscape(owner), url.PathEscape(repo), pr)
	err := c.doJSON(ctx, http.MethodPost, p, nil, &out)
	return out, err
}

func (c *Client) EjectPR(ctx context.Context, owner, repo string, pr int, reason string) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/queues/%s/%s/items/%d/eject", url.PathEscape(owner), url.PathEscape(repo), pr)
	var body any
	if strings.TrimSpace(reason) != "" {
		r := strings.TrimSpace(reason)
		body = generated.EjectRequest{Reason: &r}
	}
	err := c.doJSON(ctx, http.MethodPost, p, body, &out)
	return out, err
}

func (c *Client) ListRepos(ctx context.Context) (generated.RepoDiagnosticsListResponse, error) {
	var out generated.RepoDiagnosticsListResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/repos", nil, &out)
	return out, err
}

func (c *Client) ListAvailableRepos(ctx context.Context, query string) (generated.AvailableReposResponse, error) {
	q := url.Values{}
	if strings.TrimSpace(query) != "" {
		q.Set("q", strings.TrimSpace(query))
	}
	var out generated.AvailableReposResponse
	err := c.doJSON(ctx, http.MethodGet, withQuery("/api/v1/repos/available", q), nil, &out)
	return out, err
}

func (c *Client) LinkRepo(ctx context.Context, owner, repo string, req generated.LinkRepoRequest) (generated.LinkRepoResponse, error) {
	var out generated.LinkRepoResponse
	p := fmt.Sprintf("/api/v1/repos/%s/%s/link", url.PathEscape(owner), url.PathEscape(repo))
	err := c.doJSON(ctx, http.MethodPost, p, req, &out)
	return out, err
}

func (c *Client) UnlinkRepo(ctx context.Context, owner, repo string) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/repos/%s/%s/link", url.PathEscape(owner), url.PathEscape(repo))
	err := c.doJSON(ctx, http.MethodDelete, p, nil, &out)
	return out, err
}

func (c *Client) SyncRepoLabels(ctx context.Context, owner, repo string) (generated.SyncLabelsResponse, error) {
	var out generated.SyncLabelsResponse
	p := fmt.Sprintf("/api/v1/repos/%s/%s/sync-labels", url.PathEscape(owner), url.PathEscape(repo))
	err := c.doJSON(ctx, http.MethodPost, p, nil, &out)
	return out, err
}

func (c *Client) EnableRepoBatchPrerequisites(ctx context.Context, owner, repo string) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/repos/%s/%s/enable-batch-prerequisites", url.PathEscape(owner), url.PathEscape(repo))
	err := c.doJSON(ctx, http.MethodPost, p, nil, &out)
	return out, err
}

func (c *Client) GetGlobalPolicy(ctx context.Context) (generated.GlobalPolicy, error) {
	var out generated.GlobalPolicy
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/policies/global", nil, &out)
	return out, err
}

func (c *Client) UpdateGlobalPolicy(ctx context.Context, gp generated.GlobalPolicy) (generated.GlobalPolicy, error) {
	var out generated.GlobalPolicy
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/policies/global", gp, &out)
	return out, err
}

// PatchGlobalPolicy fetches the current GlobalPolicy, applies non-nil fields from patch,
// and saves with automatic CAS retry on HTTP 409 version conflicts.
func (c *Client) PatchGlobalPolicy(ctx context.Context, patch PolicyPatch) (generated.GlobalPolicy, error) {
	for attempt := range 3 {
		cur, err := c.GetGlobalPolicy(ctx)
		if err != nil {
			return generated.GlobalPolicy{}, err
		}
		if patch.Enabled != nil {
			cur.Enabled = *patch.Enabled
		}
		if patch.DryRun != nil {
			cur.DryRun = *patch.DryRun
		}
		if patch.EnrollmentMode != nil {
			cur.EnrollmentMode = generated.EnrollmentMode(*patch.EnrollmentMode)
		}
		if patch.MergeMethod != nil {
			cur.MergeMethod = generated.GlobalPolicyMergeMethod(*patch.MergeMethod)
		}
		if patch.UpdateStyle != nil {
			cur.UpdateStyle = generated.GlobalPolicyUpdateStyle(*patch.UpdateStyle)
		}
		if patch.DeleteBranchAfterMerge != nil {
			cur.DeleteBranchAfterMerge = generated.GlobalPolicyDeleteBranchAfterMerge(*patch.DeleteBranchAfterMerge)
		}
		if patch.OnActivePush != nil {
			cur.OnActivePush = generated.GlobalPolicyOnActivePush(*patch.OnActivePush)
		}
		if patch.CancelSupersededMainCI != nil {
			cur.CancelSupersededMainCi = *patch.CancelSupersededMainCI
		}
		if patch.CancelQueuedPRCI != nil {
			v := *patch.CancelQueuedPRCI
			cur.CancelQueuedPrCi = &v
		}
		if patch.BatchEnabled != nil {
			v := *patch.BatchEnabled
			cur.BatchEnabled = &v
		}
		if patch.BatchMaxSize != nil {
			v := *patch.BatchMaxSize
			cur.BatchMaxSize = &v
		}
		if patch.BatchMinWaitSec != nil {
			v := *patch.BatchMinWaitSec
			cur.BatchMinWaitSec = &v
		}
		if patch.BatchFallbackStrategy != nil {
			v := generated.GlobalPolicyBatchFallbackStrategy(*patch.BatchFallbackStrategy)
			cur.BatchFallbackStrategy = &v
		}
		if patch.BatchCommitStyle != nil {
			v := generated.GlobalPolicyBatchCommitStyle(*patch.BatchCommitStyle)
			cur.BatchCommitStyle = &v
		}
		if patch.RepoAllowlist != nil {
			cur.RepoAllowlist = append([]string(nil), (*patch.RepoAllowlist)...)
		}
		if patch.RepoDenylist != nil {
			cur.RepoDenylist = append([]string(nil), (*patch.RepoDenylist)...)
		}
		saved, err := c.UpdateGlobalPolicy(ctx, cur)
		if err == nil {
			return saved, nil
		}
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusConflict && attempt < 2 {
			continue
		}
		return generated.GlobalPolicy{}, err
	}
	return generated.GlobalPolicy{}, fmt.Errorf("policy update conflict after retries")
}

func (c *Client) ListRunnerPools(ctx context.Context) (generated.RunnerPoolListResponse, error) {
	var out generated.RunnerPoolListResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/policies/pools", nil, &out)
	return out, err
}

func (c *Client) UpsertRunnerPool(ctx context.Context, name string, req generated.RunnerPool) (generated.RunnerPool, error) {
	var out generated.RunnerPool
	p := fmt.Sprintf("/api/v1/policies/pools/%s", url.PathEscape(name))
	err := c.doJSON(ctx, http.MethodPut, p, req, &out)
	return out, err
}

func (c *Client) DeleteRunnerPool(ctx context.Context, name string) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/policies/pools/%s", url.PathEscape(name))
	err := c.doJSON(ctx, http.MethodDelete, p, nil, &out)
	return out, err
}

func (c *Client) ListRepoOverrides(ctx context.Context) (generated.RepoOverrideListResponse, error) {
	var out generated.RepoOverrideListResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/policies/repos", nil, &out)
	return out, err
}

func (c *Client) UpsertRepoOverride(ctx context.Context, owner, repo string, ov generated.RepoOverride) (generated.RepoOverride, error) {
	var out generated.RepoOverride
	ov.RepoFullName = owner + "/" + repo
	p := fmt.Sprintf("/api/v1/policies/repos/%s/%s", url.PathEscape(owner), url.PathEscape(repo))
	err := c.doJSON(ctx, http.MethodPut, p, ov, &out)
	return out, err
}

// PatchRepoOverride merges non-nil fields onto any existing repository override and persists via PUT.
func (c *Client) PatchRepoOverride(ctx context.Context, owner, repo string, patch RepoOverridePatch) (generated.RepoOverride, error) {
	fullName := owner + "/" + repo
	cur := generated.RepoOverride{RepoFullName: fullName}
	if list, err := c.ListRepoOverrides(ctx); err == nil {
		for _, item := range list.Overrides {
			if strings.EqualFold(item.RepoFullName, fullName) {
				cur = item
				break
			}
		}
	}
	cur.RepoFullName = fullName
	if patch.Paused != nil {
		cur.Paused = *patch.Paused
	}
	if patch.DryRun != nil {
		v := *patch.DryRun
		cur.DryRun = &v
	}
	if patch.EnrollmentMode != nil {
		v := *patch.EnrollmentMode
		cur.EnrollmentMode = &v
	}
	if patch.MergeMethod != nil {
		v := *patch.MergeMethod
		cur.MergeMethod = &v
	}
	if patch.UpdateStyle != nil {
		v := *patch.UpdateStyle
		cur.UpdateStyle = &v
	}
	if patch.DeleteBranchAfterMerge != nil {
		v := *patch.DeleteBranchAfterMerge
		cur.DeleteBranchAfterMerge = &v
	}
	if patch.RequiredChecksMode != nil {
		v := *patch.RequiredChecksMode
		cur.RequiredChecksMode = &v
	}
	if patch.ExplicitRequiredChecks != nil {
		cp := append([]string(nil), (*patch.ExplicitRequiredChecks)...)
		cur.ExplicitRequiredChecks = &cp
	}
	if patch.OnActivePush != nil {
		v := *patch.OnActivePush
		cur.OnActivePush = &v
	}
	if patch.CITimeoutMin != nil {
		v := *patch.CITimeoutMin
		cur.CiTimeoutMin = &v
	}
	if patch.CancelSupersededMainCI != nil {
		v := *patch.CancelSupersededMainCI
		cur.CancelSupersededMainCi = &v
	}
	if patch.CancelQueuedPRCI != nil {
		v := *patch.CancelQueuedPRCI
		cur.CancelQueuedPrCi = &v
	}
	if patch.SupersededMainWorkflows != nil {
		cp := append([]string(nil), (*patch.SupersededMainWorkflows)...)
		cur.SupersededMainWorkflows = &cp
	}
	if patch.BatchEnabled != nil {
		v := *patch.BatchEnabled
		cur.BatchEnabled = &v
	}
	if patch.BatchMaxSize != nil {
		v := *patch.BatchMaxSize
		cur.BatchMaxSize = &v
	}
	if patch.BatchMinWaitSec != nil {
		v := *patch.BatchMinWaitSec
		cur.BatchMinWaitSec = &v
	}
	if patch.BatchFallbackStrategy != nil {
		v := *patch.BatchFallbackStrategy
		cur.BatchFallbackStrategy = &v
	}
	if patch.BatchCommitStyle != nil {
		v := *patch.BatchCommitStyle
		cur.BatchCommitStyle = &v
	}
	return c.UpsertRepoOverride(ctx, owner, repo, cur)
}

func (c *Client) DeleteRepoOverride(ctx context.Context, owner, repo string) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/policies/repos/%s/%s", url.PathEscape(owner), url.PathEscape(repo))
	err := c.doJSON(ctx, http.MethodDelete, p, nil, &out)
	return out, err
}

func (c *Client) ListPasskeys(ctx context.Context) (generated.PasskeyListResponse, error) {
	var out generated.PasskeyListResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/auth/passkeys", nil, &out)
	return out, err
}

func (c *Client) DeletePasskey(ctx context.Context, id int) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/auth/passkeys/%d", id)
	err := c.doJSON(ctx, http.MethodDelete, p, nil, &out)
	return out, err
}

func (c *Client) ListEvents(ctx context.Context, repo, kind string, pr, limit, offset int) (generated.AuditEventListResponse, error) {
	q := url.Values{}
	if strings.TrimSpace(repo) != "" {
		q.Set("repo", strings.TrimSpace(repo))
	}
	if strings.TrimSpace(kind) != "" {
		q.Set("kind", strings.TrimSpace(kind))
	}
	if pr > 0 {
		q.Set("pr", strconv.Itoa(pr))
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if offset > 0 {
		q.Set("offset", strconv.Itoa(offset))
	}
	var out generated.AuditEventListResponse
	err := c.doJSON(ctx, http.MethodGet, withQuery("/api/v1/events", q), nil, &out)
	return out, err
}

func (c *Client) ListAPITokens(ctx context.Context) (generated.APITokenListResponse, error) {
	var out generated.APITokenListResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/auth/tokens", nil, &out)
	return out, err
}

func (c *Client) CreateAPIToken(ctx context.Context, req generated.CreateAPITokenRequest) (generated.CreateAPITokenResponse, error) {
	var out generated.CreateAPITokenResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/auth/tokens", req, &out)
	return out, err
}

func (c *Client) RevokeAPIToken(ctx context.Context, id int) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/auth/tokens/%d", id)
	err := c.doJSON(ctx, http.MethodDelete, p, nil, &out)
	return out, err
}

func (c *Client) doJSON(ctx context.Context, method, path string, reqBody any, out any) error {
	var payload []byte
	if reqBody != nil {
		var err error
		payload, err = json.Marshal(reqBody)
		if err != nil {
			return err
		}
	}

	// Proactive refresh before expiry when running in oauth_cli mode.
	if c.needsProactiveRefresh() {
		if _, err := c.refreshCLISession(ctx, ""); err != nil {
			// If our current token is already expired or missing, surface the refresh error immediately.
			if c.isAccessTokenMissingOrExpired() {
				return err
			}
		}
	}

	bearer := c.currentBearerToken()
	err := c.sendJSON(ctx, method, path, payload, bearer, out)
	if err == nil {
		return nil
	}

	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusUnauthorized && c.canRefreshCLI() {
		refreshed, rErr := c.refreshCLISession(ctx, bearer)
		if rErr != nil {
			return rErr
		}
		if refreshed {
			return c.sendJSON(ctx, method, path, payload, c.currentBearerToken(), out)
		}
	}
	return err
}

func (c *Client) doJSONNoAuth(ctx context.Context, method, path string, reqBody any, out any) error {
	var payload []byte
	if reqBody != nil {
		var err error
		payload, err = json.Marshal(reqBody)
		if err != nil {
			return err
		}
	}
	return c.sendJSON(ctx, method, path, payload, "", out)
}

func (c *Client) sendJSON(ctx context.Context, method, path string, payload []byte, bearer string, out any) error {
	var bodyReader io.Reader
	if payload != nil {
		bodyReader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var er generated.ErrorResponse
		if json.Unmarshal(raw, &er) == nil && (er.Code != "" || er.Message != "") {
			reqID := ""
			if er.RequestID != nil {
				reqID = *er.RequestID
			}
			return &APIError{
				StatusCode: resp.StatusCode,
				Code:       er.Code,
				Message:    er.Message,
				RequestID:  reqID,
			}
		}
		msg := strings.TrimSpace(string(raw))
		if len(msg) > 240 {
			msg = msg[:240]
		}
		return &APIError{
			StatusCode: resp.StatusCode,
			Message:    msg,
		}
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode response %s %s: %w", method, path, err)
		}
	}
	return nil
}

func (c *Client) currentBearerToken() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.authMode == AuthModeOAuthCLI {
		return c.accessToken
	}
	return c.token
}

func (c *Client) canRefreshCLI() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.authMode == AuthModeOAuthCLI && (c.refreshToken != "" || c.configPath != "")
}

func (c *Client) needsProactiveRefresh() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.authMode != AuthModeOAuthCLI {
		return false
	}
	if c.refreshToken == "" && c.configPath == "" {
		return false
	}
	if c.accessToken == "" {
		return true
	}
	if !c.accessExpiresAt.IsZero() && !c.now().Add(proactiveRefreshSkew).Before(c.accessExpiresAt) {
		return true
	}
	return false
}

func (c *Client) isAccessTokenMissingOrExpired() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.accessToken == "" {
		return true
	}
	return !c.accessExpiresAt.IsZero() && !c.now().Before(c.accessExpiresAt)
}

func (c *Client) refreshCLISession(ctx context.Context, failedAccessToken string) (bool, error) {
	c.mu.Lock()
	cfgPath := c.configPath
	c.mu.Unlock()

	var refreshed bool
	runRefresh := func() error {
		now := c.now()
		c.mu.Lock()
		curAccess := c.accessToken
		curExpires := c.accessExpiresAt
		curRefresh := c.refreshToken
		c.mu.Unlock()

		// Reload persisted config under the cross-process file lock so concurrent CLI/MCP
		// processes reuse any token already rotated by a peer instead of replaying an old one.
		// Only adopt or overwrite disk config when it targets the exact same server URL.
		var diskCfg Config
		canPersistToDisk := false
		if cfgPath != "" {
			if loaded, err := LoadConfigFromPath(cfgPath); err == nil {
				loadedURL := strings.TrimRight(strings.TrimSpace(loaded.URL), "/")
				sameServer := loadedURL != "" && strings.EqualFold(loadedURL, c.baseURL)
				if loadedURL == "" || sameServer {
					canPersistToDisk = true
				}
				if sameServer && loaded.EffectiveAuthMode() == AuthModeOAuthCLI {
					diskCfg = loaded
					if loaded.AccessToken != "" {
						if failedAccessToken == "" && loaded.AccessExpiresAt.After(now.Add(proactiveRefreshSkew)) {
							c.adoptTokens(loaded.AccessToken, loaded.AccessExpiresAt, loaded.RefreshToken)
							refreshed = true
							return nil
						}
						if failedAccessToken != "" && loaded.AccessToken != failedAccessToken && loaded.AccessExpiresAt.After(now.Add(5*time.Second)) {
							c.adoptTokens(loaded.AccessToken, loaded.AccessExpiresAt, loaded.RefreshToken)
							refreshed = true
							return nil
						}
					}
					if loaded.RefreshToken != "" {
						curRefresh = loaded.RefreshToken
					}
				}
			}
		} else {
			// In-memory coalescing when no configPath is configured.
			if failedAccessToken != "" && curAccess != "" && curAccess != failedAccessToken && curExpires.After(now.Add(5*time.Second)) {
				refreshed = true
				return nil
			}
			if failedAccessToken == "" && curAccess != "" && curExpires.After(now.Add(proactiveRefreshSkew)) {
				refreshed = true
				return nil
			}
		}

		if strings.TrimSpace(curRefresh) == "" {
			return fmt.Errorf("CLI session expired; run `mergerail auth login` to sign in again")
		}

		tok, err := c.CLIAuthRefresh(ctx, curRefresh)
		if err != nil {
			return fmt.Errorf("refresh CLI session: %w (run `mergerail auth login` to sign in again)", err)
		}
		newExp := now.Add(time.Duration(tok.ExpiresIn) * time.Second)
		c.adoptTokens(tok.AccessToken, newExp, tok.RefreshToken)

		if cfgPath != "" && canPersistToDisk {
			updated := diskCfg
			if updated.URL == "" {
				updated.URL = c.baseURL
			}
			updated.AuthMode = AuthModeOAuthCLI
			updated.Token = ""
			updated.AccessToken = tok.AccessToken
			updated.AccessExpiresAt = newExp
			updated.RefreshToken = tok.RefreshToken
			updated.Username = tok.User.Username
			updated.Role = string(tok.Role)
			updated.Scopes = append([]string(nil), tok.Capabilities...)
			if err := SaveConfigToPath(cfgPath, updated); err != nil {
				return fmt.Errorf("persist refreshed CLI session: %w", err)
			}
		}
		refreshed = true
		return nil
	}

	if cfgPath != "" {
		if err := withConfigLock(cfgPath, runRefresh); err != nil {
			return false, err
		}
		return refreshed, nil
	}
	// Without a config file, serialize in-process via per-client refreshMu.
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	if err := runRefresh(); err != nil {
		return false, err
	}
	return refreshed, nil
}

func (c *Client) adoptTokens(accessToken string, expiresAt time.Time, refreshToken string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.accessToken = strings.TrimSpace(accessToken)
	c.accessExpiresAt = expiresAt
	if strings.TrimSpace(refreshToken) != "" {
		c.refreshToken = strings.TrimSpace(refreshToken)
	}
}

func withQuery(path string, q url.Values) string {
	enc := q.Encode()
	if enc == "" {
		return path
	}
	return path + "?" + enc
}
