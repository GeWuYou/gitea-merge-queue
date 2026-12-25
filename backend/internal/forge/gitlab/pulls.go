package gitlab

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

// ListOpenPulls returns all opened merge requests for owner/repo.
func (c *Client) ListOpenPulls(ctx context.Context, owner, repo string) ([]forge.PullRequest, error) {
	out := make([]forge.PullRequest, 0)
	const perPage = 100
	for page := 1; page <= 10; page++ {
		var batch []apiMergeRequest
		p := fmt.Sprintf("/projects/%s/merge_requests?state=opened&per_page=%d&page=%d",
			projectID(owner, repo), perPage, page)
		if err := c.doJSON(ctx, http.MethodGet, p, nil, &batch); err != nil {
			return nil, err
		}
		for _, mr := range batch {
			out = append(out, toPR(owner, repo, mr))
		}
		if len(batch) < perPage {
			break
		}
	}
	return out, nil
}

// GetPull fetches a single merge request by IID.
func (c *Client) GetPull(ctx context.Context, owner, repo string, number int) (forge.PullRequest, error) {
	var mr apiMergeRequest
	p := fmt.Sprintf("/projects/%s/merge_requests/%d", projectID(owner, repo), number)
	if err := c.doJSON(ctx, http.MethodGet, p, nil, &mr); err != nil {
		return forge.PullRequest{}, err
	}
	return toPR(owner, repo, mr), nil
}

// UpdatePullBranch triggers a GitLab merge request rebase against its target branch.
func (c *Client) UpdatePullBranch(ctx context.Context, owner, repo string, number int, _ string) error {
	p := fmt.Sprintf("/projects/%s/merge_requests/%d/rebase", projectID(owner, repo), number)
	status, msg, err := c.doRaw(ctx, http.MethodPut, p, nil, nil)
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

// MergePull merges a merge request using GitLab's REST v4 merge endpoint.
func (c *Client) MergePull(ctx context.Context, owner, repo string, number int, opts forge.MergeOptions) (string, error) {
	payload := map[string]any{
		"should_remove_source_branch": opts.DeleteBranchAfterMerge,
		"squash":                      strings.EqualFold(strings.TrimSpace(opts.Method), "squash"),
	}
	if sha := strings.TrimSpace(opts.HeadCommitID); sha != "" {
		payload["sha"] = sha
	}
	if msg := buildMergeMessage(opts); msg != "" {
		if strings.EqualFold(strings.TrimSpace(opts.Method), "squash") {
			payload["squash_commit_message"] = msg
		} else {
			payload["merge_commit_message"] = msg
		}
	}
	p := fmt.Sprintf("/projects/%s/merge_requests/%d/merge", projectID(owner, repo), number)
	var merged apiMergeRequest
	status, msg, err := c.doRaw(ctx, http.MethodPut, p, payload, &merged)
	if err != nil {
		return "", classifyMergeError(status, msg, err)
	}
	if strings.EqualFold(merged.State, "merged") {
		if sha := firstNonEmpty(merged.MergeCommitSHA, merged.SquashCommitSHA); sha != "" {
			return sha, nil
		}
	}
	pr, err := c.GetPull(ctx, owner, repo, number)
	if err != nil {
		return "", fmt.Errorf("%w: readback merged MR !%d: %w", domain.ErrMergeOutcomeUnknown, number, err)
	}
	if !pr.Merged {
		return "", fmt.Errorf("%w: merge API accepted MR !%d but it is not yet marked merged", domain.ErrMergeOutcomeUnknown, number)
	}
	return pr.MergeCommitSHA, nil
}

func buildMergeMessage(opts forge.MergeOptions) string {
	t := strings.TrimSpace(opts.Title)
	m := strings.TrimSpace(opts.Message)
	if t == "" {
		return m
	}
	if m == "" {
		return t
	}
	return t + "\n\n" + m
}

func classifyMergeError(status int, msg string, err error) error {
	if status == 0 || status == http.StatusRequestTimeout || status >= 500 {
		return fmt.Errorf("%w: %w", domain.ErrMergeOutcomeUnknown, err)
	}
	switch status {
	case http.StatusConflict:
		return fmt.Errorf("%w: %s", domain.ErrHeadDrift, msg)
	case http.StatusMethodNotAllowed, http.StatusNotAcceptable, http.StatusUnprocessableEntity:
		if strings.Contains(strings.ToLower(msg), "conflict") {
			return fmt.Errorf("%w: %s", domain.ErrMergeConflict, msg)
		}
		return fmt.Errorf("%w: %s", domain.ErrProtectionBlocked, msg)
	case http.StatusForbidden:
		return fmt.Errorf("%w: %s", domain.ErrPermissionDenied, msg)
	default:
		return err
	}
}

// CreatePull creates a merge request from head into base with optional labels.
func (c *Client) CreatePull(ctx context.Context, owner, repo, title, body, head, base string, labelIDs []int64) (forge.PullRequest, error) {
	payload := map[string]any{
		"source_branch": head,
		"target_branch": base,
		"title":         title,
		"description":   body,
	}
	if len(labelIDs) > 0 {
		names, err := c.resolveLabelNames(ctx, owner, repo, labelIDs)
		if err != nil {
			return forge.PullRequest{}, err
		}
		if len(names) > 0 {
			payload["labels"] = strings.Join(names, ",")
		}
	}
	var created apiMergeRequest
	p := fmt.Sprintf("/projects/%s/merge_requests", projectID(owner, repo))
	if err := c.doJSON(ctx, http.MethodPost, p, payload, &created); err != nil {
		return forge.PullRequest{}, err
	}
	return toPR(owner, repo, created), nil
}

// ClosePull closes a merge request without merging it.
func (c *Client) ClosePull(ctx context.Context, owner, repo string, number int) error {
	p := fmt.Sprintf("/projects/%s/merge_requests/%d", projectID(owner, repo), number)
	_, _, err := c.doRaw(ctx, http.MethodPut, p, map[string]any{"state_event": "close"}, nil)
	return err
}

// MarkPullManuallyMerged reports that GitLab does not support marking MRs manually merged.
func (c *Client) MarkPullManuallyMerged(_ context.Context, _, _ string, _ int, _ string, _ bool) error {
	return fmt.Errorf("%w: gitlab does not support manually-merged merge requests", domain.ErrProtectionBlocked)
}

// ListPullReviews lists merge request approvals and non-system comment notes.
func (c *Client) ListPullReviews(ctx context.Context, owner, repo string, number int) ([]forge.PullReview, error) {
	out := make([]forge.PullReview, 0)
	var approvals apiMRApprovals
	p := fmt.Sprintf("/projects/%s/merge_requests/%d/approvals", projectID(owner, repo), number)
	status, _, err := c.doRaw(ctx, http.MethodGet, p, nil, &approvals)
	if err != nil && status != http.StatusNotFound {
		return nil, err
	}
	for _, entry := range approvals.ApprovedBy {
		if entry.User == nil || strings.TrimSpace(entry.User.Username) == "" {
			continue
		}
		out = append(out, forge.PullReview{
			ID:    entry.User.ID,
			User:  entry.User.Username,
			State: "APPROVED",
		})
	}
	var notes []apiMRNote
	notesPath := fmt.Sprintf("/projects/%s/merge_requests/%d/notes?per_page=100", projectID(owner, repo), number)
	if notesErr := c.doJSON(ctx, http.MethodGet, notesPath, nil, &notes); notesErr == nil {
		for _, n := range notes {
			if n.System || n.Author == nil || strings.TrimSpace(n.Author.Username) == "" {
				continue
			}
			c.rememberNoteMR(owner, repo, n.ID, number)
			out = append(out, forge.PullReview{
				ID:          n.ID,
				User:        n.Author.Username,
				State:       "COMMENT",
				SubmittedAt: parseOptionalRFC3339(n.CreatedAt),
			})
		}
	}
	return out, nil
}

// ListPullFiles returns changed file paths for merge request number via /merge_requests/{iid}/changes.
func (c *Client) ListPullFiles(ctx context.Context, owner, repo string, number int) ([]string, error) {
	var raw apiMRChanges
	p := fmt.Sprintf("/projects/%s/merge_requests/%d/changes", projectID(owner, repo), number)
	if err := c.doJSON(ctx, http.MethodGet, p, nil, &raw); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(raw.Changes))
	seen := make(map[string]struct{}, len(raw.Changes))
	for _, ch := range raw.Changes {
		name := firstNonEmpty(ch.NewPath, ch.OldPath)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; !ok {
			seen[name] = struct{}{}
			out = append(out, name)
		}
	}
	return out, nil
}

func toPR(owner, repo string, mr apiMergeRequest) forge.PullRequest {
	author := ""
	if mr.Author != nil {
		author = mr.Author.Username
	}
	state := "open"
	merged := false
	switch strings.ToLower(strings.TrimSpace(mr.State)) {
	case "merged":
		state = "closed"
		merged = true
	case "closed":
		state = "closed"
	}
	baseSHA, headSHA := "", strings.TrimSpace(mr.SHA)
	if mr.DiffRefs != nil {
		baseSHA = strings.TrimSpace(mr.DiffRefs.BaseSHA)
		if headSHA == "" {
			headSHA = strings.TrimSpace(mr.DiffRefs.HeadSHA)
		}
	}
	mergeable := !mr.HasConflicts &&
		!strings.EqualFold(mr.MergeStatus, "cannot_be_merged") &&
		!strings.EqualFold(mr.DetailedMergeStatus, "conflict")
	labels := make([]forge.Label, 0, len(mr.Labels))
	for _, name := range mr.Labels {
		labels = append(labels, forge.Label{Name: name})
	}
	fullName := strings.Trim(owner, "/") + "/" + strings.Trim(repo, "/")
	headRepo := ""
	if mr.SourceProjectID == 0 || mr.SourceProjectID == mr.TargetProjectID {
		headRepo = fullName
	}
	return forge.PullRequest{
		Number:           mr.IID,
		State:            state,
		Title:            mr.Title,
		Body:             mr.Description,
		Author:           author,
		Draft:            mr.Draft || mr.WorkInProgress,
		Mergeable:        mergeable,
		Merged:           merged,
		MergeBase:        baseSHA,
		MergeCommitSHA:   firstNonEmpty(mr.MergeCommitSHA, mr.SquashCommitSHA),
		BaseBranch:       mr.TargetBranch,
		BaseSHA:          baseSHA,
		BaseRepoFullName: fullName,
		HeadBranch:       mr.SourceBranch,
		HeadSHA:          headSHA,
		HeadRepoFullName: headRepo,
		HTMLURL:          mr.WebURL,
		Labels:           labels,
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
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
