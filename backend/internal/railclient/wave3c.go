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

// WebhookDeliveryQuery describes query parameters for GET /api/v1/webhooks/deliveries.
type WebhookDeliveryQuery struct {
	Repo    string
	Event   string
	Outcome string
	Limit   int
	Offset  int
}

// GetFlakyJobs returns the aggregated flaky CI job leaderboard with suggested retry glob patterns.
func (c *Client) GetFlakyJobs(ctx context.Context, window, repo string, limit int) (generated.FlakyJobsResponse, error) {
	q := url.Values{}
	if w := strings.TrimSpace(window); w != "" {
		q.Set("window", w)
	}
	if r := strings.TrimSpace(repo); r != "" {
		q.Set("repo", r)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var out generated.FlakyJobsResponse
	err := c.doJSON(ctx, http.MethodGet, withQuery("/api/v1/analytics/flaky-jobs", q), nil, &out)
	return out, err
}

// SimulatePolicy runs a strictly read-only dry-run simulation of effective policy and batch grouping.
func (c *Client) SimulatePolicy(ctx context.Context, req generated.PolicySimulateRequest) (generated.PolicySimulationResponse, error) {
	var out generated.PolicySimulationResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/policies/simulate", req, &out)
	return out, err
}

// ListWebhookDeliveries lists recent inbound Forge webhook deliveries for dead-letter inspection.
func (c *Client) ListWebhookDeliveries(ctx context.Context, query WebhookDeliveryQuery) (generated.WebhookDeliveryListResponse, error) {
	q := url.Values{}
	if v := strings.TrimSpace(query.Repo); v != "" {
		q.Set("repo", v)
	}
	if v := strings.TrimSpace(query.Event); v != "" {
		q.Set("event", v)
	}
	if v := strings.TrimSpace(query.Outcome); v != "" {
		q.Set("outcome", v)
	}
	if query.Limit > 0 {
		q.Set("limit", strconv.Itoa(query.Limit))
	}
	if query.Offset > 0 {
		q.Set("offset", strconv.Itoa(query.Offset))
	}
	var out generated.WebhookDeliveryListResponse
	err := c.doJSON(ctx, http.MethodGet, withQuery("/api/v1/webhooks/deliveries", q), nil, &out)
	return out, err
}

// GetWebhookDelivery inspects one recorded inbound webhook delivery including its redacted payload.
func (c *Client) GetWebhookDelivery(ctx context.Context, id int64) (generated.WebhookDeliveryDetail, error) {
	var out generated.WebhookDeliveryDetail
	p := fmt.Sprintf("/api/v1/webhooks/deliveries/%d", id)
	err := c.doJSON(ctx, http.MethodGet, p, nil, &out)
	return out, err
}

// ReplayWebhookDelivery replays a stored inbound webhook delivery payload.
func (c *Client) ReplayWebhookDelivery(ctx context.Context, id int64) (generated.ActionResult, error) {
	var out generated.ActionResult
	p := fmt.Sprintf("/api/v1/webhooks/deliveries/%d/replay", id)
	err := c.doJSON(ctx, http.MethodPost, p, nil, &out)
	return out, err
}

// RotateAPIToken rotates an active service API token, returning the newly minted plaintext secret once.
func (c *Client) RotateAPIToken(ctx context.Context, id string) (generated.CreateAPITokenResponse, error) {
	var out generated.CreateAPITokenResponse
	p := fmt.Sprintf("/api/v1/auth/tokens/%s/rotate", url.PathEscape(strings.TrimSpace(id)))
	err := c.doJSON(ctx, http.MethodPost, p, nil, &out)
	return out, err
}

// ListSystemBackups lists SQLite backup archives in the managed backups directory.
func (c *Client) ListSystemBackups(ctx context.Context, verify bool) (generated.SystemBackupListResponse, error) {
	q := url.Values{}
	if verify {
		q.Set("verify", "true")
	}
	var out generated.SystemBackupListResponse
	err := c.doJSON(ctx, http.MethodGet, withQuery("/api/v1/system/backups", q), nil, &out)
	return out, err
}

// CreateDiagnosticsBundle generates a redacted JSON diagnostic bundle for offline triage and support.
func (c *Client) CreateDiagnosticsBundle(ctx context.Context, req generated.DiagnosticsBundleRequest) (generated.DiagnosticsBundleResponse, error) {
	var out generated.DiagnosticsBundleResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/diagnostics/bundle", req, &out)
	return out, err
}
