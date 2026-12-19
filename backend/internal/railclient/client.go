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
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
)

// Config holds persisted mergerail CLI connection settings.
type Config struct {
	URL   string `json:"url"`
	Token string `json:"token"`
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

// LoadConfig reads persisted mergerail configuration. Missing files return an empty Config without error.
func LoadConfig() (Config, error) {
	p, err := DefaultConfigPath()
	if err != nil {
		return Config{}, err
	}
	raw, err := os.ReadFile(p)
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

// SaveConfig writes mergerail configuration with strict 0600 permissions.
func SaveConfig(cfg Config) error {
	p, err := DefaultConfigPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	cfg.URL = strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	cfg.Token = strings.TrimSpace(cfg.Token)
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, append(raw, '\n'), 0o600)
}

// DeleteConfig removes the persisted mergerail configuration file.
func DeleteConfig() error {
	p, err := DefaultConfigPath()
	if err != nil {
		return err
	}
	err = os.Remove(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// ResolveConnection resolves baseURL and token in priority order: explicit args > env > config file.
func ResolveConnection(flagURL, flagToken string) (string, string, error) {
	cfg, _ := LoadConfig()
	baseURL := firstNonEmpty(flagURL, os.Getenv("MERGERAIL_URL"), cfg.URL)
	token := firstNonEmpty(flagToken, os.Getenv("MERGERAIL_TOKEN"), cfg.Token)
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	token = strings.TrimSpace(token)
	if baseURL == "" {
		return "", "", fmt.Errorf("MergeRail server URL is not configured (set --url, MERGERAIL_URL, or run `mergerail auth login`)")
	}
	return baseURL, token, nil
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
	token      string
	httpClient *http.Client
}

// New constructs a Client targeting baseURL with an optional Bearer token.
func New(baseURL, token string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{
		baseURL:    strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		token:      strings.TrimSpace(token),
		httpClient: httpClient,
	}
}

// BaseURL returns the configured server base URL.
func (c *Client) BaseURL() string {
	return c.baseURL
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
	var bodyReader io.Reader
	if reqBody != nil {
		raw, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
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

func withQuery(path string, q url.Values) string {
	enc := q.Encode()
	if enc == "" {
		return path
	}
	return path + "?" + enc
}
