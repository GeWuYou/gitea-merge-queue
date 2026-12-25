package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/railclient"
)

func diagnosticsAndQueueToolDefinitions() []toolDefinition {
	return []toolDefinition{
		{
			Name:        "mq_diagnose",
			Description: "Fetch a comprehensive AI-ready diagnostic brief combining global policy, runner pools, live queues, repo diagnostics, analytics summary, ejection reasons, and actionable tuning recommendations.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"window": map[string]any{"type": "string", "enum": []string{"24h", "7d", "30d", "all"}, "description": "Analytics time window (default 7d)"},
					"repo":   map[string]any{"type": "string", "description": "Optional owner/repo filter"},
				},
			},
		},
		{
			Name:        "mq_get_overview",
			Description: "Fetch merge queue overview status, active/queued counts, 24h throughput, and runner pool utilization.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "mq_list_runners",
			Description: "Inspect cached live Forge Actions runner topology, stale offline runner count, per-label capacity/backlog, and per-repo waiting/running job pressure.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "mq_get_analytics",
			Description: "Fetch merge queue analytics including merge success rate, automation rate, lead/wait/CI latencies, trends, ejection breakdown, and webhook telemetry.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"window": map[string]any{"type": "string", "enum": []string{"24h", "7d", "30d", "all"}},
					"repo":   map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "mq_list_queues",
			Description: "List active merge queues and items across all managed repositories, or inspect a single owner/repo queue.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"repo": map[string]any{"type": "string", "description": "Optional owner/repo to fetch a single repository queue"},
				},
			},
		},
		{
			Name:        "mq_get_queue_item_diagnostics",
			Description: "Explain one queued or completed PR attempt from local scheduler evidence. Returns a reason, observed time, evidence, and suggested read-only next step.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"repo", "pr"},
				"properties": map[string]any{
					"repo":       map[string]any{"type": "string", "description": "Repository as owner/repo"},
					"pr":         map[string]any{"type": "integer", "minimum": 1},
					"attempt_id": map[string]any{"type": "string", "format": "uuid", "description": "Exact queue history attempt UUIDv7. Defaults to current or most recent."},
				},
			},
		},
		{
			Name:        "mq_wait_pr",
			Description: "Wait for a pull request in a repository merge queue to reach a terminal state (MERGED, EJECTED, or REMOVED) using server-pushed queue invalidations with fallback polling. Returns a structured snapshot including diagnostics and failed CI job log tails, or terminal=false and timed_out=true when timeout_sec elapses.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"repo", "pr"},
				"properties": map[string]any{
					"repo":        map[string]any{"type": "string", "description": "Repository full name (owner/repo)"},
					"pr":          map[string]any{"type": "integer", "minimum": 1, "description": "Pull request number"},
					"timeout_sec": map[string]any{"type": "integer", "minimum": 1, "maximum": 300, "description": "Maximum seconds to wait before returning current state (default 60, clamped to 1..300)"},
				},
			},
		},
		{
			Name:        "mq_list_queue_history",
			Description: "List recently completed (MERGED, EJECTED, REMOVED) pull requests processed by the merge queue.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"repo":  map[string]any{"type": "string"},
					"state": map[string]any{"type": "string", "enum": []string{"MERGED", "EJECTED", "REMOVED"}},
					"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
				},
			},
		},
		{
			Name:        "mq_list_events",
			Description: "List recent merge queue audit events (enqueued, branch_updated, merged, ejected, queued_pr_ci_cancelled, policy_updated, etc.) with optional keyset cursor pagination.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"repo":   map[string]any{"type": "string"},
					"pr":     map[string]any{"type": "integer"},
					"kind":   map[string]any{"type": "string"},
					"cursor": map[string]any{"type": "string", "description": "Opaque keyset pagination cursor from next_cursor"},
					"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
					"offset": map[string]any{"type": "integer", "minimum": 0},
				},
			},
		},
	}
}

func repoAndOperateToolDefinitions() []toolDefinition {
	return []toolDefinition{
		{
			Name:        "mq_list_repos",
			Description: "List repositories accessible to the merge queue bot along with branch protection and speculative batch compatibility diagnostics.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "mq_list_available_repos",
			Description: "Discover Gitea repositories available to link (combines bot-accessible repositories and user OAuth-visible repositories).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"q": map[string]any{"type": "string", "description": "Optional substring search filter"},
				},
			},
		},
		{
			Name:        "mq_link_repo",
			Description: "Associate a Gitea repository with the merge queue (updates allowlist/denylist, optionally grants bot collaborator, attaches pool, configures override, syncs labels, or enables batch prerequisites).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"repo"},
				"properties": map[string]any{
					"repo":                       map[string]any{"type": "string", "description": "Repository full name (owner/repo)"},
					"grant_bot_collaborator":     map[string]any{"type": "boolean"},
					"bot_permission":             map[string]any{"type": "string", "enum": []string{"write", "admin"}},
					"enrollment_mode":            map[string]any{"type": "string", "enum": []string{"", "label", "auto_ready"}},
					"pool_name":                  map[string]any{"type": "string"},
					"dry_run":                    map[string]any{"type": "boolean", "description": "When true, preview linking changes without mutating policy or Forge state"},
					"policy_dry_run":             map[string]any{"type": "boolean", "description": "Set the linked repository's merge-queue dry_run override"},
					"sync_labels":                map[string]any{"type": "boolean"},
					"enable_batch_prerequisites": map[string]any{"type": "boolean"},
				},
			},
		},
		{
			Name:        "mq_unlink_repo",
			Description: "Unlink a Gitea repository from merge queue management (removes from allowlist / adds to denylist without deleting historical data).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"repo"},
				"properties": map[string]any{
					"repo": map[string]any{"type": "string", "description": "Repository full name (owner/repo)"},
				},
			},
		},
		{
			Name:        "mq_operate_queue",
			Description: "Perform a queue or repository operation: reconcile, pause, resume, abort_batch, retry, rerun_failed, promote, eject, sync_labels, or enable_batch_prereqs.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"action", "repo"},
				"properties": map[string]any{
					"action": map[string]any{
						"type": "string",
						"enum": []string{"reconcile", "pause", "resume", "abort_batch", "retry", "rerun_failed", "promote", "eject", "sync_labels", "enable_batch_prereqs"},
					},
					"repo":   map[string]any{"type": "string", "description": "Repository full name (owner/repo)"},
					"pr":     map[string]any{"type": "integer", "description": "PR number (required for retry, rerun_failed, promote, eject)"},
					"reason": map[string]any{"type": "string", "description": "Optional reason for eject"},
				},
			},
		},
	}
}

func (s *Server) callDiagnose(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		Window string `json:"window"`
		Repo   string `json:"repo"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	return s.client.DiagnosticBrief(ctx, a.Window, a.Repo)
}

func (s *Server) callGetAnalytics(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		Window string `json:"window"`
		Repo   string `json:"repo"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	return s.client.Analytics(ctx, a.Window, a.Repo)
}

func (s *Server) callListQueues(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		Repo string `json:"repo"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	if strings.TrimSpace(a.Repo) == "" {
		return s.client.ListQueues(ctx)
	}
	owner, repo, ok := splitRepo(a.Repo)
	if !ok {
		return nil, fmt.Errorf("invalid repo %q: expected owner/repo", a.Repo)
	}
	return s.client.GetRepoQueue(ctx, owner, repo)
}

func (s *Server) callGetQueueItemDiagnostics(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		Repo      string `json:"repo"`
		PR        int    `json:"pr"`
		AttemptID string `json:"attempt_id"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	owner, repo, ok := splitRepo(a.Repo)
	if !ok || a.PR < 1 {
		return nil, fmt.Errorf("repo must be owner/repo and pr must be positive")
	}
	return s.client.QueueItemDiagnostics(ctx, owner, repo, a.PR, strings.TrimSpace(a.AttemptID))
}

const (
	defaultMCPWaitTimeoutSec = 60
	minMCPWaitTimeoutSec     = 1
	maxMCPWaitTimeoutSec     = 300
)

func (s *Server) callWaitPR(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		Repo       string `json:"repo"`
		PR         int    `json:"pr"`
		TimeoutSec *int   `json:"timeout_sec"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	owner, repo, ok := splitRepo(a.Repo)
	if !ok || a.PR < 1 {
		return nil, fmt.Errorf("repo must be owner/repo and pr must be positive")
	}
	timeoutSec := defaultMCPWaitTimeoutSec
	if a.TimeoutSec != nil {
		timeoutSec = clampMCPWaitTimeoutSec(*a.TimeoutSec)
	}
	return s.client.WaitPR(ctx, owner, repo, a.PR, railclient.WaitPROptions{
		Timeout: time.Duration(timeoutSec) * time.Second,
	})
}

func clampMCPWaitTimeoutSec(sec int) int {
	if sec < minMCPWaitTimeoutSec {
		return minMCPWaitTimeoutSec
	}
	if sec > maxMCPWaitTimeoutSec {
		return maxMCPWaitTimeoutSec
	}
	return sec
}

func (s *Server) callListQueueHistory(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		Repo  string `json:"repo"`
		State string `json:"state"`
		Limit int    `json:"limit"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	return s.client.ListQueueHistory(ctx, a.Repo, a.State, a.Limit, 0)
}

func (s *Server) callListEvents(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		Repo   string `json:"repo"`
		PR     int    `json:"pr"`
		Kind   string `json:"kind"`
		Cursor string `json:"cursor"`
		Limit  int    `json:"limit"`
		Offset int    `json:"offset"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	return s.client.ListEvents(ctx, a.Repo, a.Kind, a.PR, a.Limit, a.Offset, a.Cursor)
}

func (s *Server) callListAvailableRepos(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		Q string `json:"q"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	return s.client.ListAvailableRepos(ctx, a.Q)
}

func (s *Server) callLinkRepo(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		Repo                     string  `json:"repo"`
		GrantBotCollaborator     *bool   `json:"grant_bot_collaborator"`
		BotPermission            *string `json:"bot_permission"`
		EnrollmentMode           *string `json:"enrollment_mode"`
		PoolName                 *string `json:"pool_name"`
		DryRun                   *bool   `json:"dry_run"`
		PolicyDryRun             *bool   `json:"policy_dry_run"`
		SyncLabels               *bool   `json:"sync_labels"`
		EnableBatchPrerequisites *bool   `json:"enable_batch_prerequisites"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	owner, repo, ok := splitRepo(a.Repo)
	if !ok {
		return nil, fmt.Errorf("invalid repo %q: expected owner/repo", a.Repo)
	}
	preview := a.DryRun != nil && *a.DryRun
	policyDryRun := a.PolicyDryRun
	if policyDryRun == nil && a.DryRun != nil && !*a.DryRun {
		policyDryRun = a.DryRun
	}
	req := generated.LinkRepoRequest{
		GrantBotCollaborator:     a.GrantBotCollaborator,
		PoolName:                 a.PoolName,
		DryRun:                   policyDryRun,
		SyncLabels:               a.SyncLabels,
		EnableBatchPrerequisites: a.EnableBatchPrerequisites,
	}
	if a.BotPermission != nil {
		bp := generated.LinkRepoRequestBotPermission(*a.BotPermission)
		req.BotPermission = &bp
	}
	if a.EnrollmentMode != nil {
		em := generated.LinkRepoRequestEnrollmentMode(*a.EnrollmentMode)
		req.EnrollmentMode = &em
	}
	if preview {
		return s.dryRunLinkRepo(ctx, owner, repo, req)
	}
	return s.client.LinkRepo(ctx, owner, repo, req)
}

func (s *Server) callUnlinkRepo(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		Repo string `json:"repo"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	owner, repo, ok := splitRepo(a.Repo)
	if !ok {
		return nil, fmt.Errorf("invalid repo %q: expected owner/repo", a.Repo)
	}
	return s.client.UnlinkRepo(ctx, owner, repo)
}

func (s *Server) callDeleteRepoOverride(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		Repo string `json:"repo"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	owner, repo, ok := splitRepo(a.Repo)
	if !ok {
		return nil, fmt.Errorf("invalid repo %q: expected owner/repo", a.Repo)
	}
	return s.client.DeleteRepoOverride(ctx, owner, repo)
}

func (s *Server) callOperateQueue(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		Action string `json:"action"`
		Repo   string `json:"repo"`
		PR     int    `json:"pr"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	owner, repo, ok := splitRepo(a.Repo)
	if !ok {
		return nil, fmt.Errorf("invalid repo %q: expected owner/repo", a.Repo)
	}
	switch strings.ToLower(strings.TrimSpace(a.Action)) {
	case "reconcile":
		return s.client.ReconcileRepo(ctx, owner, repo)
	case "pause":
		return s.client.PauseRepo(ctx, owner, repo)
	case "resume":
		return s.client.ResumeRepo(ctx, owner, repo)
	case "abort_batch":
		return s.client.AbortRepoBatch(ctx, owner, repo)
	case "retry":
		return s.callOperateQueuePR(ctx, owner, repo, a.PR, "retry", a.Reason)
	case "rerun_failed":
		return s.callOperateQueuePR(ctx, owner, repo, a.PR, "rerun_failed", a.Reason)
	case "promote":
		return s.callOperateQueuePR(ctx, owner, repo, a.PR, "promote", a.Reason)
	case "eject":
		return s.callOperateQueuePR(ctx, owner, repo, a.PR, "eject", a.Reason)
	case "sync_labels":
		return s.client.SyncRepoLabels(ctx, owner, repo)
	case "enable_batch_prereqs":
		return s.client.EnableRepoBatchPrerequisites(ctx, owner, repo)
	default:
		return nil, fmt.Errorf("unsupported action %q", a.Action)
	}
}

func (s *Server) callOperateQueuePR(ctx context.Context, owner, repo string, pr int, action, reason string) (any, error) {
	if pr <= 0 {
		return nil, fmt.Errorf("pr number > 0 is required for %s", action)
	}
	switch action {
	case "retry":
		return s.client.RetryPR(ctx, owner, repo, pr)
	case "rerun_failed":
		return s.client.RerunFailedPR(ctx, owner, repo, pr)
	case "promote":
		return s.client.PromotePR(ctx, owner, repo, pr)
	default:
		return s.client.EjectPR(ctx, owner, repo, pr, reason)
	}
}
