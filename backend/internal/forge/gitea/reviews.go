package gitea

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/forge"
)

var _ forge.PullReviewInspector = (*Client)(nil)

type apiPullReview struct {
	ID          int64    `json:"id"`
	User        *apiUser `json:"user"`
	State       string   `json:"state"`
	Dismissed   bool     `json:"dismissed"`
	SubmittedAt string   `json:"submitted_at"`
}

// ListPullReviews lists all reviews on pull request number for owner/repo.
func (c *Client) ListPullReviews(ctx context.Context, owner, repo string, number int) ([]forge.PullReview, error) {
	out := make([]forge.PullReview, 0)
	const limit = 50
	for page := 1; page <= 20; page++ {
		var batch []apiPullReview
		p := fmt.Sprintf("/repos/%s/%s/pulls/%d/reviews?limit=%d&page=%d",
			url.PathEscape(owner), url.PathEscape(repo), number, limit, page)
		if err := c.doJSON(ctx, http.MethodGet, p, nil, &batch); err != nil {
			return nil, err
		}
		for _, r := range batch {
			out = append(out, toPullReview(r))
		}
		if len(batch) < limit {
			break
		}
	}
	return out, nil
}

func toPullReview(r apiPullReview) forge.PullReview {
	user := ""
	if r.User != nil {
		user = r.User.Login
	}
	var submitted time.Time
	if raw := strings.TrimSpace(r.SubmittedAt); raw != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, raw); err == nil {
			submitted = parsed.UTC()
		}
	}
	return forge.PullReview{
		ID:          r.ID,
		User:        user,
		State:       strings.ToUpper(strings.TrimSpace(r.State)),
		Dismissed:   r.Dismissed,
		SubmittedAt: submitted,
	}
}
