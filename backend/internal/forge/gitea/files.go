package gitea

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/GeWuYou/mergerail/internal/forge"
)

var _ forge.PullFilesInspector = (*Client)(nil)

type apiPullFile struct {
	Filename string `json:"filename"`
}

// ListPullFiles returns the list of changed file paths for pull request number.
func (c *Client) ListPullFiles(ctx context.Context, owner, repo string, number int) ([]string, error) {
	out := make([]string, 0)
	seen := make(map[string]struct{})
	const limit = 50
	for page := 1; page <= 20; page++ {
		var batch []apiPullFile
		p := fmt.Sprintf("/repos/%s/%s/pulls/%d/files?limit=%d&page=%d",
			url.PathEscape(owner), url.PathEscape(repo), number, limit, page)
		if err := c.doJSON(ctx, http.MethodGet, p, nil, &batch); err != nil {
			return nil, err
		}
		for _, f := range batch {
			name := strings.TrimSpace(f.Filename)
			if name == "" {
				continue
			}
			if _, exists := seen[name]; exists {
				continue
			}
			seen[name] = struct{}{}
			out = append(out, name)
		}
		if len(batch) < limit {
			break
		}
	}
	return out, nil
}
