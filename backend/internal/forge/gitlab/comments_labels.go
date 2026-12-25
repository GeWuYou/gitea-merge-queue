package gitlab

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

// ListLabels returns project labels across paginated responses and caches ID-to-name mappings.
func (c *Client) ListLabels(ctx context.Context, owner, repo string) ([]forge.Label, error) {
	out := make([]forge.Label, 0)
	const perPage = 100
	for page := 1; page <= 10; page++ {
		var batch []apiLabel
		p := fmt.Sprintf("/projects/%s/labels?per_page=%d&page=%d", projectID(owner, repo), perPage, page)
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

// CreateLabel creates a project label on GitLab (ensuring a leading '#' on hex colors).
func (c *Client) CreateLabel(ctx context.Context, owner, repo, name, color, description string) (forge.Label, error) {
	col := strings.TrimSpace(color)
	if col != "" && !strings.HasPrefix(col, "#") {
		col = "#" + col
	}
	var created apiLabel
	p := fmt.Sprintf("/projects/%s/labels", projectID(owner, repo))
	payload := map[string]any{
		"name":        name,
		"color":       col,
		"description": description,
	}
	if err := c.doJSON(ctx, http.MethodPost, p, payload, &created); err != nil {
		return forge.Label{}, err
	}
	c.rememberLabel(owner, repo, created.ID, created.Name)
	return forge.Label{ID: created.ID, Name: created.Name, Color: created.Color}, nil
}

// AddIssueLabels attaches labels to a merge request by resolving label IDs to GitLab label names.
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
	p := fmt.Sprintf("/projects/%s/merge_requests/%d", projectID(owner, repo), index)
	_, _, err = c.doRaw(ctx, http.MethodPut, p, map[string]any{"add_labels": strings.Join(names, ",")}, nil)
	return err
}

// RemoveIssueLabel detaches a label from a merge request.
func (c *Client) RemoveIssueLabel(ctx context.Context, owner, repo string, index int, labelID int64) error {
	names, err := c.resolveLabelNames(ctx, owner, repo, []int64{labelID})
	if err != nil {
		return err
	}
	if len(names) == 0 {
		return nil
	}
	p := fmt.Sprintf("/projects/%s/merge_requests/%d", projectID(owner, repo), index)
	_, _, err = c.doRaw(ctx, http.MethodPut, p, map[string]any{"remove_labels": names[0]}, nil)
	return err
}

// CreateIssueComment posts a new note on a merge request.
func (c *Client) CreateIssueComment(ctx context.Context, owner, repo string, index int, body string) error {
	var created apiMRNote
	p := fmt.Sprintf("/projects/%s/merge_requests/%d/notes", projectID(owner, repo), index)
	_, _, err := c.doRaw(ctx, http.MethodPost, p, map[string]any{"body": body}, &created)
	if err == nil && created.ID > 0 {
		c.rememberNoteMR(owner, repo, created.ID, index)
	}
	return err
}

// ListIssueComments returns all non-system notes on merge request number.
func (c *Client) ListIssueComments(ctx context.Context, owner, repo string, number int) ([]forge.IssueComment, error) {
	out := make([]forge.IssueComment, 0)
	const perPage = 100
	for page := 1; page <= 10; page++ {
		var batch []apiMRNote
		p := fmt.Sprintf("/projects/%s/merge_requests/%d/notes?per_page=%d&page=%d",
			projectID(owner, repo), number, perPage, page)
		if err := c.doJSON(ctx, http.MethodGet, p, nil, &batch); err != nil {
			return nil, err
		}
		if batch == nil {
			return nil, errors.New("missing note list in response")
		}
		for _, n := range batch {
			if n.System {
				continue
			}
			c.rememberNoteMR(owner, repo, n.ID, number)
			var uid int64
			if n.Author != nil {
				uid = n.Author.ID
			}
			out = append(out, forge.IssueComment{ID: n.ID, UserID: uid, Body: n.Body})
		}
		if len(batch) < perPage {
			break
		}
	}
	return out, nil
}

// CreateStatusComment creates an MR status note and distinguishes rejections from unconfirmed writes.
func (c *Client) CreateStatusComment(ctx context.Context, owner, repo string, number int, body string) error {
	var created apiMRNote
	p := fmt.Sprintf("/projects/%s/merge_requests/%d/notes", projectID(owner, repo), number)
	status, _, err := c.doRaw(ctx, http.MethodPost, p, map[string]any{"body": body}, &created)
	if err == nil {
		if created.ID > 0 {
			c.rememberNoteMR(owner, repo, created.ID, number)
		}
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

// EditIssueComment updates an existing MR note using the cached note-to-MR mapping.
func (c *Client) EditIssueComment(ctx context.Context, owner, repo string, id int64, body string) error {
	mrIID, ok := c.lookupNoteMR(owner, repo, id)
	if !ok {
		return fmt.Errorf("%w: unknown merge request for gitlab note %d", domain.ErrNotFound, id)
	}
	p := fmt.Sprintf("/projects/%s/merge_requests/%d/notes/%d", projectID(owner, repo), mrIID, id)
	return c.doJSON(ctx, http.MethodPut, p, map[string]any{"body": body}, nil)
}

// GetCollaboratorPermission queries username's effective project permission ("admin", "write", "read", or "none").
func (c *Client) GetCollaboratorPermission(ctx context.Context, owner, repo, username string) (string, error) {
	user := strings.TrimSpace(username)
	if user == "" {
		return "none", nil
	}
	p := fmt.Sprintf("/projects/%s/members/all?query=%s", projectID(owner, repo), url.QueryEscape(user))
	var members []apiMember
	status, msg, err := c.doRaw(ctx, http.MethodGet, p, nil, &members)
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
	for _, m := range members {
		if strings.EqualFold(strings.TrimSpace(m.Username), user) {
			return accessLevelToPermission(m.AccessLevel), nil
		}
	}
	return "none", nil
}

func accessLevelToPermission(level int) string {
	switch {
	case level >= 40:
		return "admin"
	case level >= 30:
		return "write"
	case level >= 10:
		return "read"
	default:
		return "none"
	}
}

// AddCommentReaction attaches an award emoji to an MR note when the note's MR IID is known.
func (c *Client) AddCommentReaction(ctx context.Context, owner, repo string, commentID int64, reaction string) error {
	if commentID <= 0 {
		return fmt.Errorf("invalid comment id %d", commentID)
	}
	name := mapGitLabEmoji(reaction)
	if name == "" {
		return errors.New("reaction content is required")
	}
	mrIID, ok := c.lookupNoteMR(owner, repo, commentID)
	if !ok {
		return nil
	}
	p := fmt.Sprintf("/projects/%s/merge_requests/%d/notes/%d/award_emoji", projectID(owner, repo), mrIID, commentID)
	return c.doJSON(ctx, http.MethodPost, p, map[string]any{"name": name}, nil)
}

func mapGitLabEmoji(reaction string) string {
	switch strings.ToLower(strings.TrimSpace(reaction)) {
	case "+1":
		return "thumbsup"
	case "-1":
		return "thumbsdown"
	default:
		return strings.TrimSpace(reaction)
	}
}

func (c *Client) rememberLabel(owner, repo string, id int64, name string) {
	if id <= 0 || strings.TrimSpace(name) == "" {
		return
	}
	c.cacheMu.Lock()
	c.labelName[cacheKey(owner, repo, id)] = name
	c.cacheMu.Unlock()
}

func (c *Client) rememberNoteMR(owner, repo string, noteID int64, mrIID int) {
	if noteID <= 0 || mrIID <= 0 {
		return
	}
	c.cacheMu.Lock()
	c.noteMR[cacheKey(owner, repo, noteID)] = mrIID
	c.cacheMu.Unlock()
}

func (c *Client) lookupNoteMR(owner, repo string, noteID int64) (int, bool) {
	c.cacheMu.RLock()
	mrIID, ok := c.noteMR[cacheKey(owner, repo, noteID)]
	c.cacheMu.RUnlock()
	return mrIID, ok
}

func (c *Client) resolveLabelNames(ctx context.Context, owner, repo string, ids []int64) ([]string, error) {
	missing := false
	names := make([]string, 0, len(ids))
	c.cacheMu.RLock()
	for _, id := range ids {
		if n, ok := c.labelName[cacheKey(owner, repo, id)]; ok {
			names = append(names, n)
		} else {
			missing = true
		}
	}
	c.cacheMu.RUnlock()
	if !missing {
		return names, nil
	}
	if _, err := c.ListLabels(ctx, owner, repo); err != nil {
		return nil, err
	}
	names = names[:0]
	c.cacheMu.RLock()
	for _, id := range ids {
		if n, ok := c.labelName[cacheKey(owner, repo, id)]; ok {
			names = append(names, n)
		}
	}
	c.cacheMu.RUnlock()
	return names, nil
}
