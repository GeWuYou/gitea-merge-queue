package github

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/GeWuYou/mergerail/internal/forge"
)

// GetCombinedStatus aggregates GitHub Check Runs and Commit Statuses for sha into a normalized CombinedStatus.
func (c *Client) GetCombinedStatus(ctx context.Context, owner, repo, sha string) (forge.CombinedStatus, error) {
	statusPath := fmt.Sprintf("/repos/%s/%s/commits/%s/status",
		url.PathEscape(owner), url.PathEscape(repo), url.PathEscape(sha))
	var legacy apiCombinedStatus
	legacyErr := c.doJSON(ctx, http.MethodGet, statusPath, nil, &legacy)

	checksPath := fmt.Sprintf("/repos/%s/%s/commits/%s/check-runs?per_page=100",
		url.PathEscape(owner), url.PathEscape(repo), url.PathEscape(sha))
	var checkRuns apiCheckRunsResponse
	checksErr := c.doJSON(ctx, http.MethodGet, checksPath, nil, &checkRuns)

	if legacyErr != nil && checksErr != nil {
		return forge.CombinedStatus{}, legacyErr
	}

	statuses := make([]forge.CommitStatus, 0, len(legacy.Statuses)+len(checkRuns.CheckRuns))
	if checksErr == nil {
		for _, cr := range checkRuns.CheckRuns {
			statuses = append(statuses, checkRunToCommitStatus(cr))
		}
	}
	if legacyErr == nil {
		for _, st := range legacy.Statuses {
			var creatorID int64
			if st.Creator != nil {
				creatorID = st.Creator.ID
			}
			statuses = append(statuses, forge.CommitStatus{
				CreatorID:   creatorID,
				Context:     st.Context,
				Status:      normalizeCommitStatusState(st.State),
				Description: st.Description,
				TargetURL:   st.TargetURL,
			})
		}
	}

	return forge.CombinedStatus{
		State:      aggregateCombinedState(statuses, legacy.State),
		TotalCount: len(statuses),
		Statuses:   statuses,
	}, nil
}

func checkRunToCommitStatus(cr apiCheckRun) forge.CommitStatus {
	var creatorID int64
	if cr.App != nil {
		creatorID = cr.App.ID
	}
	desc := ""
	if cr.Output != nil {
		desc = strings.TrimSpace(cr.Output.Title)
		if desc == "" {
			desc = strings.TrimSpace(cr.Output.Summary)
		}
	}
	if desc == "" {
		desc = strings.TrimSpace(cr.Conclusion)
		if desc == "" {
			desc = strings.TrimSpace(cr.Status)
		}
	}
	return forge.CommitStatus{
		CreatorID:   creatorID,
		Context:     cr.Name,
		Status:      normalizeCheckRunStatus(cr.Status, cr.Conclusion),
		Description: desc,
		TargetURL:   cr.HTMLURL,
	}
}

func normalizeCheckRunStatus(status, conclusion string) string {
	if !strings.EqualFold(strings.TrimSpace(status), "completed") {
		return "pending"
	}
	switch strings.ToLower(strings.TrimSpace(conclusion)) {
	case "success", "neutral", "skipped":
		return "success"
	case "failure", "timed_out", "action_required", "cancelled", "stale":
		return "failure"
	default:
		return "pending"
	}
}

func normalizeCommitStatusState(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "success":
		return "success"
	case "failure":
		return "failure"
	case "error":
		return "error"
	default:
		return "pending"
	}
}

func aggregateCombinedState(statuses []forge.CommitStatus, fallback string) string {
	if len(statuses) == 0 {
		if strings.TrimSpace(fallback) != "" {
			return normalizeCommitStatusState(fallback)
		}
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

// ListActionRuns returns recent GitHub Actions workflow runs for owner/repo.
func (c *Client) ListActionRuns(ctx context.Context, owner, repo string, limit int) ([]forge.ActionRun, error) {
	if limit <= 0 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}
	var raw apiActionRunsResponse
	p := fmt.Sprintf("/repos/%s/%s/actions/runs?per_page=%d", url.PathEscape(owner), url.PathEscape(repo), limit)
	if err := c.doJSON(ctx, http.MethodGet, p, nil, &raw); err != nil {
		return nil, err
	}
	out := make([]forge.ActionRun, 0, len(raw.WorkflowRuns))
	for _, r := range raw.WorkflowRuns {
		pulls := make([]int, 0, len(r.PullRequests))
		for _, pr := range r.PullRequests {
			pulls = append(pulls, pr.Number)
		}
		out = append(out, forge.ActionRun{
			PullNumbers: pulls,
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

// ListActionRunJobs lists jobs belonging to a GitHub Actions workflow run.
func (c *Client) ListActionRunJobs(ctx context.Context, owner, repo string, runID int64) ([]forge.ActionJob, error) {
	const perPage = 100
	out := make([]forge.ActionJob, 0)
	for page := 1; page <= 5; page++ {
		var raw apiActionJobsResponse
		p := fmt.Sprintf("/repos/%s/%s/actions/runs/%d/jobs?per_page=%d&page=%d",
			url.PathEscape(owner), url.PathEscape(repo), runID, perPage, page)
		if err := c.doJSON(ctx, http.MethodGet, p, nil, &raw); err != nil {
			return nil, err
		}
		for _, j := range raw.Jobs {
			out = append(out, forge.ActionJob{
				ID:          j.ID,
				Name:        j.Name,
				Status:      j.Status,
				Conclusion:  j.Conclusion,
				HTMLURL:     j.HTMLURL,
				Labels:      append([]string(nil), j.Labels...),
				RunnerID:    j.RunnerID,
				RunnerName:  j.RunnerName,
				CreatedAt:   parseOptionalRFC3339(j.CreatedAt),
				StartedAt:   parseOptionalRFC3339(j.StartedAt),
				CompletedAt: parseOptionalRFC3339(j.CompletedAt),
			})
		}
		if len(raw.Jobs) < perPage {
			break
		}
	}
	return out, nil
}

// CancelActionRun cancels an active GitHub Actions workflow run.
func (c *Client) CancelActionRun(ctx context.Context, owner, repo string, runID int64) error {
	p := fmt.Sprintf("/repos/%s/%s/actions/runs/%d/cancel", url.PathEscape(owner), url.PathEscape(repo), runID)
	_, _, err := c.doRaw(ctx, http.MethodPost, p, nil, nil)
	return err
}

// RerunActionRun triggers a rerun of a GitHub Actions workflow run.
func (c *Client) RerunActionRun(ctx context.Context, owner, repo string, runID int64) error {
	p := fmt.Sprintf("/repos/%s/%s/actions/runs/%d/rerun", url.PathEscape(owner), url.PathEscape(repo), runID)
	_, _, err := c.doRaw(ctx, http.MethodPost, p, nil, nil)
	return err
}
