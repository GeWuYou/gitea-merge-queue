package gitlab

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/GeWuYou/mergerail/internal/forge"
)

// GetCombinedStatus aggregates GitLab commit statuses (and pipeline fallback) for sha.
func (c *Client) GetCombinedStatus(ctx context.Context, owner, repo, sha string) (forge.CombinedStatus, error) {
	p := fmt.Sprintf("/projects/%s/repository/commits/%s/statuses?per_page=100",
		projectID(owner, repo), url.PathEscape(sha))
	var raw []apiCommitStatus
	if err := c.doJSON(ctx, http.MethodGet, p, nil, &raw); err != nil {
		return forge.CombinedStatus{}, err
	}
	statuses := make([]forge.CommitStatus, 0, len(raw))
	for _, st := range raw {
		var creatorID int64
		if st.Author != nil {
			creatorID = st.Author.ID
		}
		statuses = append(statuses, forge.CommitStatus{
			CreatorID:   creatorID,
			Context:     st.Name,
			Status:      normalizeGitLabCommitStatus(st.Status),
			Description: st.Description,
			TargetURL:   st.TargetURL,
		})
	}
	if len(statuses) == 0 {
		if synth, ok := c.fallbackPipelineStatus(ctx, owner, repo, sha); ok {
			statuses = append(statuses, synth)
		}
	}
	return forge.CombinedStatus{
		State:      aggregateCombinedState(statuses),
		TotalCount: len(statuses),
		Statuses:   statuses,
	}, nil
}

func (c *Client) fallbackPipelineStatus(ctx context.Context, owner, repo, sha string) (forge.CommitStatus, bool) {
	p := fmt.Sprintf("/projects/%s/pipelines?sha=%s&per_page=5", projectID(owner, repo), url.QueryEscape(sha))
	var pipelines []apiPipeline
	if err := c.doJSON(ctx, http.MethodGet, p, nil, &pipelines); err != nil || len(pipelines) == 0 {
		return forge.CommitStatus{}, false
	}
	latest := pipelines[0]
	return forge.CommitStatus{
		Context:     "gitlab-ci/pipeline",
		Status:      normalizeGitLabCommitStatus(latest.Status),
		Description: latest.Status,
		TargetURL:   latest.WebURL,
	}, true
}

// ListActionRuns returns recent GitLab pipelines mapped into normalized forge.ActionRun values.
func (c *Client) ListActionRuns(ctx context.Context, owner, repo string, limit int) ([]forge.ActionRun, error) {
	if limit <= 0 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}
	var raw []apiPipeline
	p := fmt.Sprintf("/projects/%s/pipelines?per_page=%d", projectID(owner, repo), limit)
	if err := c.doJSON(ctx, http.MethodGet, p, nil, &raw); err != nil {
		return nil, err
	}
	out := make([]forge.ActionRun, 0, len(raw))
	for _, pl := range raw {
		runNum := pl.IID
		if runNum <= 0 {
			runNum = pl.ID
		}
		status, conclusion := normalizeGitLabPipelineState(pl.Status)
		out = append(out, forge.ActionRun{
			ID:         pl.ID,
			RunNumber:  runNum,
			Path:       "gitlab-ci",
			Event:      mapGitLabPipelineSource(pl.Source),
			Status:     status,
			Conclusion: conclusion,
			HeadBranch: pl.Ref,
			HeadSHA:    pl.SHA,
			HTMLURL:    pl.WebURL,
		})
	}
	return out, nil
}

// ListActionRunJobs lists jobs belonging to a GitLab pipeline.
func (c *Client) ListActionRunJobs(ctx context.Context, owner, repo string, runID int64) ([]forge.ActionJob, error) {
	const perPage = 100
	out := make([]forge.ActionJob, 0)
	for page := 1; page <= 5; page++ {
		var raw []apiPipelineJob
		p := fmt.Sprintf("/projects/%s/pipelines/%d/jobs?per_page=%d&page=%d",
			projectID(owner, repo), runID, perPage, page)
		if err := c.doJSON(ctx, http.MethodGet, p, nil, &raw); err != nil {
			return nil, err
		}
		for _, j := range raw {
			status, conclusion := normalizeGitLabPipelineState(j.Status)
			var runnerID int64
			var runnerName string
			if j.Runner != nil {
				runnerID = j.Runner.ID
				runnerName = firstNonEmpty(j.Runner.Description, j.Runner.Name)
			}
			out = append(out, forge.ActionJob{
				ID:          j.ID,
				Name:        j.Name,
				Status:      status,
				Conclusion:  conclusion,
				HTMLURL:     j.WebURL,
				Labels:      append([]string(nil), j.TagList...),
				RunnerID:    runnerID,
				RunnerName:  runnerName,
				CreatedAt:   parseOptionalRFC3339(j.CreatedAt),
				StartedAt:   parseOptionalRFC3339(j.StartedAt),
				CompletedAt: parseOptionalRFC3339(j.FinishedAt),
			})
		}
		if len(raw) < perPage {
			break
		}
	}
	return out, nil
}

// CancelActionRun cancels an active GitLab pipeline.
func (c *Client) CancelActionRun(ctx context.Context, owner, repo string, runID int64) error {
	p := fmt.Sprintf("/projects/%s/pipelines/%d/cancel", projectID(owner, repo), runID)
	_, _, err := c.doRaw(ctx, http.MethodPost, p, nil, nil)
	return err
}

// RerunActionRun retries a GitLab pipeline.
func (c *Client) RerunActionRun(ctx context.Context, owner, repo string, runID int64) error {
	p := fmt.Sprintf("/projects/%s/pipelines/%d/retry", projectID(owner, repo), runID)
	_, _, err := c.doRaw(ctx, http.MethodPost, p, nil, nil)
	return err
}

func normalizeGitLabCommitStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "success", "skipped":
		return "success"
	case "failed", "canceled", "cancelled":
		return "failure"
	default:
		return "pending"
	}
}

func normalizeGitLabPipelineState(raw string) (status, conclusion string) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "success":
		return "completed", "success"
	case "failed":
		return "completed", "failure"
	case "canceled", "cancelled":
		return "completed", "cancelled"
	case "skipped":
		return "completed", "skipped"
	case "running":
		return "in_progress", ""
	case "manual":
		return "waiting", ""
	default:
		return "queued", ""
	}
}

func mapGitLabPipelineSource(source string) string {
	switch strings.ToLower(strings.TrimSpace(source)) {
	case "merge_request_event":
		return "pull_request"
	case "":
		return "pull_request"
	default:
		return strings.ToLower(strings.TrimSpace(source))
	}
}

func aggregateCombinedState(statuses []forge.CommitStatus) string {
	if len(statuses) == 0 {
		return "pending"
	}
	hasPending := false
	hasError := false
	for _, st := range statuses {
		switch st.Status {
		case "failure":
			return "failure"
		case "error":
			hasError = true
		case "pending":
			hasPending = true
		}
	}
	if hasError {
		return "error"
	}
	if hasPending {
		return "pending"
	}
	return "success"
}
