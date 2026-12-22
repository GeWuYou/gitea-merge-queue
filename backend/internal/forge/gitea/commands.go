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

var _ forge.CommentCommandSupport = (*Client)(nil)

type apiCollaboratorPermission struct {
	Permission string `json:"permission"`
}

// GetCollaboratorPermission queries the effective repository permission ("admin", "write", "read", or "none")
// for username on owner/repo. HTTP 404 is mapped gracefully to "none"; HTTP 403 returns ErrPermissionDenied.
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
	perm := strings.ToLower(strings.TrimSpace(res.Permission))
	if perm == "" {
		return "none", nil
	}
	return perm, nil
}

// AddCommentReaction attaches an emoji reaction (e.g. "+1", "-1", "eyes", "confused") to an issue/PR comment.
func (c *Client) AddCommentReaction(ctx context.Context, owner, repo string, commentID int64, reaction string) error {
	if commentID <= 0 {
		return fmt.Errorf("invalid comment id %d", commentID)
	}
	content := strings.TrimSpace(reaction)
	if content == "" {
		return fmt.Errorf("reaction content is required")
	}
	p := fmt.Sprintf("/repos/%s/%s/issues/comments/%d/reactions",
		url.PathEscape(owner), url.PathEscape(repo), commentID)
	return c.doJSON(ctx, http.MethodPost, p, map[string]any{"content": content}, nil)
}
