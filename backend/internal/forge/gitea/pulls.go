package gitea

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

// ListOpenPulls returns all open pull requests for owner/repo.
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

// GetPull fetches a single pull request by number.
func (c *Client) GetPull(ctx context.Context, owner, repo string, number int) (forge.PullRequest, error) {
	var pr apiPullRequest
	p := fmt.Sprintf("/repos/%s/%s/pulls/%d", url.PathEscape(owner), url.PathEscape(repo), number)
	if err := c.doJSON(ctx, http.MethodGet, p, nil, &pr); err != nil {
		return forge.PullRequest{}, err
	}
	return toPR(pr), nil
}

// UpdatePullBranch updates a pull request branch with its base branch using style.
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

// MergePull merges a pull request and confirms the merged state via readback.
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

// CreatePull creates a pull request from head into base with optional label IDs.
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

// ClosePull closes a pull request without merging it.
func (c *Client) ClosePull(ctx context.Context, owner, repo string, number int) error {
	p := fmt.Sprintf("/repos/%s/%s/pulls/%d", url.PathEscape(owner), url.PathEscape(repo), number)
	_, _, err := c.doRaw(ctx, http.MethodPatch, p, map[string]any{"state": "closed"}, nil)
	return err
}

// MarkPullManuallyMerged marks a pull request as manually merged with mergeCommitID.
func (c *Client) MarkPullManuallyMerged(ctx context.Context, owner, repo string, number int, mergeCommitID string, deleteBranch bool) error {
	payload := map[string]any{
		"do":                        "manually-merged",
		"merge_commit_id":           mergeCommitID,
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
