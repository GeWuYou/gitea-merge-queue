package github

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

// ListOpenPulls returns all open pull requests for owner/repo.
func (c *Client) ListOpenPulls(ctx context.Context, owner, repo string) ([]forge.PullRequest, error) {
	out := make([]forge.PullRequest, 0)
	const perPage = 100
	for page := 1; page <= 10; page++ {
		var batch []apiPullRequest
		p := fmt.Sprintf("/repos/%s/%s/pulls?state=open&per_page=%d&page=%d",
			url.PathEscape(owner), url.PathEscape(repo), perPage, page)
		if err := c.doJSON(ctx, http.MethodGet, p, nil, &batch); err != nil {
			return nil, err
		}
		for _, pr := range batch {
			out = append(out, toPR(pr))
		}
		if len(batch) < perPage {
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

// UpdatePullBranch updates a pull request branch with the latest commits from its base branch.
func (c *Client) UpdatePullBranch(ctx context.Context, owner, repo string, number int, _ string) error {
	p := fmt.Sprintf("/repos/%s/%s/pulls/%d/update-branch", url.PathEscape(owner), url.PathEscape(repo), number)
	status, msg, err := c.doRaw(ctx, http.MethodPut, p, map[string]any{}, nil)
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

// MergePull merges a pull request using GitHub's REST v3 merge endpoint.
func (c *Client) MergePull(ctx context.Context, owner, repo string, number int, opts forge.MergeOptions) (string, error) {
	payload := map[string]any{
		"merge_method": mapGitHubMergeMethod(opts.Method),
	}
	if strings.TrimSpace(opts.HeadCommitID) != "" {
		payload["sha"] = strings.TrimSpace(opts.HeadCommitID)
	}
	if opts.Title != "" {
		payload["commit_title"] = opts.Title
	}
	if opts.Message != "" {
		payload["commit_message"] = opts.Message
	}
	p := fmt.Sprintf("/repos/%s/%s/pulls/%d/merge", url.PathEscape(owner), url.PathEscape(repo), number)
	var resp apiMergeResponse
	status, msg, err := c.doRaw(ctx, http.MethodPut, p, payload, &resp)
	if err != nil {
		return "", classifyMergeError(status, msg, err)
	}
	if resp.Merged && strings.TrimSpace(resp.SHA) != "" {
		return strings.TrimSpace(resp.SHA), nil
	}
	pr, err := c.GetPull(ctx, owner, repo, number)
	if err != nil {
		return "", fmt.Errorf("%w: readback merged pull #%d: %w", domain.ErrMergeOutcomeUnknown, number, err)
	}
	if !pr.Merged {
		return "", fmt.Errorf("%w: merge API accepted PR #%d but it is not yet marked merged", domain.ErrMergeOutcomeUnknown, number)
	}
	return pr.MergeCommitSHA, nil
}

func mapGitHubMergeMethod(method string) string {
	switch strings.ToLower(strings.TrimSpace(method)) {
	case "squash":
		return "squash"
	case "rebase", "rebase-merge", "fast-forward-only":
		return "rebase"
	default:
		return "merge"
	}
}

func classifyMergeError(status int, msg string, err error) error {
	if status == 0 || status == http.StatusRequestTimeout || status >= 500 {
		return fmt.Errorf("%w: %w", domain.ErrMergeOutcomeUnknown, err)
	}
	switch status {
	case http.StatusConflict:
		lower := strings.ToLower(msg)
		if strings.Contains(lower, "head") || strings.Contains(lower, "sha") || strings.Contains(lower, "modified") {
			return fmt.Errorf("%w: %s", domain.ErrHeadDrift, msg)
		}
		return fmt.Errorf("%w: %s", domain.ErrMergeConflict, msg)
	case http.StatusMethodNotAllowed:
		return fmt.Errorf("%w: %s", domain.ErrProtectionBlocked, msg)
	case http.StatusForbidden:
		return fmt.Errorf("%w: %s", domain.ErrPermissionDenied, msg)
	default:
		return err
	}
}

// CreatePull creates a pull request from head into base and attaches optional labels.
func (c *Client) CreatePull(ctx context.Context, owner, repo, title, body, head, base string, labelIDs []int64) (forge.PullRequest, error) {
	payload := map[string]any{
		"title": title,
		"body":  body,
		"head":  head,
		"base":  base,
	}
	var created apiPullRequest
	p := fmt.Sprintf("/repos/%s/%s/pulls", url.PathEscape(owner), url.PathEscape(repo))
	if err := c.doJSON(ctx, http.MethodPost, p, payload, &created); err != nil {
		return forge.PullRequest{}, err
	}
	pr := toPR(created)
	if len(labelIDs) > 0 {
		if err := c.AddIssueLabels(ctx, owner, repo, pr.Number, labelIDs); err != nil {
			return pr, err
		}
	}
	return pr, nil
}

// ClosePull closes a pull request without merging it.
func (c *Client) ClosePull(ctx context.Context, owner, repo string, number int) error {
	p := fmt.Sprintf("/repos/%s/%s/pulls/%d", url.PathEscape(owner), url.PathEscape(repo), number)
	_, _, err := c.doRaw(ctx, http.MethodPatch, p, map[string]any{"state": "closed"}, nil)
	return err
}

// MarkPullManuallyMerged reports that GitHub does not support marking PRs manually merged.
func (c *Client) MarkPullManuallyMerged(_ context.Context, _, _ string, _ int, _ string, _ bool) error {
	return fmt.Errorf("%w: github does not support manually-merged pull requests", domain.ErrProtectionBlocked)
}

// ListPullReviews lists formal reviews on pull request number.
func (c *Client) ListPullReviews(ctx context.Context, owner, repo string, number int) ([]forge.PullReview, error) {
	out := make([]forge.PullReview, 0)
	const perPage = 100
	for page := 1; page <= 10; page++ {
		var batch []apiPullReview
		p := fmt.Sprintf("/repos/%s/%s/pulls/%d/reviews?per_page=%d&page=%d",
			url.PathEscape(owner), url.PathEscape(repo), number, perPage, page)
		if err := c.doJSON(ctx, http.MethodGet, p, nil, &batch); err != nil {
			return nil, err
		}
		for _, r := range batch {
			out = append(out, toPullReview(r))
		}
		if len(batch) < perPage {
			break
		}
	}
	return out, nil
}

// ListPullFiles returns all changed file paths for pull request number.
func (c *Client) ListPullFiles(ctx context.Context, owner, repo string, number int) ([]string, error) {
	out := make([]string, 0)
	seen := make(map[string]struct{})
	const perPage = 100
	for page := 1; page <= 10; page++ {
		var batch []apiPullFile
		p := fmt.Sprintf("/repos/%s/%s/pulls/%d/files?per_page=%d&page=%d",
			url.PathEscape(owner), url.PathEscape(repo), number, perPage, page)
		if err := c.doJSON(ctx, http.MethodGet, p, nil, &batch); err != nil {
			return nil, err
		}
		for _, f := range batch {
			name := strings.TrimSpace(f.Filename)
			if name == "" {
				continue
			}
			if _, ok := seen[name]; !ok {
				seen[name] = struct{}{}
				out = append(out, name)
			}
		}
		if len(batch) < perPage {
			break
		}
	}
	return out, nil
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
	mergeable := true
	if pr.Mergeable != nil {
		mergeable = *pr.Mergeable
	}
	labels := make([]forge.Label, 0, len(pr.Labels))
	for _, l := range pr.Labels {
		labels = append(labels, forge.Label{ID: l.ID, Name: l.Name, Color: l.Color})
	}
	baseRepo, headRepo := "", ""
	if pr.Base.Repo != nil {
		baseRepo = pr.Base.Repo.FullName
	}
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
		Mergeable:        mergeable,
		Merged:           pr.Merged,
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

func toPullReview(r apiPullReview) forge.PullReview {
	user := ""
	if r.User != nil {
		user = r.User.Login
	}
	state := strings.ToUpper(strings.TrimSpace(r.State))
	dismissed := false
	switch state {
	case "CHANGES_REQUESTED":
		state = "REQUEST_CHANGES"
	case "COMMENTED":
		state = "COMMENT"
	case "DISMISSED":
		dismissed = true
	}
	return forge.PullReview{
		ID:          r.ID,
		User:        user,
		State:       state,
		Dismissed:   dismissed,
		SubmittedAt: parseOptionalRFC3339(r.SubmittedAt),
	}
}

func parseOptionalRFC3339(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" || strings.HasPrefix(s, "0001-01-01") {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil && t.After(time.Unix(0, 0).UTC()) {
		return t.UTC()
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil && t.After(time.Unix(0, 0).UTC()) {
		return t.UTC()
	}
	return time.Time{}
}
