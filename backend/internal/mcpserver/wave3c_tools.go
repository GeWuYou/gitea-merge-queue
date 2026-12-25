package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/railclient"
)

func wave3CToolDefinitions() []toolDefinition {
	return []toolDefinition{
		{
			Name:        "mq_get_flaky_jobs",
			Description: "Fetch the aggregated flaky CI job leaderboard with retry counts, failed job counts, and suggested retry glob patterns.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"window": map[string]any{"type": "string", "enum": []string{"24h", "7d", "30d", "all"}, "description": "Analytics time window (default 7d)"},
					"repo":   map[string]any{"type": "string", "description": "Optional owner/repo filter"},
					"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": 100, "description": "Max jobs to return (default 20)"},
				},
			},
		},
		{
			Name:        "mq_simulate_policy",
			Description: "Run a strictly read-only dry-run simulation of 4-layer effective policy resolution, field provenance, PR eligibility, dependency cycles, merge freeze status, and candidate batch grouping.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"repo"},
				"properties": map[string]any{
					"repo":           map[string]any{"type": "string", "description": "Repository full name (owner/repo)"},
					"base_branch":    map[string]any{"type": "string", "description": "Optional base branch filter"},
					"draft_override": map[string]any{"type": "object", "description": "Optional unsaved RepoOverride JSON object to simulate as a draft layer"},
				},
			},
		},
		{
			Name:        "mq_list_webhook_deliveries",
			Description: "List recent inbound Forge webhook deliveries for dead-letter queue inspection (filtered by caller repository scope).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"repo":    map[string]any{"type": "string", "description": "Optional repository filter"},
					"event":   map[string]any{"type": "string", "description": "Optional webhook event filter"},
					"outcome": map[string]any{"type": "string", "description": "Optional outcome filter (accepted, ignored, invalid_signature, failed)"},
					"limit":   map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
					"offset":  map[string]any{"type": "integer", "minimum": 0},
				},
			},
		},
		{
			Name:        "mq_get_webhook_delivery",
			Description: "Inspect one recorded inbound webhook delivery by its numeric ID, including the redacted payload JSON.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"id"},
				"properties": map[string]any{
					"id": map[string]any{"type": "integer", "minimum": 1, "description": "Numeric webhook delivery record ID"},
				},
			},
		},
		{
			Name:        "mq_replay_webhook_delivery",
			Description: "Replay a stored inbound webhook delivery payload through the webhook processor without HMAC re-verification (operator only).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"id"},
				"properties": map[string]any{
					"id": map[string]any{"type": "integer", "minimum": 1, "description": "Numeric webhook delivery record ID"},
				},
			},
		},
		{
			Name:        "mq_rotate_api_token",
			Description: "Rotate an active non-revoked service API token by UUIDv7 ID, minting a new secret inheriting role/scopes/allowed_repos and revoking the old token.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"id"},
				"properties": map[string]any{
					"id": map[string]any{"type": "string", "format": "uuid", "description": "API token UUIDv7 identifier"},
				},
			},
		},
		{
			Name:        "mq_list_system_backups",
			Description: "List SQLite backup archives stored in the managed backups directory with optional PRAGMA quick_check verification (admin only).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"verify": map[string]any{"type": "boolean", "description": "Run read-only PRAGMA quick_check on each backup file (default false)"},
				},
			},
		},
		{
			Name:        "mq_create_diagnostics_bundle",
			Description: "Generate a redacted JSON diagnostic bundle combining overview, diagnostic brief, analytics, flaky jobs, runner topology, and up to 50 recent events.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"window": map[string]any{"type": "string", "enum": []string{"24h", "7d", "30d", "all"}, "description": "Analytics time window (default 7d)"},
					"repo":   map[string]any{"type": "string", "description": "Optional owner/repo filter"},
				},
			},
		},
	}
}

func (s *Server) callWave3CTool(ctx context.Context, name string, rawArgs json.RawMessage) (any, bool, error) {
	handlers := map[string]toolHandler{
		"mq_get_flaky_jobs":            s.callGetFlakyJobs,
		"mq_simulate_policy":           s.callSimulatePolicy,
		"mq_list_webhook_deliveries":   s.callListWebhookDeliveries,
		"mq_get_webhook_delivery":      s.callGetWebhookDelivery,
		"mq_replay_webhook_delivery":   s.callReplayWebhookDelivery,
		"mq_rotate_api_token":          s.callRotateAPIToken,
		"mq_list_system_backups":       s.callListSystemBackups,
		"mq_create_diagnostics_bundle": s.callCreateDiagnosticsBundle,
	}
	fn, ok := handlers[name]
	if !ok {
		return nil, false, nil
	}
	res, err := fn(ctx, rawArgs)
	return res, true, err
}

func (s *Server) callGetFlakyJobs(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		Window string `json:"window"`
		Repo   string `json:"repo"`
		Limit  int    `json:"limit"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	return s.client.GetFlakyJobs(ctx, a.Window, a.Repo, a.Limit)
}

func (s *Server) callSimulatePolicy(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		Repo          string                  `json:"repo"`
		BaseBranch    *string                 `json:"base_branch"`
		DraftOverride *generated.RepoOverride `json:"draft_override"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	owner, repo, ok := splitRepo(a.Repo)
	if !ok {
		return nil, fmt.Errorf("invalid repo %q: expected owner/repo", a.Repo)
	}
	return s.client.SimulatePolicy(ctx, generated.PolicySimulateRequest{
		Repo:          owner + "/" + repo,
		BaseBranch:    a.BaseBranch,
		DraftOverride: a.DraftOverride,
	})
}

func (s *Server) callListWebhookDeliveries(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		Repo    string `json:"repo"`
		Event   string `json:"event"`
		Outcome string `json:"outcome"`
		Limit   int    `json:"limit"`
		Offset  int    `json:"offset"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	return s.client.ListWebhookDeliveries(ctx, railclient.WebhookDeliveryQuery{
		Repo:    a.Repo,
		Event:   a.Event,
		Outcome: a.Outcome,
		Limit:   a.Limit,
		Offset:  a.Offset,
	})
}

func (s *Server) callGetWebhookDelivery(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	if a.ID <= 0 {
		return nil, fmt.Errorf("id must be positive")
	}
	return s.client.GetWebhookDelivery(ctx, a.ID)
}

func (s *Server) callReplayWebhookDelivery(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	if a.ID <= 0 {
		return nil, fmt.Errorf("id must be positive")
	}
	return s.client.ReplayWebhookDelivery(ctx, a.ID)
}

func (s *Server) callRotateAPIToken(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	if strings.TrimSpace(a.ID) == "" {
		return nil, fmt.Errorf("id is required")
	}
	return s.client.RotateAPIToken(ctx, strings.TrimSpace(a.ID))
}

func (s *Server) callListSystemBackups(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		Verify bool `json:"verify"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	return s.client.ListSystemBackups(ctx, a.Verify)
}

func (s *Server) callCreateDiagnosticsBundle(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		Window string `json:"window"`
		Repo   string `json:"repo"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	var req generated.DiagnosticsBundleRequest
	if w := strings.TrimSpace(a.Window); w != "" {
		v := generated.DiagnosticsBundleRequestWindow(w)
		req.Window = &v
	}
	if r := strings.TrimSpace(a.Repo); r != "" {
		req.Repo = &r
	}
	return s.client.CreateDiagnosticsBundle(ctx, req)
}
