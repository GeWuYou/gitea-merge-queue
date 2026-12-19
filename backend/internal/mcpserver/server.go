package mcpserver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/railclient"
)

const (
	protocolVersion       = "2024-11-05"
	LatestProtocolVersion = "2025-06-18"
)

// IsSupportedProtocolVersion reports whether v is a supported MCP protocol revision.
func IsSupportedProtocolVersion(v string) bool {
	switch strings.TrimSpace(v) {
	case "2025-06-18", "2025-03-26", "2024-11-05":
		return true
	default:
		return false
	}
}

// Backend defines the operations an MCP Server invokes against MergeRail (remote HTTP railclient or in-process handler).
type Backend interface {
	DiagnosticBrief(ctx context.Context, window, repo string) (generated.DiagnosticBriefResponse, error)
	Overview(ctx context.Context) (generated.OverviewResponse, error)
	Analytics(ctx context.Context, window, repo string) (generated.AnalyticsResponse, error)
	GetRepoQueue(ctx context.Context, owner, repo string) (generated.RepoQueueView, error)
	ListQueues(ctx context.Context) (generated.QueueListResponse, error)
	QueueItemDiagnostics(ctx context.Context, owner, repo string, pr int, attemptID int64) (generated.QueueItemDiagnostics, error)
	ListQueueHistory(ctx context.Context, repo, state string, limit, offset int) (generated.QueueHistoryResponse, error)
	ListEvents(ctx context.Context, repo, kind string, pr, limit, offset int) (generated.AuditEventListResponse, error)
	ListRepos(ctx context.Context) (generated.RepoDiagnosticsListResponse, error)
	ListAvailableRepos(ctx context.Context, query string) (generated.AvailableReposResponse, error)
	LinkRepo(ctx context.Context, owner, repo string, req generated.LinkRepoRequest) (generated.LinkRepoResponse, error)
	UnlinkRepo(ctx context.Context, owner, repo string) (generated.ActionResult, error)
	GetGlobalPolicy(ctx context.Context) (generated.GlobalPolicy, error)
	ListRepoOverrides(ctx context.Context) (generated.RepoOverrideListResponse, error)
	PatchRepoOverride(ctx context.Context, owner, repo string, patch railclient.RepoOverridePatch) (generated.RepoOverride, error)
	DeleteRepoOverride(ctx context.Context, owner, repo string) (generated.ActionResult, error)
	PatchGlobalPolicy(ctx context.Context, patch railclient.PolicyPatch) (generated.GlobalPolicy, error)
	ReconcileRepo(ctx context.Context, owner, repo string) (generated.ActionResult, error)
	PauseRepo(ctx context.Context, owner, repo string) (generated.ActionResult, error)
	ResumeRepo(ctx context.Context, owner, repo string) (generated.ActionResult, error)
	AbortRepoBatch(ctx context.Context, owner, repo string) (generated.ActionResult, error)
	RetryPR(ctx context.Context, owner, repo string, pr int) (generated.ActionResult, error)
	PromotePR(ctx context.Context, owner, repo string, pr int) (generated.ActionResult, error)
	EjectPR(ctx context.Context, owner, repo string, pr int, reason string) (generated.ActionResult, error)
	SyncRepoLabels(ctx context.Context, owner, repo string) (generated.SyncLabelsResponse, error)
	EnableRepoBatchPrerequisites(ctx context.Context, owner, repo string) (generated.ActionResult, error)
}

var _ Backend = (*railclient.Client)(nil)

// Server implements a zero-dependency JSON-RPC 2.0 MCP server backed by a Backend.
type Server struct {
	client  Backend
	version string
}

// New constructs a new MCP server.
func New(client Backend, version string) *Server {
	if strings.TrimSpace(version) == "" {
		version = "dev"
	}
	return &Server{client: client, version: version}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type toolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type toolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

type toolCallResult struct {
	Content []toolContent `json:"content"`
	IsError bool          `json:"isError,omitempty"`
}

type toolContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// HandleMessage parses and dispatches a single JSON-RPC 2.0 message, shared by stdio and Streamable HTTP transports.
func (s *Server) HandleMessage(ctx context.Context, raw []byte) (respJSON []byte, isNotification bool, method string, negotiatedVersion string, parseErr bool) {
	var req rpcRequest
	if err := json.Unmarshal(bytes.TrimSpace(raw), &req); err != nil {
		b, _ := marshalNoEscape(rpcResponse{
			JSONRPC: "2.0",
			Error:   &rpcError{Code: -32700, Message: "parse error: " + err.Error()},
		})
		return b, false, "", "", true
	}
	resp, negotiated := s.handleRequest(ctx, req)
	if resp == nil {
		return nil, true, req.Method, negotiated, false
	}
	b, _ := marshalNoEscape(resp)
	return b, false, req.Method, negotiated, false
}

func marshalNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// Serve runs the newline-delimited JSON-RPC loop until EOF or context cancellation.
func (s *Server) Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)

	for scanner.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		respJSON, isNotification, _, _, _ := s.HandleMessage(ctx, []byte(line))
		if isNotification || len(respJSON) == 0 {
			continue
		}
		if _, err := w.Write(append(respJSON, '\n')); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func negotiateProtocolVersion(rawParams json.RawMessage) string {
	var params struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if len(rawParams) > 0 {
		_ = json.Unmarshal(rawParams, &params)
	}
	requested := strings.TrimSpace(params.ProtocolVersion)
	if requested == "" {
		return protocolVersion
	}
	if IsSupportedProtocolVersion(requested) {
		return requested
	}
	return LatestProtocolVersion
}

func (s *Server) handleRequest(ctx context.Context, req rpcRequest) (*rpcResponse, string) {
	// Notifications have no id and expect no reply.
	isNotification := len(req.ID) == 0 || string(req.ID) == "null"

	switch req.Method {
	case "initialize":
		negotiated := negotiateProtocolVersion(req.Params)
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": negotiated,
				"capabilities": map[string]any{
					"tools": map[string]any{},
				},
				"serverInfo": map[string]any{
					"name":    "mergerail",
					"version": s.version,
				},
			},
		}, negotiated
	case "notifications/initialized", "notifications/cancelled":
		return nil, ""
	case "ping":
		if isNotification {
			return nil, ""
		}
		return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}, ""
	case "tools/list":
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"tools": toolDefinitions()},
		}, ""
	case "tools/call":
		var params toolCallParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return &rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32602, Message: "invalid tools/call params: " + err.Error()},
			}, ""
		}
		res := s.callTool(ctx, params.Name, params.Arguments)
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  res,
		}, ""
	default:
		if isNotification {
			return nil, ""
		}
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: "method not found: " + req.Method},
		}, ""
	}
}

func (s *Server) callTool(ctx context.Context, name string, rawArgs json.RawMessage) toolCallResult {
	if len(rawArgs) == 0 {
		rawArgs = json.RawMessage(`{}`)
	}
	var (
		data any
		err  error
	)
	switch name {
	case "mq_diagnose":
		var a struct {
			Window string `json:"window"`
			Repo   string `json:"repo"`
		}
		if err = json.Unmarshal(rawArgs, &a); err == nil {
			data, err = s.client.DiagnosticBrief(ctx, a.Window, a.Repo)
		}
	case "mq_get_overview":
		data, err = s.client.Overview(ctx)
	case "mq_get_analytics":
		var a struct {
			Window string `json:"window"`
			Repo   string `json:"repo"`
		}
		if err = json.Unmarshal(rawArgs, &a); err == nil {
			data, err = s.client.Analytics(ctx, a.Window, a.Repo)
		}
	case "mq_list_queues":
		var a struct {
			Repo string `json:"repo"`
		}
		if err = json.Unmarshal(rawArgs, &a); err == nil {
			if strings.TrimSpace(a.Repo) != "" {
				owner, repo, ok := splitRepo(a.Repo)
				if !ok {
					err = fmt.Errorf("invalid repo %q: expected owner/repo", a.Repo)
				} else {
					data, err = s.client.GetRepoQueue(ctx, owner, repo)
				}
			} else {
				data, err = s.client.ListQueues(ctx)
			}
		}
	case "mq_get_queue_item_diagnostics":
		var a struct {
			Repo      string `json:"repo"`
			PR        int    `json:"pr"`
			AttemptID int64  `json:"attempt_id"`
		}
		if err = json.Unmarshal(rawArgs, &a); err == nil {
			owner, repo, ok := splitRepo(a.Repo)
			if !ok || a.PR < 1 || a.AttemptID < 0 {
				err = fmt.Errorf("repo must be owner/repo, pr must be positive, and attempt_id must be positive if provided")
			} else {
				data, err = s.client.QueueItemDiagnostics(ctx, owner, repo, a.PR, a.AttemptID)
			}
		}
	case "mq_list_queue_history":
		var a struct {
			Repo  string `json:"repo"`
			State string `json:"state"`
			Limit int    `json:"limit"`
		}
		if err = json.Unmarshal(rawArgs, &a); err == nil {
			data, err = s.client.ListQueueHistory(ctx, a.Repo, a.State, a.Limit, 0)
		}
	case "mq_list_events":
		var a struct {
			Repo  string `json:"repo"`
			PR    int    `json:"pr"`
			Kind  string `json:"kind"`
			Limit int    `json:"limit"`
		}
		if err = json.Unmarshal(rawArgs, &a); err == nil {
			data, err = s.client.ListEvents(ctx, a.Repo, a.Kind, a.PR, a.Limit, 0)
		}
	case "mq_list_repos":
		data, err = s.client.ListRepos(ctx)
	case "mq_list_available_repos":
		var a struct {
			Q string `json:"q"`
		}
		if err = json.Unmarshal(rawArgs, &a); err == nil {
			data, err = s.client.ListAvailableRepos(ctx, a.Q)
		}
	case "mq_link_repo":
		var a struct {
			Repo                     string  `json:"repo"`
			GrantBotCollaborator     *bool   `json:"grant_bot_collaborator"`
			BotPermission            *string `json:"bot_permission"`
			EnrollmentMode           *string `json:"enrollment_mode"`
			PoolName                 *string `json:"pool_name"`
			DryRun                   *bool   `json:"dry_run"`
			SyncLabels               *bool   `json:"sync_labels"`
			EnableBatchPrerequisites *bool   `json:"enable_batch_prerequisites"`
		}
		if err = json.Unmarshal(rawArgs, &a); err == nil {
			owner, repo, ok := splitRepo(a.Repo)
			if !ok {
				err = fmt.Errorf("invalid repo %q: expected owner/repo", a.Repo)
			} else {
				req := generated.LinkRepoRequest{
					GrantBotCollaborator:     a.GrantBotCollaborator,
					PoolName:                 a.PoolName,
					DryRun:                   a.DryRun,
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
				data, err = s.client.LinkRepo(ctx, owner, repo, req)
			}
		}
	case "mq_unlink_repo":
		var a struct {
			Repo string `json:"repo"`
		}
		if err = json.Unmarshal(rawArgs, &a); err == nil {
			owner, repo, ok := splitRepo(a.Repo)
			if !ok {
				err = fmt.Errorf("invalid repo %q: expected owner/repo", a.Repo)
			} else {
				data, err = s.client.UnlinkRepo(ctx, owner, repo)
			}
		}
	case "mq_get_policy":
		data, err = s.client.GetGlobalPolicy(ctx)
	case "mq_list_repo_overrides":
		data, err = s.client.ListRepoOverrides(ctx)
	case "mq_set_repo_override":
		var a struct {
			Repo                    string    `json:"repo"`
			Paused                  *bool     `json:"paused"`
			DryRun                  *bool     `json:"dry_run"`
			EnrollmentMode          *string   `json:"enrollment_mode"`
			MergeMethod             *string   `json:"merge_method"`
			UpdateStyle             *string   `json:"update_style"`
			DeleteBranchAfterMerge  *string   `json:"delete_branch_after_merge"`
			RequiredChecksMode      *string   `json:"required_checks_mode"`
			ExplicitRequiredChecks  *[]string `json:"explicit_required_checks"`
			OnActivePush            *string   `json:"on_active_push"`
			CITimeoutMin            *int      `json:"ci_timeout_min"`
			CancelSupersededMainCI  *bool     `json:"cancel_superseded_main_ci"`
			CancelQueuedPRCI        *bool     `json:"cancel_queued_pr_ci"`
			SupersededMainWorkflows *[]string `json:"superseded_main_workflows"`
			BatchEnabled            *bool     `json:"batch_enabled"`
			BatchMaxSize            *int      `json:"batch_max_size"`
			BatchMinWaitSec         *int      `json:"batch_min_wait_sec"`
			BatchFallbackStrategy   *string   `json:"batch_fallback_strategy"`
			BatchCommitStyle        *string   `json:"batch_commit_style"`
		}
		if err = json.Unmarshal(rawArgs, &a); err == nil {
			owner, repo, ok := splitRepo(a.Repo)
			if !ok {
				err = fmt.Errorf("invalid repo %q: expected owner/repo", a.Repo)
			} else {
				data, err = s.client.PatchRepoOverride(ctx, owner, repo, railclient.RepoOverridePatch{
					Paused:                  a.Paused,
					DryRun:                  a.DryRun,
					EnrollmentMode:          a.EnrollmentMode,
					MergeMethod:             a.MergeMethod,
					UpdateStyle:             a.UpdateStyle,
					DeleteBranchAfterMerge:  a.DeleteBranchAfterMerge,
					RequiredChecksMode:      a.RequiredChecksMode,
					ExplicitRequiredChecks:  a.ExplicitRequiredChecks,
					OnActivePush:            a.OnActivePush,
					CITimeoutMin:            a.CITimeoutMin,
					CancelSupersededMainCI:  a.CancelSupersededMainCI,
					CancelQueuedPRCI:        a.CancelQueuedPRCI,
					SupersededMainWorkflows: a.SupersededMainWorkflows,
					BatchEnabled:            a.BatchEnabled,
					BatchMaxSize:            a.BatchMaxSize,
					BatchMinWaitSec:         a.BatchMinWaitSec,
					BatchFallbackStrategy:   a.BatchFallbackStrategy,
					BatchCommitStyle:        a.BatchCommitStyle,
				})
			}
		}
	case "mq_delete_repo_override":
		var a struct {
			Repo string `json:"repo"`
		}
		if err = json.Unmarshal(rawArgs, &a); err == nil {
			owner, repo, ok := splitRepo(a.Repo)
			if !ok {
				err = fmt.Errorf("invalid repo %q: expected owner/repo", a.Repo)
			} else {
				data, err = s.client.DeleteRepoOverride(ctx, owner, repo)
			}
		}
	case "mq_patch_policy":
		var a struct {
			Enabled                *bool     `json:"enabled"`
			DryRun                 *bool     `json:"dry_run"`
			EnrollmentMode         *string   `json:"enrollment_mode"`
			MergeMethod            *string   `json:"merge_method"`
			UpdateStyle            *string   `json:"update_style"`
			DeleteBranchAfterMerge *string   `json:"delete_branch_after_merge"`
			OnActivePush           *string   `json:"on_active_push"`
			CancelSupersededMainCI *bool     `json:"cancel_superseded_main_ci"`
			CancelQueuedPRCI       *bool     `json:"cancel_queued_pr_ci"`
			BatchEnabled           *bool     `json:"batch_enabled"`
			BatchMaxSize           *int      `json:"batch_max_size"`
			BatchMinWaitSec        *int      `json:"batch_min_wait_sec"`
			BatchFallbackStrategy  *string   `json:"batch_fallback_strategy"`
			BatchCommitStyle       *string   `json:"batch_commit_style"`
			RepoAllowlist          *[]string `json:"repo_allowlist"`
			RepoDenylist           *[]string `json:"repo_denylist"`
		}
		if err = json.Unmarshal(rawArgs, &a); err == nil {
			data, err = s.client.PatchGlobalPolicy(ctx, railclient.PolicyPatch{
				Enabled:                a.Enabled,
				DryRun:                 a.DryRun,
				EnrollmentMode:         a.EnrollmentMode,
				MergeMethod:            a.MergeMethod,
				UpdateStyle:            a.UpdateStyle,
				DeleteBranchAfterMerge: a.DeleteBranchAfterMerge,
				OnActivePush:           a.OnActivePush,
				CancelSupersededMainCI: a.CancelSupersededMainCI,
				CancelQueuedPRCI:       a.CancelQueuedPRCI,
				BatchEnabled:           a.BatchEnabled,
				BatchMaxSize:           a.BatchMaxSize,
				BatchMinWaitSec:        a.BatchMinWaitSec,
				BatchFallbackStrategy:  a.BatchFallbackStrategy,
				BatchCommitStyle:       a.BatchCommitStyle,
				RepoAllowlist:          a.RepoAllowlist,
				RepoDenylist:           a.RepoDenylist,
			})
		}
	case "mq_operate_queue":
		var a struct {
			Action string `json:"action"`
			Repo   string `json:"repo"`
			PR     int    `json:"pr"`
			Reason string `json:"reason"`
		}
		if err = json.Unmarshal(rawArgs, &a); err == nil {
			owner, repo, ok := splitRepo(a.Repo)
			if !ok {
				err = fmt.Errorf("invalid repo %q: expected owner/repo", a.Repo)
			} else {
				switch strings.ToLower(strings.TrimSpace(a.Action)) {
				case "reconcile":
					data, err = s.client.ReconcileRepo(ctx, owner, repo)
				case "pause":
					data, err = s.client.PauseRepo(ctx, owner, repo)
				case "resume":
					data, err = s.client.ResumeRepo(ctx, owner, repo)
				case "abort_batch":
					data, err = s.client.AbortRepoBatch(ctx, owner, repo)
				case "retry":
					if a.PR <= 0 {
						err = fmt.Errorf("pr number > 0 is required for retry")
					} else {
						data, err = s.client.RetryPR(ctx, owner, repo, a.PR)
					}
				case "promote":
					if a.PR <= 0 {
						err = fmt.Errorf("pr number > 0 is required for promote")
					} else {
						data, err = s.client.PromotePR(ctx, owner, repo, a.PR)
					}
				case "eject":
					if a.PR <= 0 {
						err = fmt.Errorf("pr number > 0 is required for eject")
					} else {
						data, err = s.client.EjectPR(ctx, owner, repo, a.PR, a.Reason)
					}
				case "sync_labels":
					data, err = s.client.SyncRepoLabels(ctx, owner, repo)
				case "enable_batch_prereqs":
					data, err = s.client.EnableRepoBatchPrerequisites(ctx, owner, repo)
				default:
					err = fmt.Errorf("unsupported action %q", a.Action)
				}
			}
		}
	default:
		return toolCallResult{
			Content: []toolContent{{Type: "text", Text: "unknown tool: " + name}},
			IsError: true,
		}
	}

	if err != nil {
		return toolCallResult{
			Content: []toolContent{{Type: "text", Text: err.Error()}},
			IsError: true,
		}
	}
	pretty, mErr := json.MarshalIndent(data, "", "  ")
	if mErr != nil {
		return toolCallResult{
			Content: []toolContent{{Type: "text", Text: mErr.Error()}},
			IsError: true,
		}
	}
	return toolCallResult{
		Content: []toolContent{{Type: "text", Text: string(pretty)}},
	}
}

func splitRepo(full string) (string, string, bool) {
	parts := strings.SplitN(strings.TrimSpace(full), "/", 2)
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return "", "", false
	}
	return strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]), true
}

func toolDefinitions() []toolDefinition {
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
					"attempt_id": map[string]any{"type": "integer", "minimum": 1, "description": "Exact queue history attempt ID. Defaults to current or most recent."},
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
			Description: "List recent merge queue audit events (enqueued, branch_updated, merged, ejected, queued_pr_ci_cancelled, policy_updated, etc.).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"repo":  map[string]any{"type": "string"},
					"pr":    map[string]any{"type": "integer"},
					"kind":  map[string]any{"type": "string"},
					"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
				},
			},
		},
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
					"dry_run":                    map[string]any{"type": "boolean"},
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
			Name:        "mq_get_policy",
			Description: "Get the current global merge queue policy configuration (including version for optimistic concurrency).",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "mq_list_repo_overrides",
			Description: "List all per-repository merge queue policy overrides stored in MergeRail.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "mq_set_repo_override",
			Description: "Create or partially update a per-repository merge queue policy override (merges onto existing override).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"repo"},
				"properties": map[string]any{
					"repo":                      map[string]any{"type": "string", "description": "Repository full name (owner/repo)"},
					"paused":                    map[string]any{"type": "boolean"},
					"dry_run":                   map[string]any{"type": "boolean"},
					"enrollment_mode":           map[string]any{"type": "string", "enum": []string{"label", "auto_ready"}},
					"merge_method":              map[string]any{"type": "string", "enum": []string{"auto", "merge", "squash", "rebase", "rebase-merge", "fast-forward-only"}},
					"update_style":              map[string]any{"type": "string", "enum": []string{"merge", "rebase"}},
					"delete_branch_after_merge": map[string]any{"type": "string", "enum": []string{"repo_default", "true", "false"}},
					"required_checks_mode":      map[string]any{"type": "string", "enum": []string{"branch_protection", "explicit", "any_success"}},
					"explicit_required_checks":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"on_active_push":            map[string]any{"type": "string", "enum": []string{"reverify", "requeue_tail", "eject"}},
					"ci_timeout_min":            map[string]any{"type": "integer", "minimum": 1, "maximum": 360},
					"cancel_superseded_main_ci": map[string]any{"type": "boolean"},
					"cancel_queued_pr_ci":       map[string]any{"type": "boolean"},
					"superseded_main_workflows": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"batch_enabled":             map[string]any{"type": "boolean"},
					"batch_max_size":            map[string]any{"type": "integer", "minimum": 2, "maximum": 10},
					"batch_min_wait_sec":        map[string]any{"type": "integer", "minimum": 0, "maximum": 300},
					"batch_fallback_strategy":   map[string]any{"type": "string", "enum": []string{"bisect", "serial"}},
					"batch_commit_style":        map[string]any{"type": "string", "enum": []string{"merge", "squash"}},
				},
			},
		},
		{
			Name:        "mq_delete_repo_override",
			Description: "Delete a per-repository merge queue policy override so it inherits global defaults again.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"repo"},
				"properties": map[string]any{
					"repo": map[string]any{"type": "string", "description": "Repository full name (owner/repo)"},
				},
			},
		},
		{
			Name:        "mq_patch_policy",
			Description: "Partially update global merge queue policy settings with automatic CAS version handling (e.g. batch_enabled, cancel_queued_pr_ci, dry_run, enrollment_mode).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"enabled":                   map[string]any{"type": "boolean"},
					"dry_run":                   map[string]any{"type": "boolean"},
					"enrollment_mode":           map[string]any{"type": "string", "enum": []string{"label", "auto_ready"}},
					"merge_method":              map[string]any{"type": "string", "enum": []string{"auto", "merge", "squash", "rebase"}},
					"update_style":              map[string]any{"type": "string", "enum": []string{"merge", "rebase"}},
					"delete_branch_after_merge": map[string]any{"type": "string", "enum": []string{"repo_default", "true", "false"}},
					"on_active_push":            map[string]any{"type": "string", "enum": []string{"reverify", "requeue_tail", "eject"}},
					"cancel_superseded_main_ci": map[string]any{"type": "boolean"},
					"cancel_queued_pr_ci":       map[string]any{"type": "boolean"},
					"batch_enabled":             map[string]any{"type": "boolean"},
					"batch_max_size":            map[string]any{"type": "integer", "minimum": 2, "maximum": 10},
					"batch_min_wait_sec":        map[string]any{"type": "integer", "minimum": 0, "maximum": 300},
					"batch_fallback_strategy":   map[string]any{"type": "string", "enum": []string{"bisect", "serial"}},
					"batch_commit_style":        map[string]any{"type": "string", "enum": []string{"merge", "squash"}},
					"repo_allowlist":            map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"repo_denylist":             map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
			},
		},
		{
			Name:        "mq_operate_queue",
			Description: "Perform a queue or repository operation: reconcile, pause, resume, abort_batch, retry, promote, eject, sync_labels, or enable_batch_prereqs.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"action", "repo"},
				"properties": map[string]any{
					"action": map[string]any{
						"type": "string",
						"enum": []string{"reconcile", "pause", "resume", "abort_batch", "retry", "promote", "eject", "sync_labels", "enable_batch_prereqs"},
					},
					"repo":   map[string]any{"type": "string", "description": "Repository full name (owner/repo)"},
					"pr":     map[string]any{"type": "integer", "description": "PR number (required for retry, promote, eject)"},
					"reason": map[string]any{"type": "string", "description": "Optional reason for eject"},
				},
			},
		},
	}
}
