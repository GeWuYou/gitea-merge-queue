// Package railclient provides a typed HTTP client and CLI session store for the MergeRail REST API.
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
	"strings"
	"sync"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
)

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
		return parseAPIError(resp.StatusCode, raw)
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode response %s %s: %w", method, path, err)
		}
	}
	return nil
}

func parseAPIError(statusCode int, raw []byte) *APIError {
	var er generated.ErrorResponse
	if json.Unmarshal(raw, &er) == nil && (er.Code != "" || er.Message != "") {
		reqID := ""
		if er.RequestID != nil {
			reqID = *er.RequestID
		}
		return &APIError{
			StatusCode: statusCode,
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
		StatusCode: statusCode,
		Message:    msg,
	}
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
	run := func() error {
		var err error
		refreshed, err = c.refreshCLISessionLocked(ctx, cfgPath, failedAccessToken)
		return err
	}

	if cfgPath != "" {
		if err := withConfigLock(cfgPath, run); err != nil {
			return false, err
		}
		return refreshed, nil
	}
	// Without a config file, serialize in-process via per-client refreshMu.
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	if err := run(); err != nil {
		return false, err
	}
	return refreshed, nil
}

type diskRefreshState struct {
	diskCfg          Config
	canPersistToDisk bool
	adopted          bool
	refreshToken     string
}

func (c *Client) refreshCLISessionLocked(ctx context.Context, cfgPath, failedAccessToken string) (bool, error) {
	now := c.now()
	c.mu.Lock()
	curAccess := c.accessToken
	curExpires := c.accessExpiresAt
	curRefresh := c.refreshToken
	c.mu.Unlock()

	var disk diskRefreshState
	if cfgPath != "" {
		disk = c.inspectDiskConfigForRefresh(cfgPath, failedAccessToken, now)
		if disk.adopted {
			return true, nil
		}
		if disk.refreshToken != "" {
			curRefresh = disk.refreshToken
		}
	} else if isTokenFreshEnough(curAccess, curExpires, failedAccessToken, now) {
		// In-memory coalescing when no configPath is configured.
		return true, nil
	}

	if strings.TrimSpace(curRefresh) == "" {
		return false, fmt.Errorf("CLI session expired; run `mergerail auth login` to sign in again")
	}

	tok, err := c.CLIAuthRefresh(ctx, curRefresh)
	if err != nil {
		return false, fmt.Errorf("refresh CLI session: %w (run `mergerail auth login` to sign in again)", err)
	}
	newExp := now.Add(time.Duration(tok.ExpiresIn) * time.Second)
	c.adoptTokens(tok.AccessToken, newExp, tok.RefreshToken)

	if cfgPath != "" && disk.canPersistToDisk {
		if err := c.persistRefreshedConfig(cfgPath, disk.diskCfg, tok, newExp); err != nil {
			return false, err
		}
	}
	return true, nil
}

func (c *Client) inspectDiskConfigForRefresh(cfgPath, failedAccessToken string, now time.Time) diskRefreshState {
	loaded, err := LoadConfigFromPath(cfgPath)
	if err != nil {
		return diskRefreshState{}
	}
	loadedURL := strings.TrimRight(strings.TrimSpace(loaded.URL), "/")
	sameServer := loadedURL != "" && strings.EqualFold(loadedURL, c.baseURL)
	state := diskRefreshState{
		canPersistToDisk: loadedURL == "" || sameServer,
	}
	if !sameServer || loaded.EffectiveAuthMode() != AuthModeOAuthCLI {
		return state
	}
	state.diskCfg = loaded
	if isTokenFreshEnough(loaded.AccessToken, loaded.AccessExpiresAt, failedAccessToken, now) {
		c.adoptTokens(loaded.AccessToken, loaded.AccessExpiresAt, loaded.RefreshToken)
		state.adopted = true
		return state
	}
	if loaded.RefreshToken != "" {
		state.refreshToken = loaded.RefreshToken
	}
	return state
}

func isTokenFreshEnough(accessToken string, expiresAt time.Time, failedAccessToken string, now time.Time) bool {
	if accessToken == "" {
		return false
	}
	if failedAccessToken == "" {
		return expiresAt.After(now.Add(proactiveRefreshSkew))
	}
	return accessToken != failedAccessToken && expiresAt.After(now.Add(5*time.Second))
}

func (c *Client) persistRefreshedConfig(cfgPath string, base Config, tok generated.CLITokenResponse, newExp time.Time) error {
	updated := base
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
	return nil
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
