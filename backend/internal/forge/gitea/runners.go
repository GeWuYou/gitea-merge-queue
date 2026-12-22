package gitea

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

var _ forge.RunnerInspector = (*Client)(nil)

type flexLabels []string

func (f *flexLabels) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*f = nil
		return nil
	}
	var rawElems []json.RawMessage
	if err := json.Unmarshal(trimmed, &rawElems); err != nil {
		return err
	}
	seen := make(map[string]struct{}, len(rawElems))
	out := make([]string, 0, len(rawElems))
	for _, elem := range rawElems {
		elem = bytes.TrimSpace(elem)
		if len(elem) == 0 {
			continue
		}
		var name string
		if elem[0] == '"' {
			if err := json.Unmarshal(elem, &name); err != nil {
				continue
			}
		} else {
			var obj struct {
				Name string `json:"name"`
			}
			if err := json.Unmarshal(elem, &obj); err != nil {
				continue
			}
			name = obj.Name
		}
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		key := strings.ToLower(name)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, name)
	}
	*f = out
	return nil
}

type flexTime struct {
	t time.Time
}

func (f *flexTime) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		f.t = time.Time{}
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		f.t = parseOptionalRFC3339(s)
		return nil
	}
	var sec int64
	if err := json.Unmarshal(trimmed, &sec); err == nil && sec > 0 {
		f.t = time.Unix(sec, 0).UTC()
	}
	return nil
}

type apiActionRunner struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Status     string     `json:"status"`
	Busy       bool       `json:"busy"`
	Ephemeral  bool       `json:"ephemeral"`
	Version    string     `json:"version"`
	Labels     flexLabels `json:"labels"`
	LastOnline flexTime   `json:"last_online"`
	UpdatedAt  flexTime   `json:"updated_at"`
}

type apiActionJob struct {
	ID           int64      `json:"id"`
	RunID        int64      `json:"run_id"`
	Name         string     `json:"name"`
	Status       string     `json:"status"`
	Labels       flexLabels `json:"labels"`
	RunnerID     int64      `json:"runner_id"`
	RunnerName   string     `json:"runner_name"`
	RepoFullName string     `json:"repo_full_name"`
	HTMLURL      string     `json:"html_url"`
	Repository   *struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
	CreatedAt flexTime `json:"created_at"`
	StartedAt flexTime `json:"started_at"`
}

// ListAdminRunners returns global Actions runners visible to instance administrators.
func (c *Client) ListAdminRunners(ctx context.Context) ([]forge.ActionRunner, error) {
	return c.listRunners(ctx, "/admin/actions/runners?limit=50", "admin")
}

// ListOrgRunners returns organization-scoped Actions runners for org.
func (c *Client) ListOrgRunners(ctx context.Context, org string) ([]forge.ActionRunner, error) {
	p := fmt.Sprintf("/orgs/%s/actions/runners?limit=50", url.PathEscape(org))
	return c.listRunners(ctx, p, "org")
}

// ListRepoRunners returns repository-scoped Actions runners for owner/repo.
func (c *Client) ListRepoRunners(ctx context.Context, owner, repo string) ([]forge.ActionRunner, error) {
	p := fmt.Sprintf("/repos/%s/%s/actions/runners?limit=50", url.PathEscape(owner), url.PathEscape(repo))
	return c.listRunners(ctx, p, "repo")
}

// ListAdminJobs returns recent Actions jobs across the instance filtered by optional status.
func (c *Client) ListAdminJobs(ctx context.Context, status string, limit int) ([]forge.ActionQueuedJob, error) {
	p := buildJobsPath("/admin/actions/jobs", status, limit)
	return c.listJobs(ctx, p, "")
}

// ListRepoJobs returns recent Actions jobs for owner/repo filtered by optional status.
func (c *Client) ListRepoJobs(ctx context.Context, owner, repo, status string, limit int) ([]forge.ActionQueuedJob, error) {
	base := fmt.Sprintf("/repos/%s/%s/actions/jobs", url.PathEscape(owner), url.PathEscape(repo))
	p := buildJobsPath(base, status, limit)
	return c.listJobs(ctx, p, owner+"/"+repo)
}

func buildJobsPath(basePath, status string, limit int) string {
	if limit <= 0 {
		limit = 50
	}
	if limit > 100 {
		limit = 100
	}
	q := url.Values{}
	q.Set("sort", "id")
	q.Set("order", "desc")
	q.Set("limit", strconv.Itoa(limit))
	if norm := normalizeGiteaJobStatus(status); norm != "" {
		q.Set("status", norm)
	}
	return basePath + "?" + q.Encode()
}

func normalizeGiteaJobStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "queued":
		return "queued"
	case "in_progress", "running":
		return "in_progress"
	case "waiting":
		return "waiting"
	case "completed":
		return "completed"
	default:
		return ""
	}
}

func (c *Client) listRunners(ctx context.Context, path, scope string) ([]forge.ActionRunner, error) {
	var raw json.RawMessage
	status, msg, err := c.doRaw(ctx, http.MethodGet, path, nil, &raw)
	if err != nil {
		if status == http.StatusForbidden {
			return nil, fmt.Errorf("%w: %s", domain.ErrPermissionDenied, msg)
		}
		return nil, err
	}
	items, err := decodeRunnerList(raw)
	if err != nil {
		return nil, fmt.Errorf("decode gitea runners %s: %w", path, err)
	}
	out := make([]forge.ActionRunner, 0, len(items))
	for _, r := range items {
		st := strings.ToLower(strings.TrimSpace(r.Status))
		online := st == "online" || st == "active" || st == "idle" || r.Busy
		if st == "" {
			if online {
				st = "online"
			} else {
				st = "offline"
			}
		}
		lastOnline := r.LastOnline.t
		if lastOnline.IsZero() {
			lastOnline = r.UpdatedAt.t
		}
		out = append(out, forge.ActionRunner{
			ID:         r.ID,
			Name:       strings.TrimSpace(r.Name),
			Scope:      scope,
			Labels:     append([]string(nil), r.Labels...),
			Status:     st,
			Busy:       r.Busy,
			Online:     online,
			Ephemeral:  r.Ephemeral,
			Version:    strings.TrimSpace(r.Version),
			LastOnline: lastOnline,
		})
	}
	return out, nil
}

func (c *Client) listJobs(ctx context.Context, path, defaultRepo string) ([]forge.ActionQueuedJob, error) {
	var raw json.RawMessage
	status, msg, err := c.doRaw(ctx, http.MethodGet, path, nil, &raw)
	if err != nil {
		if status == http.StatusForbidden {
			return nil, fmt.Errorf("%w: %s", domain.ErrPermissionDenied, msg)
		}
		return nil, err
	}
	items, err := decodeJobList(raw)
	if err != nil {
		return nil, fmt.Errorf("decode gitea jobs %s: %w", path, err)
	}
	out := make([]forge.ActionQueuedJob, 0, len(items))
	for _, j := range items {
		repoFull := strings.TrimSpace(j.RepoFullName)
		if repoFull == "" && j.Repository != nil {
			repoFull = strings.TrimSpace(j.Repository.FullName)
		}
		if repoFull == "" {
			repoFull = parseRepoFromActionURL(j.HTMLURL)
		}
		if repoFull == "" {
			repoFull = defaultRepo
		}
		out = append(out, forge.ActionQueuedJob{
			ID:           j.ID,
			RepoFullName: repoFull,
			RunID:        j.RunID,
			Name:         strings.TrimSpace(j.Name),
			Status:       strings.ToLower(strings.TrimSpace(j.Status)),
			Labels:       append([]string(nil), j.Labels...),
			RunnerID:     j.RunnerID,
			RunnerName:   strings.TrimSpace(j.RunnerName),
			CreatedAt:    j.CreatedAt.t,
			StartedAt:    j.StartedAt.t,
		})
	}
	return out, nil
}

func decodeRunnerList(raw json.RawMessage) ([]apiActionRunner, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	if trimmed[0] == '[' {
		var list []apiActionRunner
		return list, json.Unmarshal(trimmed, &list)
	}
	var env struct {
		Runners []apiActionRunner `json:"runners"`
	}
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return nil, err
	}
	return env.Runners, nil
}

func decodeJobList(raw json.RawMessage) ([]apiActionJob, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	if trimmed[0] == '[' {
		var list []apiActionJob
		return list, json.Unmarshal(trimmed, &list)
	}
	var env struct {
		Jobs         []apiActionJob `json:"jobs"`
		WorkflowJobs []apiActionJob `json:"workflow_jobs"`
	}
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return nil, err
	}
	if len(env.Jobs) > 0 {
		return env.Jobs, nil
	}
	return env.WorkflowJobs, nil
}

func parseRepoFromActionURL(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) >= 3 && parts[2] == "actions" && parts[0] != "" && parts[1] != "" {
		return parts[0] + "/" + parts[1]
	}
	return ""
}
