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
	"strconv"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

// Client implements forge.Client against Gitea REST API v1.
type Client struct {
	baseURL    string
	token      string
	httpClient *http.Client
}

var _ forge.Client = (*Client)(nil)

// NewClient constructs a Gitea REST v1 client.
func NewClient(baseURL, token string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if !strings.HasSuffix(trimmed, "/api/v1") {
		trimmed += "/api/v1"
	}
	return &Client{
		baseURL:    trimmed,
		token:      token,
		httpClient: httpClient,
	}
}

func (c *Client) GetCurrentUser(ctx context.Context) (forge.User, error) {
	var u apiUser
	if err := c.doJSON(ctx, http.MethodGet, "/user", nil, &u); err != nil {
		return forge.User{}, err
	}
	return forge.User{ID: u.ID, Login: u.Login, IsAdmin: u.IsAdmin}, nil
}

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

func (c *Client) GetRepo(ctx context.Context, owner, repo string) (forge.Repository, error) {
	var r apiRepo
	p := fmt.Sprintf("/repos/%s/%s", url.PathEscape(owner), url.PathEscape(repo))
	if err := c.doJSON(ctx, http.MethodGet, p, nil, &r); err != nil {
		return forge.Repository{}, err
	}
	return toRepo(r), nil
}

func (c *Client) GetBranch(ctx context.Context, owner, repo, branch string) (forge.Branch, error) {
	var b apiBranch
	p := fmt.Sprintf("/repos/%s/%s/branches/%s", url.PathEscape(owner), url.PathEscape(repo), escapeBranchPath(branch))
	if err := c.doJSON(ctx, http.MethodGet, p, nil, &b); err != nil {
		return forge.Branch{}, err
	}
	return forge.Branch{Name: b.Name, CommitID: b.Commit.ID}, nil
}

func (c *Client) ListOpenPulls(ctx context.Context, owner, repo string) ([]forge.PullRequest, error) {
	out := make([]forge.PullRequest, 0)
	const limit = 50
	for page := 1; page <= 20; page++ {
		var batch []apiPullRequest
		p := fmt.Sprintf("/repos/%s/%s/pulls?state=open&limit=%d&page=%d",
			url.PathEscape(owner), url.PathEscape(repo), limit, page)
		if err := c.doJSON(ctx, http.MethodGet, p, nil, &batch); err != nil {
			return nil, err
		}
		for _, pr := range batch {
			out = append(out, toPR(pr))
		}
		if len(batch) < limit {
			break
		}
	}
	return out, nil
}

func (c *Client) GetPull(ctx context.Context, owner, repo string, number int) (forge.PullRequest, error) {
	var pr apiPullRequest
	p := fmt.Sprintf("/repos/%s/%s/pulls/%d", url.PathEscape(owner), url.PathEscape(repo), number)
	if err := c.doJSON(ctx, http.MethodGet, p, nil, &pr); err != nil {
		return forge.PullRequest{}, err
	}
	return toPR(pr), nil
}

func (c *Client) UpdatePullBranch(ctx context.Context, owner, repo string, number int, style string) error {
	if style == "" {
		style = "merge"
	}
	p := fmt.Sprintf("/repos/%s/%s/pulls/%d/update?style=%s",
		url.PathEscape(owner), url.PathEscape(repo), number, url.QueryEscape(style))
	status, msg, err := c.doRaw(ctx, http.MethodPost, p, nil, nil)
	if err == nil {
		return nil
	}
	switch status {
	case http.StatusConflict, http.StatusUnprocessableEntity:
		return fmt.Errorf("%w: %s", domain.ErrMergeConflict, msg)
	case http.StatusForbidden:
		return fmt.Errorf("%w: %s", domain.ErrPermissionDenied, msg)
	default:
		return err
	}
}

func (c *Client) MergePull(ctx context.Context, owner, repo string, number int, opts forge.MergeOptions) (string, error) {
	method := opts.Method
	if method == "" || method == "auto" {
		method = "merge"
	}
	payload := map[string]any{
		"do":                        method,
		"head_commit_id":            opts.HeadCommitID,
		"force_merge":               false,
		"delete_branch_after_merge": opts.DeleteBranchAfterMerge,
		"merge_when_checks_succeed": false,
	}
	if opts.Title != "" {
		payload["merge_title_field"] = opts.Title
	}
	if opts.Message != "" {
		payload["merge_message_field"] = opts.Message
	}
	p := fmt.Sprintf("/repos/%s/%s/pulls/%d/merge", url.PathEscape(owner), url.PathEscape(repo), number)
	status, msg, err := c.doRaw(ctx, http.MethodPost, p, payload, nil)
	if err != nil {
		if status == 0 || status == http.StatusRequestTimeout || status >= 500 {
			return "", fmt.Errorf("%w: %w", domain.ErrMergeOutcomeUnknown, err)
		}
		switch status {
		case http.StatusConflict:
			if strings.Contains(strings.ToLower(msg), "head") || strings.Contains(strings.ToLower(msg), "sha") {
				return "", fmt.Errorf("%w: %s", domain.ErrHeadDrift, msg)
			}
			return "", fmt.Errorf("%w: %s", domain.ErrMergeConflict, msg)
		case http.StatusMethodNotAllowed:
			return "", fmt.Errorf("%w: %s", domain.ErrProtectionBlocked, msg)
		case http.StatusForbidden:
			return "", fmt.Errorf("%w: %s", domain.ErrPermissionDenied, msg)
		default:
			return "", err
		}
	}
	// Read back PR to confirm merged state and capture merge_commit_sha.
	pr, err := c.GetPull(ctx, owner, repo, number)
	if err != nil {
		return "", fmt.Errorf("%w: readback merged pull #%d: %w", domain.ErrMergeOutcomeUnknown, number, err)
	}
	if !pr.Merged {
		return "", fmt.Errorf("%w: merge API accepted PR #%d but it is not yet marked merged", domain.ErrMergeOutcomeUnknown, number)
	}
	if method == "fast-forward-only" && !strings.EqualFold(pr.MergeCommitSHA, opts.HeadCommitID) {
		return "", fmt.Errorf("%w: fast-forward readback does not match verified head", domain.ErrMergeOutcomeUnknown)
	}
	return pr.MergeCommitSHA, nil
}

func (c *Client) CreatePull(ctx context.Context, owner, repo, title, body, head, base string, labelIDs []int64) (forge.PullRequest, error) {
	payload := map[string]any{
		"title": title,
		"body":  body,
		"head":  head,
		"base":  base,
	}
	if len(labelIDs) > 0 {
		payload["labels"] = labelIDs
	}
	var created apiPullRequest
	p := fmt.Sprintf("/repos/%s/%s/pulls", url.PathEscape(owner), url.PathEscape(repo))
	if err := c.doJSON(ctx, http.MethodPost, p, payload, &created); err != nil {
		return forge.PullRequest{}, err
	}
	return toPR(created), nil
}

func (c *Client) ClosePull(ctx context.Context, owner, repo string, number int) error {
	p := fmt.Sprintf("/repos/%s/%s/pulls/%d", url.PathEscape(owner), url.PathEscape(repo), number)
	_, _, err := c.doRaw(ctx, http.MethodPatch, p, map[string]any{"state": "closed"}, nil)
	return err
}

func (c *Client) DeleteBranch(ctx context.Context, owner, repo, branch string) error {
	p := fmt.Sprintf("/repos/%s/%s/branches/%s", url.PathEscape(owner), url.PathEscape(repo), escapeBranchPath(branch))
	status, _, err := c.doRaw(ctx, http.MethodDelete, p, nil, nil)
	if status == http.StatusNotFound {
		return nil
	}
	return err
}

func (c *Client) MarkPullManuallyMerged(ctx context.Context, owner, repo string, number int, mergeCommitID string, deleteBranch bool) error {
	payload := map[string]any{
		"Do":                        "manually-merged",
		"MergeCommitID":             mergeCommitID,
		"delete_branch_after_merge": deleteBranch,
	}
	p := fmt.Sprintf("/repos/%s/%s/pulls/%d/merge", url.PathEscape(owner), url.PathEscape(repo), number)
	status, msg, err := c.doRaw(ctx, http.MethodPost, p, payload, nil)
	if err != nil {
		if status == http.StatusMethodNotAllowed {
			return fmt.Errorf("%w: %s", domain.ErrProtectionBlocked, msg)
		}
		if status == http.StatusForbidden {
			return fmt.Errorf("%w: %s", domain.ErrPermissionDenied, msg)
		}
		return err
	}
	return nil
}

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

func (c *Client) GetCombinedStatus(ctx context.Context, owner, repo, sha string) (forge.CombinedStatus, error) {
	var raw apiCombinedStatus
	p := fmt.Sprintf("/repos/%s/%s/commits/%s/status", url.PathEscape(owner), url.PathEscape(repo), url.PathEscape(sha))
	if err := c.doJSON(ctx, http.MethodGet, p, nil, &raw); err != nil {
		return forge.CombinedStatus{}, err
	}
	out := forge.CombinedStatus{
		State:      raw.State,
		TotalCount: raw.TotalCount,
		Statuses:   make([]forge.CommitStatus, 0, len(raw.Statuses)),
	}
	for _, st := range raw.Statuses {
		out.Statuses = append(out.Statuses, forge.CommitStatus{
			CreatorID:   st.Creator.ID,
			Context:     st.Context,
			Status:      st.Status,
			Description: st.Description,
			TargetURL:   st.TargetURL,
		})
	}
	return out, nil
}

func (c *Client) ListActionRuns(ctx context.Context, owner, repo string, limit int) ([]forge.ActionRun, error) {
	if limit <= 0 {
		limit = 30
	}
	var raw apiActionRunsResponse
	p := fmt.Sprintf("/repos/%s/%s/actions/runs?limit=%d", url.PathEscape(owner), url.PathEscape(repo), limit)
	if err := c.doJSON(ctx, http.MethodGet, p, nil, &raw); err != nil {
		return nil, err
	}
	out := make([]forge.ActionRun, 0, len(raw.WorkflowRuns))
	for _, r := range raw.WorkflowRuns {
		pullNumbers := make([]int, 0, len(r.PullRequests))
		for _, pr := range r.PullRequests {
			pullNumbers = append(pullNumbers, pr.Number)
		}
		out = append(out, forge.ActionRun{
			PullNumbers: pullNumbers,
			ID:          r.ID,
			RunNumber:   r.RunNumber,
			Path:        r.Path,
			Event:       r.Event,
			Status:      r.Status,
			Conclusion:  r.Conclusion,
			HeadBranch:  r.HeadBranch,
			HeadSHA:     r.HeadSHA,
			HTMLURL:     r.HTMLURL,
		})
	}
	return out, nil
}

func (c *Client) ListActionRunJobs(ctx context.Context, owner, repo string, runID int64) ([]forge.ActionJob, error) {
	var raw struct {
		Jobs []struct {
			ID         int64  `json:"id"`
			Name       string `json:"name"`
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
		} `json:"jobs"`
	}
	p := fmt.Sprintf("/repos/%s/%s/actions/runs/%d/jobs?limit=50", url.PathEscape(owner), url.PathEscape(repo), runID)
	if err := c.doJSON(ctx, http.MethodGet, p, nil, &raw); err != nil {
		return nil, err
	}
	out := make([]forge.ActionJob, 0, len(raw.Jobs))
	for _, job := range raw.Jobs {
		out = append(out, forge.ActionJob{ID: job.ID, Name: job.Name, Status: job.Status, Conclusion: job.Conclusion})
	}
	return out, nil
}

func (c *Client) CancelActionRun(ctx context.Context, owner, repo string, runID int64) error {
	p := fmt.Sprintf("/repos/%s/%s/actions/runs/%d/cancel", url.PathEscape(owner), url.PathEscape(repo), runID)
	_, _, err := c.doRaw(ctx, http.MethodPost, p, nil, nil)
	return err
}

func (c *Client) RerunActionRun(ctx context.Context, owner, repo string, runID int64) error {
	p := fmt.Sprintf("/repos/%s/%s/actions/runs/%d/rerun", url.PathEscape(owner), url.PathEscape(repo), runID)
	_, _, err := c.doRaw(ctx, http.MethodPost, p, nil, nil)
	return err
}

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

func (c *Client) ListLabels(ctx context.Context, owner, repo string) ([]forge.Label, error) {
	out := make([]forge.Label, 0)
	const limit = 50
	for page := 1; page <= 10; page++ {
		var batch []apiLabel
		p := fmt.Sprintf("/repos/%s/%s/labels?limit=%d&page=%d",
			url.PathEscape(owner), url.PathEscape(repo), limit, page)
		if err := c.doJSON(ctx, http.MethodGet, p, nil, &batch); err != nil {
			return nil, err
		}
		for _, l := range batch {
			out = append(out, forge.Label{ID: l.ID, Name: l.Name, Color: l.Color})
		}
		if len(batch) < limit {
			break
		}
	}
	return out, nil
}

func (c *Client) CreateLabel(ctx context.Context, owner, repo, name, color, description string) (forge.Label, error) {
	var created apiLabel
	p := fmt.Sprintf("/repos/%s/%s/labels", url.PathEscape(owner), url.PathEscape(repo))
	payload := map[string]any{
		"name":        name,
		"color":       color,
		"description": description,
	}
	if err := c.doJSON(ctx, http.MethodPost, p, payload, &created); err != nil {
		return forge.Label{}, err
	}
	return forge.Label{ID: created.ID, Name: created.Name, Color: created.Color}, nil
}

func (c *Client) AddIssueLabels(ctx context.Context, owner, repo string, index int, labelIDs []int64) error {
	if len(labelIDs) == 0 {
		return nil
	}
	p := fmt.Sprintf("/repos/%s/%s/issues/%d/labels", url.PathEscape(owner), url.PathEscape(repo), index)
	_, _, err := c.doRaw(ctx, http.MethodPost, p, map[string]any{"labels": labelIDs}, nil)
	return err
}

func (c *Client) RemoveIssueLabel(ctx context.Context, owner, repo string, index int, labelID int64) error {
	p := fmt.Sprintf("/repos/%s/%s/issues/%d/labels/%s",
		url.PathEscape(owner), url.PathEscape(repo), index, strconv.FormatInt(labelID, 10))
	status, _, err := c.doRaw(ctx, http.MethodDelete, p, nil, nil)
	if status == http.StatusNotFound {
		return nil
	}
	return err
}

func (c *Client) CreateIssueComment(ctx context.Context, owner, repo string, index int, body string) error {
	p := fmt.Sprintf("/repos/%s/%s/issues/%d/comments", url.PathEscape(owner), url.PathEscape(repo), index)
	_, _, err := c.doRaw(ctx, http.MethodPost, p, map[string]any{"body": body}, nil)
	return err
}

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

func toPR(pr apiPullRequest) forge.PullRequest {
	author := ""
	if pr.User != nil {
		author = pr.User.Login
	}
	mergeSHA := ""
	if pr.MergeCommitSHA != nil {
		mergeSHA = *pr.MergeCommitSHA
	}
	labels := make([]forge.Label, 0, len(pr.Labels))
	for _, l := range pr.Labels {
		labels = append(labels, forge.Label{ID: l.ID, Name: l.Name, Color: l.Color})
	}
	baseRepo := ""
	if pr.Base.Repo != nil {
		baseRepo = pr.Base.Repo.FullName
	}
	headRepo := ""
	if pr.Head.Repo != nil {
		headRepo = pr.Head.Repo.FullName
	}
	return forge.PullRequest{
		Number:           pr.Number,
		State:            pr.State,
		Title:            pr.Title,
		Body:             pr.Body,
		Author:           author,
		Draft:            pr.Draft,
		Mergeable:        pr.Mergeable,
		Merged:           pr.Merged,
		MergeBase:        pr.MergeBase,
		MergeCommitSHA:   mergeSHA,
		BaseBranch:       pr.Base.Ref,
		BaseSHA:          pr.Base.SHA,
		BaseRepoFullName: baseRepo,
		HeadBranch:       pr.Head.Ref,
		HeadSHA:          pr.Head.SHA,
		HeadRepoFullName: headRepo,
		HTMLURL:          pr.HTMLURL,
		Labels:           labels,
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
