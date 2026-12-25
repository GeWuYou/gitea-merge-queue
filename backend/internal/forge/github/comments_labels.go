package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

// ListLabels returns repository labels across paginated responses and caches label ID-to-name mappings.
func (c *Client) ListLabels(ctx context.Context, owner, repo string) ([]forge.Label, error) {
	out := make([]forge.Label, 0)
	const perPage = 100
	for page := 1; page <= 10; page++ {
		var batch []apiLabel
		p := fmt.Sprintf("/repos/%s/%s/labels?per_page=%d&page=%d",
			url.PathEscape(owner), url.PathEscape(repo), perPage, page)
		if err := c.doJSON(ctx, http.MethodGet, p, nil, &batch); err != nil {
			return nil, err
		}
		for _, l := range batch {
			c.rememberLabel(owner, repo, l.ID, l.Name)
			out = append(out, forge.Label{ID: l.ID, Name: l.Name, Color: l.Color})
		}
		if len(batch) < perPage {
			break
		}
	}
	return out, nil
}

// CreateLabel creates a repository label on GitHub (stripping any leading '#' from color).
func (c *Client) CreateLabel(ctx context.Context, owner, repo, name, color, description string) (forge.Label, error) {
	var created apiLabel
	p := fmt.Sprintf("/repos/%s/%s/labels", url.PathEscape(owner), url.PathEscape(repo))
	payload := map[string]any{
		"name":        name,
		"color":       strings.TrimPrefix(strings.TrimSpace(color), "#"),
		"description": description,
	}
	if err := c.doJSON(ctx, http.MethodPost, p, payload, &created); err != nil {
		return forge.Label{}, err
	}
	c.rememberLabel(owner, repo, created.ID, created.Name)
	return forge.Label{ID: created.ID, Name: created.Name, Color: created.Color}, nil
}

// AddIssueLabels attaches labels to an issue or pull request by resolving label IDs to GitHub label names.
func (c *Client) AddIssueLabels(ctx context.Context, owner, repo string, index int, labelIDs []int64) error {
	if len(labelIDs) == 0 {
		return nil
	}
	names, err := c.resolveLabelNames(ctx, owner, repo, labelIDs)
	if err != nil {
		return err
	}
	if len(names) == 0 {
		return nil
	}
	p := fmt.Sprintf("/repos/%s/%s/issues/%d/labels", url.PathEscape(owner), url.PathEscape(repo), index)
	_, _, err = c.doRaw(ctx, http.MethodPost, p, map[string]any{"labels": names}, nil)
	return err
}

// RemoveIssueLabel detaches a label from an issue or pull request, ignoring 404 responses.
func (c *Client) RemoveIssueLabel(ctx context.Context, owner, repo string, index int, labelID int64) error {
	names, err := c.resolveLabelNames(ctx, owner, repo, []int64{labelID})
	if err != nil {
		return err
	}
	if len(names) == 0 {
		return nil
	}
	p := fmt.Sprintf("/repos/%s/%s/issues/%d/labels/%s",
		url.PathEscape(owner), url.PathEscape(repo), index, url.PathEscape(names[0]))
	status, _, err := c.doRaw(ctx, http.MethodDelete, p, nil, nil)
	if status == http.StatusNotFound {
		return nil
	}
	return err
}

// CreateIssueComment posts a new comment on an issue or pull request.
func (c *Client) CreateIssueComment(ctx context.Context, owner, repo string, index int, body string) error {
	p := fmt.Sprintf("/repos/%s/%s/issues/%d/comments", url.PathEscape(owner), url.PathEscape(repo), index)
	_, _, err := c.doRaw(ctx, http.MethodPost, p, map[string]any{"body": body}, nil)
	return err
}

// ListIssueComments returns all comments on pull request or issue number.
func (c *Client) ListIssueComments(ctx context.Context, owner, repo string, number int) ([]forge.IssueComment, error) {
	out := make([]forge.IssueComment, 0)
	const perPage = 100
	for page := 1; page <= 10; page++ {
		var batch []apiIssueComment
		p := fmt.Sprintf("/repos/%s/%s/issues/%d/comments?per_page=%d&page=%d",
			url.PathEscape(owner), url.PathEscape(repo), number, perPage, page)
		if err := c.doJSON(ctx, http.MethodGet, p, nil, &batch); err != nil {
			return nil, err
		}
		if batch == nil {
			return nil, errors.New("missing comment list in response")
		}
		for _, cm := range batch {
			var uid int64
			if cm.User != nil {
				uid = cm.User.ID
			}
			out = append(out, forge.IssueComment{ID: cm.ID, UserID: uid, Body: cm.Body})
		}
		if len(batch) < perPage {
			break
		}
	}
	return out, nil
}

// CreateStatusComment creates a status comment and distinguishes rejections from unconfirmed writes.
func (c *Client) CreateStatusComment(ctx context.Context, owner, repo string, number int, body string) error {
	p := fmt.Sprintf("/repos/%s/%s/issues/%d/comments", url.PathEscape(owner), url.PathEscape(repo), number)
	status, _, err := c.doRaw(ctx, http.MethodPost, p, map[string]any{"body": body}, nil)
	if err == nil {
		if status == http.StatusCreated {
			return nil
		}
		return forge.ErrCommentCreateUnconfirmed
	}
	switch status {
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound,
		http.StatusMethodNotAllowed, http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType,
		http.StatusUnprocessableEntity, http.StatusLocked, http.StatusTooManyRequests:
		return err
	default:
		return fmt.Errorf("%w: %w", forge.ErrCommentCreateUnconfirmed, err)
	}
}

// EditIssueComment replaces the body of an existing issue or pull request comment.
func (c *Client) EditIssueComment(ctx context.Context, owner, repo string, id int64, body string) error {
	p := fmt.Sprintf("/repos/%s/%s/issues/comments/%d", url.PathEscape(owner), url.PathEscape(repo), id)
	return c.doJSON(ctx, http.MethodPatch, p, map[string]any{"body": body}, nil)
}

// GetCollaboratorPermission queries username's repository permission ("admin", "write", "read", or "none").
func (c *Client) GetCollaboratorPermission(ctx context.Context, owner, repo, username string) (string, error) {
	user := strings.TrimSpace(username)
	if user == "" {
		return "none", nil
	}
	p := fmt.Sprintf("/repos/%s/%s/collaborators/%s/permission",
		url.PathEscape(owner), url.PathEscape(repo), url.PathEscape(user))
	var res apiCollaboratorPermission
	status, msg, err := c.doRaw(ctx, http.MethodGet, p, nil, &res)
	if err != nil {
		switch status {
		case http.StatusNotFound:
			return "none", nil
		case http.StatusForbidden:
			return "", fmt.Errorf("%w: %s", domain.ErrPermissionDenied, msg)
		default:
			return "", err
		}
	}
	switch strings.ToLower(strings.TrimSpace(res.Permission)) {
	case "admin":
		return "admin", nil
	case "maintain", "write":
		return "write", nil
	case "triage", "read":
		return "read", nil
	default:
		return "none", nil
	}
}

// AddCommentReaction attaches a reaction (e.g. "+1", "-1", "eyes", "confused") to an issue/PR comment.
func (c *Client) AddCommentReaction(ctx context.Context, owner, repo string, commentID int64, reaction string) error {
	if commentID <= 0 {
		return fmt.Errorf("invalid comment id %d", commentID)
	}
	content := strings.TrimSpace(reaction)
	if content == "" {
		return errors.New("reaction content is required")
	}
	p := fmt.Sprintf("/repos/%s/%s/issues/comments/%d/reactions",
		url.PathEscape(owner), url.PathEscape(repo), commentID)
	return c.doJSON(ctx, http.MethodPost, p, map[string]any{"content": content}, nil)
}

func (c *Client) rememberLabel(owner, repo string, id int64, name string) {
	if id <= 0 || strings.TrimSpace(name) == "" {
		return
	}
	key := labelCacheKey(owner, repo, id)
	c.labelMu.Lock()
	c.labelName[key] = name
	c.labelMu.Unlock()
}

func (c *Client) resolveLabelNames(ctx context.Context, owner, repo string, ids []int64) ([]string, error) {
	missing := false
	names := make([]string, 0, len(ids))
	c.labelMu.RLock()
	for _, id := range ids {
		if n, ok := c.labelName[labelCacheKey(owner, repo, id)]; ok {
			names = append(names, n)
		} else {
			missing = true
		}
	}
	c.labelMu.RUnlock()
	if !missing {
		return names, nil
	}
	if _, err := c.ListLabels(ctx, owner, repo); err != nil {
		return nil, err
	}
	names = names[:0]
	c.labelMu.RLock()
	for _, id := range ids {
		if n, ok := c.labelName[labelCacheKey(owner, repo, id)]; ok {
			names = append(names, n)
		}
	}
	c.labelMu.RUnlock()
	return names, nil
}

func labelCacheKey(owner, repo string, id int64) string {
	return strings.ToLower(strings.TrimSpace(owner)+"/"+strings.TrimSpace(repo)) + ":" + strconv.FormatInt(id, 10)
}
