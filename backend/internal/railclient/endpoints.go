package railclient

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
)

// Health checks the server liveness endpoint.
func (c *Client) Health(ctx context.Context) (generated.HealthResponse, error) {
	var out generated.HealthResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/health", nil, &out)
	return out, err
}

// AuthStatus returns the current authentication status and caller identity.
func (c *Client) AuthStatus(ctx context.Context) (generated.AuthStatusResponse, error) {
	var out generated.AuthStatusResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/auth/me", nil, &out)
	return out, err
}

// Logout revokes the active authenticated session.
func (c *Client) Logout(ctx context.Context) (generated.ActionResult, error) {
	var out generated.ActionResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/auth/logout", nil, &out)
	return out, err
}

// CLIAuthStart initiates a browser-backed CLI authentication flow.
func (c *Client) CLIAuthStart(ctx context.Context, req generated.CLIAuthStartRequest) (generated.CLIAuthStartResponse, error) {
	var out generated.CLIAuthStartResponse
	err := c.doJSONNoAuth(ctx, http.MethodPost, "/api/v1/auth/cli/start", req, &out)
	return out, err
}

// CLIAuthExchange exchanges a loopback authorization code and PKCE verifier for CLI tokens.
func (c *Client) CLIAuthExchange(ctx context.Context, req generated.CLIAuthExchangeRequest) (generated.CLITokenResponse, error) {
	var out generated.CLITokenResponse
	err := c.doJSONNoAuth(ctx, http.MethodPost, "/api/v1/auth/cli/exchange", req, &out)
	return out, err
}

// CLIAuthPoll polls a pending device-code CLI authorization request.
func (c *Client) CLIAuthPoll(ctx context.Context, req generated.CLIAuthPollRequest) (generated.CLIAuthPollResponse, error) {
	var out generated.CLIAuthPollResponse
	err := c.doJSONNoAuth(ctx, http.MethodPost, "/api/v1/auth/cli/poll", req, &out)
	return out, err
}

// CLIAuthRefresh rotates a CLI refresh token for a fresh access and refresh token pair.
func (c *Client) CLIAuthRefresh(ctx context.Context, refreshToken string) (generated.CLITokenResponse, error) {
	var out generated.CLITokenResponse
	err := c.doJSONNoAuth(ctx, http.MethodPost, "/api/v1/auth/cli/refresh", generated.CLIRefreshRequest{
		RefreshToken: strings.TrimSpace(refreshToken),
	}, &out)
	return out, err
}

// DiagnosticBrief returns a consolidated operational diagnostic brief for the requested window and repository.
func (c *Client) DiagnosticBrief(ctx context.Context, window, repo string) (generated.DiagnosticBriefResponse, error) {
	q := url.Values{}
	if strings.TrimSpace(window) != "" {
		q.Set("window", strings.TrimSpace(window))
	}
	if strings.TrimSpace(repo) != "" {
		q.Set("repo", strings.TrimSpace(repo))
	}
	var out generated.DiagnosticBriefResponse
	err := c.doJSON(ctx, http.MethodGet, withQuery("/api/v1/diagnostics/brief", q), nil, &out)
	return out, err
}

// Overview returns the MergeRail dashboard overview summary.
func (c *Client) Overview(ctx context.Context) (generated.OverviewResponse, error) {
	var out generated.OverviewResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/overview", nil, &out)
	return out, err
}

// ListRunners returns the cached live Forge Actions runner topology and job backlog snapshot.
func (c *Client) ListRunners(ctx context.Context) (generated.RunnerTopologyResponse, error) {
	var out generated.RunnerTopologyResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/runners", nil, &out)
	return out, err
}

// Analytics returns queue throughput, latency, and outcome analytics.
func (c *Client) Analytics(ctx context.Context, window, repo string) (generated.AnalyticsResponse, error) {
	q := url.Values{}
	if strings.TrimSpace(window) != "" {
		q.Set("window", strings.TrimSpace(window))
	}
	if strings.TrimSpace(repo) != "" {
		q.Set("repo", strings.TrimSpace(repo))
	}
	var out generated.AnalyticsResponse
	err := c.doJSON(ctx, http.MethodGet, withQuery("/api/v1/analytics", q), nil, &out)
	return out, err
}

// ListQueues returns all active repository merge queues.
func (c *Client) ListQueues(ctx context.Context) (generated.QueueListResponse, error) {
	var out generated.QueueListResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/queues", nil, &out)
	return out, err
}

// GetRepoQueue returns the active merge queue view for a single repository.
func (c *Client) GetRepoQueue(ctx context.Context, owner, repo string) (generated.RepoQueueView, error) {
	var out generated.RepoQueueView
	p := fmt.Sprintf("/api/v1/queues/%s/%s", url.PathEscape(owner), url.PathEscape(repo))
	err := c.doJSON(ctx, http.MethodGet, p, nil, &out)
	return out, err
}

// QueueItemDiagnostics returns detailed failure and CI diagnostics for a queued PR attempt.
func (c *Client) QueueItemDiagnostics(ctx context.Context, owner, repo string, pr int, attemptID string) (generated.QueueItemDiagnostics, error) {
	var out generated.QueueItemDiagnostics
	path := fmt.Sprintf("/api/v1/queues/%s/%s/items/%d/diagnostics", url.PathEscape(owner), url.PathEscape(repo), pr)
	query := url.Values{}
	if id := strings.TrimSpace(attemptID); id != "" {
		query.Set("attempt_id", id)
	}
	err := c.doJSON(ctx, http.MethodGet, withQuery(path, query), nil, &out)
	return out, err
}

// ListQueueHistory lists historical terminal merge queue attempts.
func (c *Client) ListQueueHistory(ctx context.Context, repo, state string, limit, offset int) (generated.QueueHistoryResponse, error) {
	q := url.Values{}
	if strings.TrimSpace(repo) != "" {
		q.Set("repo", strings.TrimSpace(repo))
	}
	if strings.TrimSpace(state) != "" {
		q.Set("state", strings.TrimSpace(state))
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if offset > 0 {
		q.Set("offset", strconv.Itoa(offset))
	}
	var out generated.QueueHistoryResponse
	err := c.doJSON(ctx, http.MethodGet, withQuery("/api/v1/queues/history", q), nil, &out)
	return out, err
}

// ReconcileAll triggers reconciliation across all managed repositories.
func (c *Client) ReconcileAll(ctx context.Context) (generated.ActionResult, error) {
	var out generated.ActionResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/queues/reconcile-all", nil, &out)
	return out, err
}

// ReconcileRepo triggers reconciliation for a single repository queue.
func (c *Client) ReconcileRepo(ctx context.Context, owner, repo string) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/queues/%s/%s/reconcile", url.PathEscape(owner), url.PathEscape(repo))
	err := c.doJSON(ctx, http.MethodPost, p, nil, &out)
	return out, err
}

// PauseRepo pauses queue processing for a single repository.
func (c *Client) PauseRepo(ctx context.Context, owner, repo string) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/queues/%s/%s/pause", url.PathEscape(owner), url.PathEscape(repo))
	err := c.doJSON(ctx, http.MethodPost, p, nil, &out)
	return out, err
}

// ResumeRepo resumes queue processing for a single repository.
func (c *Client) ResumeRepo(ctx context.Context, owner, repo string) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/queues/%s/%s/resume", url.PathEscape(owner), url.PathEscape(repo))
	err := c.doJSON(ctx, http.MethodPost, p, nil, &out)
	return out, err
}

// AbortRepoBatch aborts an active speculative batch for a repository.
func (c *Client) AbortRepoBatch(ctx context.Context, owner, repo string) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/queues/%s/%s/batch/abort", url.PathEscape(owner), url.PathEscape(repo))
	err := c.doJSON(ctx, http.MethodPost, p, nil, &out)
	return out, err
}

// RetryPR re-enqueues or retries a pull request in a repository queue.
func (c *Client) RetryPR(ctx context.Context, owner, repo string, pr int) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/queues/%s/%s/items/%d/retry", url.PathEscape(owner), url.PathEscape(repo), pr)
	err := c.doJSON(ctx, http.MethodPost, p, nil, &out)
	return out, err
}

// RerunFailedPR triggers a rerun of failed CI Actions jobs for an active queue item or its active batch.
func (c *Client) RerunFailedPR(ctx context.Context, owner, repo string, pr int) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/queues/%s/%s/items/%d/rerun-failed", url.PathEscape(owner), url.PathEscape(repo), pr)
	err := c.doJSON(ctx, http.MethodPost, p, nil, &out)
	return out, err
}

// PromotePR moves a queued pull request to the front of its repository queue.
func (c *Client) PromotePR(ctx context.Context, owner, repo string, pr int) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/queues/%s/%s/items/%d/promote", url.PathEscape(owner), url.PathEscape(repo), pr)
	err := c.doJSON(ctx, http.MethodPost, p, nil, &out)
	return out, err
}

// EjectPR removes a pull request from a repository queue with an optional reason.
func (c *Client) EjectPR(ctx context.Context, owner, repo string, pr int, reason string) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/queues/%s/%s/items/%d/eject", url.PathEscape(owner), url.PathEscape(repo), pr)
	var body any
	if strings.TrimSpace(reason) != "" {
		r := strings.TrimSpace(reason)
		body = generated.EjectRequest{Reason: &r}
	}
	err := c.doJSON(ctx, http.MethodPost, p, body, &out)
	return out, err
}

// ListRepos returns linked repository diagnostics and webhook status.
func (c *Client) ListRepos(ctx context.Context) (generated.RepoDiagnosticsListResponse, error) {
	var out generated.RepoDiagnosticsListResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/repos", nil, &out)
	return out, err
}

// ListAvailableRepos discovers forge repositories available to link with MergeRail.
func (c *Client) ListAvailableRepos(ctx context.Context, query string) (generated.AvailableReposResponse, error) {
	q := url.Values{}
	if strings.TrimSpace(query) != "" {
		q.Set("q", strings.TrimSpace(query))
	}
	var out generated.AvailableReposResponse
	err := c.doJSON(ctx, http.MethodGet, withQuery("/api/v1/repos/available", q), nil, &out)
	return out, err
}

// LinkRepo connects a forge repository to MergeRail.
func (c *Client) LinkRepo(ctx context.Context, owner, repo string, req generated.LinkRepoRequest) (generated.LinkRepoResponse, error) {
	var out generated.LinkRepoResponse
	p := fmt.Sprintf("/api/v1/repos/%s/%s/link", url.PathEscape(owner), url.PathEscape(repo))
	err := c.doJSON(ctx, http.MethodPost, p, req, &out)
	return out, err
}

// UnlinkRepo disconnects a managed repository from MergeRail.
func (c *Client) UnlinkRepo(ctx context.Context, owner, repo string) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/repos/%s/%s/link", url.PathEscape(owner), url.PathEscape(repo))
	err := c.doJSON(ctx, http.MethodDelete, p, nil, &out)
	return out, err
}

// SyncRepoLabels ensures required MergeRail labels exist in a linked repository.
func (c *Client) SyncRepoLabels(ctx context.Context, owner, repo string) (generated.SyncLabelsResponse, error) {
	var out generated.SyncLabelsResponse
	p := fmt.Sprintf("/api/v1/repos/%s/%s/sync-labels", url.PathEscape(owner), url.PathEscape(repo))
	err := c.doJSON(ctx, http.MethodPost, p, nil, &out)
	return out, err
}

// EnableRepoBatchPrerequisites configures repository prerequisites required for batch testing.
func (c *Client) EnableRepoBatchPrerequisites(ctx context.Context, owner, repo string) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/repos/%s/%s/enable-batch-prerequisites", url.PathEscape(owner), url.PathEscape(repo))
	err := c.doJSON(ctx, http.MethodPost, p, nil, &out)
	return out, err
}

// GetGlobalPolicy retrieves the current global MergeRail policy.
func (c *Client) GetGlobalPolicy(ctx context.Context) (generated.GlobalPolicy, error) {
	var out generated.GlobalPolicy
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/policies/global", nil, &out)
	return out, err
}

// UpdateGlobalPolicy replaces the global MergeRail policy using optimistic CAS versioning.
func (c *Client) UpdateGlobalPolicy(ctx context.Context, gp generated.GlobalPolicy) (generated.GlobalPolicy, error) {
	var out generated.GlobalPolicy
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/policies/global", gp, &out)
	return out, err
}

// ListRunnerPools lists configured CI runner pools.
func (c *Client) ListRunnerPools(ctx context.Context) (generated.RunnerPoolListResponse, error) {
	var out generated.RunnerPoolListResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/policies/pools", nil, &out)
	return out, err
}

// UpsertRunnerPool creates or updates a named CI runner pool.
func (c *Client) UpsertRunnerPool(ctx context.Context, name string, req generated.RunnerPool) (generated.RunnerPool, error) {
	var out generated.RunnerPool
	p := fmt.Sprintf("/api/v1/policies/pools/%s", url.PathEscape(name))
	err := c.doJSON(ctx, http.MethodPut, p, req, &out)
	return out, err
}

// DeleteRunnerPool deletes a named CI runner pool.
func (c *Client) DeleteRunnerPool(ctx context.Context, name string) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/policies/pools/%s", url.PathEscape(name))
	err := c.doJSON(ctx, http.MethodDelete, p, nil, &out)
	return out, err
}

// ListRepoOverrides lists all repository-specific policy overrides.
func (c *Client) ListRepoOverrides(ctx context.Context) (generated.RepoOverrideListResponse, error) {
	var out generated.RepoOverrideListResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/policies/repos", nil, &out)
	return out, err
}

// UpsertRepoOverride creates or updates a repository-specific policy override.
func (c *Client) UpsertRepoOverride(ctx context.Context, owner, repo string, ov generated.RepoOverride) (generated.RepoOverride, error) {
	var out generated.RepoOverride
	ov.RepoFullName = owner + "/" + repo
	p := fmt.Sprintf("/api/v1/policies/repos/%s/%s", url.PathEscape(owner), url.PathEscape(repo))
	err := c.doJSON(ctx, http.MethodPut, p, ov, &out)
	return out, err
}

// DeleteRepoOverride deletes a repository-specific policy override.
func (c *Client) DeleteRepoOverride(ctx context.Context, owner, repo string) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/policies/repos/%s/%s", url.PathEscape(owner), url.PathEscape(repo))
	err := c.doJSON(ctx, http.MethodDelete, p, nil, &out)
	return out, err
}
