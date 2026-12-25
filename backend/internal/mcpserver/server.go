// Package mcpserver implements the MergeRail JSON-RPC 2.0 Model Context Protocol server.
package mcpserver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// Supported MCP protocol versions negotiated during initialize.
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

type toolAnnotations struct {
	ReadOnlyHint    *bool `json:"readOnlyHint,omitempty"`
	DestructiveHint *bool `json:"destructiveHint,omitempty"`
	IdempotentHint  *bool `json:"idempotentHint,omitempty"`
	OpenWorldHint   *bool `json:"openWorldHint,omitempty"`
}

type toolDefinition struct {
	Name        string           `json:"name"`
	Description string           `json:"description"`
	InputSchema map[string]any   `json:"inputSchema"`
	Annotations *toolAnnotations `json:"annotations,omitempty"`
}

type toolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

type toolCallResult struct {
	Content           []toolContent `json:"content"`
	StructuredContent any           `json:"structuredContent,omitempty"`
	IsError           bool          `json:"isError,omitempty"`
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
					"tools":     map[string]any{},
					"resources": map[string]any{},
					"prompts":   map[string]any{},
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
			Result:  map[string]any{"tools": s.visibleToolDefinitions(ctx)},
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
	case "resources/list":
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  handleResourcesList(),
		}, ""
	case "resources/read":
		res, rpcErr := s.handleResourcesRead(ctx, req.Params)
		if rpcErr != nil {
			return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: rpcErr}, ""
		}
		return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: res}, ""
	case "prompts/list":
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  handlePromptsList(),
		}, ""
	case "prompts/get":
		res, rpcErr := handlePromptsGet(req.Params)
		if rpcErr != nil {
			return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: rpcErr}, ""
		}
		return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: res}, ""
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
	if err := authorizeTool(ctx, name); err != nil {
		return toolCallResult{
			Content: []toolContent{{Type: "text", Text: formatToolError(name, err)}},
			IsError: true,
		}
	}
	data, handled, err := s.dispatchTool(ctx, name, rawArgs)
	if !handled {
		return toolCallResult{
			Content: []toolContent{{Type: "text", Text: formatToolError(name, fmt.Errorf("unknown tool: %s", name))}},
			IsError: true,
		}
	}
	if err != nil {
		return toolCallResult{
			Content: []toolContent{{Type: "text", Text: formatToolError(name, err)}},
			IsError: true,
		}
	}
	pretty, mErr := json.MarshalIndent(data, "", "  ")
	if mErr != nil {
		return toolCallResult{
			Content: []toolContent{{Type: "text", Text: formatToolError(name, mErr)}},
			IsError: true,
		}
	}
	return toolCallResult{
		Content:           []toolContent{{Type: "text", Text: string(pretty)}},
		StructuredContent: toStructuredContent(pretty),
	}
}

func toStructuredContent(rawJSON []byte) any {
	var parsed any
	if err := json.Unmarshal(rawJSON, &parsed); err != nil {
		return nil
	}
	if obj, ok := parsed.(map[string]any); ok {
		return obj
	}
	return map[string]any{"result": parsed}
}

func (s *Server) dispatchTool(ctx context.Context, name string, rawArgs json.RawMessage) (any, bool, error) {
	if fn, ok := s.coreToolHandlers()[name]; ok {
		data, err := fn(ctx, rawArgs)
		return data, true, err
	}
	if data, handled, err := s.callAccessTool(ctx, name, rawArgs); handled {
		return data, true, err
	}
	if data, handled, err := s.callRBACTool(ctx, name, rawArgs); handled {
		return data, true, err
	}
	if data, handled, err := s.callNotifyTool(ctx, name, rawArgs); handled {
		return data, true, err
	}
	if data, handled, err := s.callWave3CTool(ctx, name, rawArgs); handled {
		return data, true, err
	}
	return s.callSystemTool(ctx, name, rawArgs)
}

type toolHandler func(ctx context.Context, rawArgs json.RawMessage) (any, error)

func (s *Server) coreToolHandlers() map[string]toolHandler {
	return map[string]toolHandler{
		"mq_diagnose":                   s.callDiagnose,
		"mq_get_overview":               func(ctx context.Context, _ json.RawMessage) (any, error) { return s.client.Overview(ctx) },
		"mq_list_runners":               func(ctx context.Context, _ json.RawMessage) (any, error) { return s.client.ListRunners(ctx) },
		"mq_get_analytics":              s.callGetAnalytics,
		"mq_list_queues":                s.callListQueues,
		"mq_get_queue_item_diagnostics": s.callGetQueueItemDiagnostics,
		"mq_wait_pr":                    s.callWaitPR,
		"mq_list_queue_history":         s.callListQueueHistory,
		"mq_list_events":                s.callListEvents,
		"mq_list_repos":                 func(ctx context.Context, _ json.RawMessage) (any, error) { return s.client.ListRepos(ctx) },
		"mq_list_available_repos":       s.callListAvailableRepos,
		"mq_link_repo":                  s.callLinkRepo,
		"mq_unlink_repo":                s.callUnlinkRepo,
		"mq_get_policy":                 func(ctx context.Context, _ json.RawMessage) (any, error) { return s.client.GetGlobalPolicy(ctx) },
		"mq_list_repo_overrides":        func(ctx context.Context, _ json.RawMessage) (any, error) { return s.client.ListRepoOverrides(ctx) },
		"mq_set_repo_override":          s.callSetRepoOverride,
		"mq_delete_repo_override":       s.callDeleteRepoOverride,
		"mq_patch_policy":               s.callPatchPolicy,
		"mq_list_pools":                 func(ctx context.Context, _ json.RawMessage) (any, error) { return s.client.ListRunnerPools(ctx) },
		"mq_upsert_pool":                s.callUpsertPool,
		"mq_delete_pool":                s.callDeletePool,
		"mq_reconcile_all":              func(ctx context.Context, _ json.RawMessage) (any, error) { return s.client.ReconcileAll(ctx) },
		"mq_get_naming":                 s.callGetNaming,
		"mq_preview_naming":             s.callPreviewNaming,
		"mq_set_naming":                 s.callSetNaming,
		"mq_operate_queue":              s.callOperateQueue,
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
	defs := diagnosticsAndQueueToolDefinitions()
	defs = append(defs, repoAndOperateToolDefinitions()...)
	defs = append(defs, policyToolDefinitions()...)
	defs = append(defs, namingToolDefinitions()...)
	defs = append(defs, accessToolDefinitions()...)
	defs = append(defs, rbacToolDefinitions()...)
	defs = append(defs, notifyToolDefinitions()...)
	defs = append(defs, wave3CToolDefinitions()...)
	defs = append(defs, systemToolDefinitions()...)
	return applyToolMetadata(defs)
}
