package gitea

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/GeWuYou/mergerail/internal/forge"
)

var _ forge.StatusComments = (*Client)(nil)

// ListIssueComments returns all comments on pull request or issue number.
func (c *Client) ListIssueComments(ctx context.Context, owner, repo string, number int) ([]forge.IssueComment, error) {
	// The PR issue-comment endpoint returns the full list and does not page it.
	path := fmt.Sprintf("/repos/%s/%s/issues/%d/comments", url.PathEscape(owner), url.PathEscape(repo), number)
	var comments []struct {
		ID   int64    `json:"id"`
		User *apiUser `json:"user"`
		Body string   `json:"body"`
	}
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &comments); err != nil {
		return nil, err
	}
	if comments == nil {
		return nil, errors.New("missing comment list in response")
	}
	result := make([]forge.IssueComment, 0, len(comments))
	for _, comment := range comments {
		var userID int64
		if comment.User != nil {
			userID = comment.User.ID
		}
		result = append(result, forge.IssueComment{ID: comment.ID, UserID: userID, Body: comment.Body})
	}
	return result, nil
}

// CreateStatusComment creates a status comment and distinguishes definitive rejections from unconfirmed outcomes.
func (c *Client) CreateStatusComment(ctx context.Context, owner, repo string, number int, body string) error {
	path := fmt.Sprintf("/repos/%s/%s/issues/%d/comments", url.PathEscape(owner), url.PathEscape(repo), number)
	status, _, err := c.doRaw(ctx, http.MethodPost, path, map[string]any{"body": body}, nil)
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
	path := fmt.Sprintf("/repos/%s/%s/issues/comments/%d", url.PathEscape(owner), url.PathEscape(repo), id)
	return c.doJSON(ctx, http.MethodPatch, path, map[string]any{"body": body}, nil)
}
