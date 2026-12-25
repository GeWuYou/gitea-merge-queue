package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
)

type mcpResource struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Description string `json:"description"`
	MimeType    string `json:"mimeType"`
}

type mcpResourceContent struct {
	URI      string `json:"uri"`
	MimeType string `json:"mimeType"`
	Text     string `json:"text"`
}

func mcpResourceDefinitions() []mcpResource {
	return []mcpResource{
		{
			URI:         "mergerail://overview",
			Name:        "MergeRail Overview",
			Description: "Live merge queue overview, active/queued counts, 24h throughput, and runner pool status.",
			MimeType:    "application/json",
		},
		{
			URI:         "mergerail://policy/global",
			Name:        "Global Merge Queue Policy",
			Description: "Current global runtime policy configuration and CAS version.",
			MimeType:    "application/json",
		},
		{
			URI:         "mergerail://queues",
			Name:        "Active Merge Queues",
			Description: "All active repository merge queues, active heads, batches, and waiting items.",
			MimeType:    "application/json",
		},
		{
			URI:         "mergerail://runners",
			Name:        "Live Forge Runner Topology",
			Description: "Cached live Forge Actions runner inventory, label capacity, and job backlogs.",
			MimeType:    "application/json",
		},
	}
}

func handleResourcesList() map[string]any {
	return map[string]any{
		"resources": mcpResourceDefinitions(),
	}
}

func (s *Server) handleResourcesRead(ctx context.Context, rawParams json.RawMessage) (map[string]any, *rpcError) {
	var params struct {
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(rawParams, &params); err != nil {
		return nil, &rpcError{Code: -32602, Message: "invalid resources/read params: " + err.Error()}
	}
	uri := strings.TrimSpace(params.URI)
	if uri == "" {
		return nil, &rpcError{Code: -32602, Message: "uri is required"}
	}
	if s.client == nil {
		return nil, &rpcError{Code: -32603, Message: "backend client is not configured"}
	}

	var (
		data any
		err  error
	)
	switch uri {
	case "mergerail://overview":
		data, err = s.client.Overview(ctx)
	case "mergerail://policy/global":
		data, err = s.client.GetGlobalPolicy(ctx)
	case "mergerail://queues":
		data, err = s.client.ListQueues(ctx)
	case "mergerail://runners":
		data, err = s.client.ListRunners(ctx)
	default:
		return nil, &rpcError{Code: -32602, Message: "unknown resource uri: " + uri}
	}
	if err != nil {
		return nil, &rpcError{Code: -32603, Message: err.Error()}
	}
	pretty, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return nil, &rpcError{Code: -32603, Message: err.Error()}
	}
	return map[string]any{
		"contents": []mcpResourceContent{
			{
				URI:      uri,
				MimeType: "application/json",
				Text:     string(pretty),
			},
		},
	}, nil
}
