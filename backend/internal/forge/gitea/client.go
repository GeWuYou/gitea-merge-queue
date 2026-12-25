// Package gitea implements forge.Client against the Gitea and Forgejo REST v1 APIs.
package gitea

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

// Client implements forge.Client against Gitea REST API v1.
type Client struct {
	providerType string
	baseURL      string
	token        string
	httpClient   *http.Client
}

var (
	_ forge.Client             = (*Client)(nil)
	_ forge.CapabilityProvider = (*Client)(nil)
)

// NewClient constructs a Gitea REST v1 client.
func NewClient(baseURL, token string, httpClient *http.Client) *Client {
	return NewClientForType(forge.TypeGitea, baseURL, token, httpClient)
}

// NewClientForType constructs a Gitea/Forgejo REST v1 client preserving its normalized provider type.
func NewClientForType(forgeType, baseURL, token string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if !strings.HasSuffix(trimmed, "/api/v1") {
		trimmed += "/api/v1"
	}
	provider := forge.TypeGitea
	if strings.EqualFold(strings.TrimSpace(forgeType), forge.TypeForgejo) {
		provider = forge.TypeForgejo
	}
	return &Client{
		providerType: provider,
		baseURL:      trimmed,
		token:        token,
		httpClient:   httpClient,
	}
}

// Capabilities returns the Gitea/Forgejo provider capabilities.
func (c *Client) Capabilities() forge.Capabilities {
	return forge.DefaultCapabilities(c.providerType)
}

// GetCurrentUser returns the authenticated bot or user identity.
func (c *Client) GetCurrentUser(ctx context.Context) (forge.User, error) {
	var u apiUser
	if err := c.doJSON(ctx, http.MethodGet, "/user", nil, &u); err != nil {
		return forge.User{}, err
	}
	return forge.User{ID: u.ID, Login: u.Login, IsAdmin: u.IsAdmin}, nil
}

// ListAccessibleRepos returns non-archived repositories accessible to the configured token.
func (c *Client) ListAccessibleRepos(ctx context.Context) ([]forge.Repository, error) {
	out := make([]forge.Repository, 0)
	const limit = 50
	for page := 1; page <= 40; page++ {
		var batch []apiRepo
		path := fmt.Sprintf("/user/repos?limit=%d&page=%d", limit, page)
		if err := c.doJSON(ctx, http.MethodGet, path, nil, &batch); err != nil {
			return nil, err
		}
		for _, r := range batch {
			if r.Archived {
				continue
			}
			out = append(out, toRepo(r))
		}
		if len(batch) < limit {
			break
		}
	}
	return out, nil
}

// GetRepo returns metadata for owner/repo.
func (c *Client) GetRepo(ctx context.Context, owner, repo string) (forge.Repository, error) {
	var r apiRepo
	p := fmt.Sprintf("/repos/%s/%s", url.PathEscape(owner), url.PathEscape(repo))
	if err := c.doJSON(ctx, http.MethodGet, p, nil, &r); err != nil {
		return forge.Repository{}, err
	}
	return toRepo(r), nil
}

// GetBranch fetches branch metadata including its head commit SHA.
func (c *Client) GetBranch(ctx context.Context, owner, repo, branch string) (forge.Branch, error) {
	var b apiBranch
	p := fmt.Sprintf("/repos/%s/%s/branches/%s", url.PathEscape(owner), url.PathEscape(repo), escapeBranchPath(branch))
	if err := c.doJSON(ctx, http.MethodGet, p, nil, &b); err != nil {
		return forge.Branch{}, err
	}
	return forge.Branch{Name: b.Name, CommitID: b.Commit.ID}, nil
}

// DeleteBranch removes branch from owner/repo, ignoring 404 responses.
func (c *Client) DeleteBranch(ctx context.Context, owner, repo, branch string) error {
	p := fmt.Sprintf("/repos/%s/%s/branches/%s", url.PathEscape(owner), url.PathEscape(repo), escapeBranchPath(branch))
	status, _, err := c.doRaw(ctx, http.MethodDelete, p, nil, nil)
	if status == http.StatusNotFound {
		return nil
	}
	return err
}

// UpdateRepoSettings applies supported repository merge-setting updates.
func (c *Client) UpdateRepoSettings(ctx context.Context, owner, repo string, patch forge.RepoSettingsPatch) (forge.Repository, error) {
	payload := make(map[string]any)
	if patch.AllowFastForwardOnlyMerge != nil {
		payload["allow_fast_forward_only_merge"] = *patch.AllowFastForwardOnlyMerge
	}
	if patch.AllowManualMerge != nil {
		payload["allow_manual_merge"] = *patch.AllowManualMerge
	}
	if patch.AutodetectManualMerge != nil {
		payload["autodetect_manual_merge"] = *patch.AutodetectManualMerge
	}
	var updated apiRepo
	p := fmt.Sprintf("/repos/%s/%s", url.PathEscape(owner), url.PathEscape(repo))
	if err := c.doJSON(ctx, http.MethodPatch, p, payload, &updated); err != nil {
		return forge.Repository{}, err
	}
	return toRepo(updated), nil
}

// ListBranchProtections returns all configured branch protection rules for owner/repo.
func (c *Client) ListBranchProtections(ctx context.Context, owner, repo string) ([]forge.BranchProtection, error) {
	var raw []apiBranchProtection
	p := fmt.Sprintf("/repos/%s/%s/branch_protections", url.PathEscape(owner), url.PathEscape(repo))
	if err := c.doJSON(ctx, http.MethodGet, p, nil, &raw); err != nil {
		return nil, err
	}
	out := make([]forge.BranchProtection, 0, len(raw))
	for _, bp := range raw {
		out = append(out, forge.BranchProtection{
			RuleName:                bp.RuleName,
			BranchName:              bp.BranchName,
			EnableStatusCheck:       bp.EnableStatusCheck,
			StatusCheckContexts:     bp.StatusCheckContexts,
			BlockOnOutdatedBranch:   bp.BlockOnOutdatedBranch,
			BlockAdminMergeOverride: bp.BlockAdminMergeOverride,
			RequiredApprovals:       bp.RequiredApprovals,
		})
	}
	return out, nil
}

// ListUserReposWithToken returns non-archived repositories accessible using a user OAuth bearer token.
func (c *Client) ListUserReposWithToken(ctx context.Context, bearerToken string) ([]forge.Repository, error) {
	token := strings.TrimSpace(bearerToken)
	if token == "" {
		return nil, domain.ErrUnauthorized
	}
	out := make([]forge.Repository, 0)
	const limit = 50
	for page := 1; page <= 40; page++ {
		var batch []apiRepo
		p := fmt.Sprintf("/user/repos?limit=%d&page=%d", limit, page)
		_, _, err := c.doRawWithAuth(ctx, "Bearer "+token, http.MethodGet, p, nil, &batch)
		if err != nil {
			return nil, err
		}
		for _, r := range batch {
			if r.Archived {
				continue
			}
			out = append(out, toRepo(r))
		}
		if len(batch) < limit {
			break
		}
	}
	return out, nil
}

// AddCollaboratorWithToken adds collaborator to owner/repo using a user OAuth bearer token.
func (c *Client) AddCollaboratorWithToken(ctx context.Context, bearerToken, owner, repo, collaborator, permission string) error {
	token := strings.TrimSpace(bearerToken)
	if token == "" {
		return domain.ErrUnauthorized
	}
	if strings.TrimSpace(permission) == "" {
		permission = "admin"
	}
	p := fmt.Sprintf("/repos/%s/%s/collaborators/%s",
		url.PathEscape(owner), url.PathEscape(repo), url.PathEscape(collaborator))
	status, msg, err := c.doRawWithAuth(ctx, "Bearer "+token, http.MethodPut, p, map[string]any{"permission": permission}, nil)
	if err != nil {
		if status == http.StatusForbidden {
			return fmt.Errorf("%w: %s", domain.ErrPermissionDenied, msg)
		}
		return err
	}
	return nil
}

// GetFileContent fetches and decodes filePath from owner/repo at ref.
func (c *Client) GetFileContent(ctx context.Context, owner, repo, filePath, ref string) ([]byte, bool, error) {
	var fc apiFileContent
	p := fmt.Sprintf("/repos/%s/%s/contents/%s", url.PathEscape(owner), url.PathEscape(repo), filePath)
	if ref != "" {
		p += "?ref=" + url.QueryEscape(ref)
	}
	status, _, err := c.doRaw(ctx, http.MethodGet, p, nil, &fc)
	if status == http.StatusNotFound {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if fc.Encoding == "base64" {
		cleaned := strings.ReplaceAll(fc.Content, "\n", "")
		decoded, err := base64.StdEncoding.DecodeString(cleaned)
		if err != nil {
			return nil, false, fmt.Errorf("decode base64 content %s: %w", filePath, err)
		}
		return decoded, true, nil
	}
	return []byte(fc.Content), true, nil
}

func (c *Client) doJSON(ctx context.Context, method, path string, reqBody any, out any) error {
	_, _, err := c.doRaw(ctx, method, path, reqBody, out)
	return err
}

func (c *Client) doRaw(ctx context.Context, method, path string, reqBody any, out any) (int, string, error) {
	return c.doRawWithAuth(ctx, "token "+c.token, method, path, reqBody, out)
}

func (c *Client) doRawWithAuth(ctx context.Context, authHeader, method, path string, reqBody any, out any) (int, string, error) {
	var bodyReader io.Reader
	if reqBody != nil {
		b, err := json.Marshal(reqBody)
		if err != nil {
			return 0, "", err
		}
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Authorization", authHeader)
	req.Header.Set("Accept", "application/json")
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, "", fmt.Errorf("gitea %s %s: %w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return resp.StatusCode, "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := extractErrorMessage(raw, resp.Status)
		if resp.StatusCode == http.StatusNotFound {
			return resp.StatusCode, msg, fmt.Errorf("%w: %s", domain.ErrNotFound, msg)
		}
		return resp.StatusCode, msg, fmt.Errorf("gitea %s %s returned %d: %s", method, path, resp.StatusCode, msg)
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return resp.StatusCode, "", fmt.Errorf("decode gitea response %s %s: %w", method, path, err)
		}
	}
	return resp.StatusCode, "", nil
}

func extractErrorMessage(raw []byte, fallback string) string {
	var eb apiErrorBody
	if json.Unmarshal(raw, &eb) == nil && strings.TrimSpace(eb.Message) != "" {
		return strings.TrimSpace(eb.Message)
	}
	text := strings.TrimSpace(string(raw))
	if len(text) > 240 {
		text = text[:240]
	}
	if text == "" {
		return fallback
	}
	return text
}

func toRepo(r apiRepo) forge.Repository {
	return forge.Repository{
		FullName:                  r.FullName,
		DefaultBranch:             r.DefaultBranch,
		DefaultMergeStyle:         r.DefaultMergeStyle,
		DefaultDeleteBranch:       r.DefaultDeleteBranch,
		AllowMergeCommits:         r.AllowMergeCommits,
		AllowSquashMerge:          r.AllowSquashMerge,
		AllowFastForwardOnlyMerge: r.AllowFastForwardOnlyMerge,
		AllowManualMerge:          r.AllowManualMerge,
		AutodetectManualMerge:     r.AutodetectManualMerge,
		HasActions:                r.HasActions,
		Archived:                  r.Archived,
		Private:                   r.Private,
		Mirror:                    r.Mirror,
		Description:               r.Description,
		HTMLURL:                   r.HTMLURL,
	}
}

func escapeBranchPath(branch string) string {
	parts := strings.Split(branch, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

// IsConflict reports whether an error indicates a merge conflict.
func IsConflict(err error) bool {
	return errors.Is(err, domain.ErrMergeConflict)
}
