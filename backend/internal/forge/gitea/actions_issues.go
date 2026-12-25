package gitea

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/forge"
)

// GetCombinedStatus returns the aggregated commit status for sha.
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

// ListActionRuns returns recent Gitea Actions workflow runs for owner/repo.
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

// ListActionRunJobs lists the jobs belonging to a workflow run (paginated up to 300 jobs,
// keeping the latest attempt per job name when Gitea returns historical rerun rows).
func (c *Client) ListActionRunJobs(ctx context.Context, owner, repo string, runID int64) ([]forge.ActionJob, error) {
	const limit = 50
	out := make([]forge.ActionJob, 0)
	for page := 1; page <= 6; page++ {
		var raw struct {
			Jobs []struct {
				ID          int64    `json:"id"`
				Name        string   `json:"name"`
				Status      string   `json:"status"`
				Conclusion  string   `json:"conclusion"`
				HTMLURL     string   `json:"html_url"`
				Labels      []string `json:"labels"`
				RunnerID    int64    `json:"runner_id"`
				RunnerName  string   `json:"runner_name"`
				CreatedAt   string   `json:"created_at"`
				StartedAt   string   `json:"started_at"`
				CompletedAt string   `json:"completed_at"`
			} `json:"jobs"`
		}
		p := fmt.Sprintf("/repos/%s/%s/actions/runs/%d/jobs?limit=%d&page=%d",
			url.PathEscape(owner), url.PathEscape(repo), runID, limit, page)
		if err := c.doJSON(ctx, http.MethodGet, p, nil, &raw); err != nil {
			return nil, err
		}
		for _, job := range raw.Jobs {
			labels := append([]string(nil), job.Labels...)
			out = append(out, forge.ActionJob{
				ID:          job.ID,
				Name:        job.Name,
				Status:      job.Status,
				Conclusion:  job.Conclusion,
				HTMLURL:     job.HTMLURL,
				Labels:      labels,
				RunnerID:    job.RunnerID,
				RunnerName:  job.RunnerName,
				CreatedAt:   parseOptionalRFC3339(job.CreatedAt),
				StartedAt:   parseOptionalRFC3339(job.StartedAt),
				CompletedAt: parseOptionalRFC3339(job.CompletedAt),
			})
		}
		if len(raw.Jobs) < limit {
			break
		}
	}
	return dedupeActionJobsByLatestAttempt(out), nil
}

func dedupeActionJobsByLatestAttempt(jobs []forge.ActionJob) []forge.ActionJob {
	if len(jobs) <= 1 {
		return jobs
	}
	bestIdxByName := make(map[string]int, len(jobs))
	bestIdxByID := make(map[int64]int, len(jobs))
	for i, j := range jobs {
		key := strings.ToLower(strings.TrimSpace(j.Name))
		if key != "" {
			if prev, exists := bestIdxByName[key]; !exists || j.ID > jobs[prev].ID || (j.ID == jobs[prev].ID && i > prev) {
				bestIdxByName[key] = i
			}
			continue
		}
		if j.ID > 0 {
			bestIdxByID[j.ID] = i
		}
	}
	res := make([]forge.ActionJob, 0, len(jobs))
	for i, j := range jobs {
		key := strings.ToLower(strings.TrimSpace(j.Name))
		if key != "" {
			if bestIdxByName[key] == i {
				res = append(res, j)
			}
			continue
		}
		if j.ID <= 0 || bestIdxByID[j.ID] == i {
			res = append(res, j)
		}
	}
	return res
}

func parseOptionalRFC3339(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" || strings.HasPrefix(s, "0001-01-01") {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		if !t.After(time.Unix(0, 0).UTC()) {
			return time.Time{}
		}
		return t.UTC()
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		if !t.After(time.Unix(0, 0).UTC()) {
			return time.Time{}
		}
		return t.UTC()
	}
	return time.Time{}
}

// CancelActionRun cancels an active Gitea Actions workflow run.
func (c *Client) CancelActionRun(ctx context.Context, owner, repo string, runID int64) error {
	p := fmt.Sprintf("/repos/%s/%s/actions/runs/%d/cancel", url.PathEscape(owner), url.PathEscape(repo), runID)
	_, _, err := c.doRaw(ctx, http.MethodPost, p, nil, nil)
	return err
}

// RerunActionRun triggers a rerun of a Gitea Actions workflow run.
func (c *Client) RerunActionRun(ctx context.Context, owner, repo string, runID int64) error {
	p := fmt.Sprintf("/repos/%s/%s/actions/runs/%d/rerun", url.PathEscape(owner), url.PathEscape(repo), runID)
	_, _, err := c.doRaw(ctx, http.MethodPost, p, nil, nil)
	return err
}

// ListLabels returns repository labels across paginated responses.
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

// CreateLabel creates a repository label.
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

// AddIssueLabels attaches one or more labels to an issue or pull request.
func (c *Client) AddIssueLabels(ctx context.Context, owner, repo string, index int, labelIDs []int64) error {
	if len(labelIDs) == 0 {
		return nil
	}
	p := fmt.Sprintf("/repos/%s/%s/issues/%d/labels", url.PathEscape(owner), url.PathEscape(repo), index)
	_, _, err := c.doRaw(ctx, http.MethodPost, p, map[string]any{"labels": labelIDs}, nil)
	return err
}

// RemoveIssueLabel detaches a label from an issue or pull request, ignoring 404 responses.
func (c *Client) RemoveIssueLabel(ctx context.Context, owner, repo string, index int, labelID int64) error {
	p := fmt.Sprintf("/repos/%s/%s/issues/%d/labels/%s",
		url.PathEscape(owner), url.PathEscape(repo), index, strconv.FormatInt(labelID, 10))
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
