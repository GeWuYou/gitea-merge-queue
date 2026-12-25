package mcpserver

import (
	"encoding/json"
	"fmt"
	"strings"
)

type mcpPromptArgument struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Required    bool   `json:"required,omitempty"`
}

type mcpPrompt struct {
	Name        string              `json:"name"`
	Description string              `json:"description"`
	Arguments   []mcpPromptArgument `json:"arguments,omitempty"`
}

type mcpPromptMessage struct {
	Role    string      `json:"role"`
	Content toolContent `json:"content"`
}

func mcpPromptDefinitions() []mcpPrompt {
	return []mcpPrompt{
		{
			Name:        "triage-ejected-pr",
			Description: "Investigate why a pull request was ejected from the merge queue using diagnostics, failed job logs, and recent events.",
			Arguments: []mcpPromptArgument{
				{Name: "repo", Description: "Repository full name (owner/repo)", Required: true},
				{Name: "pr", Description: "Pull request number", Required: true},
			},
		},
		{
			Name:        "tune-merge-queue",
			Description: "Analyze merge queue SLO latencies, repo health scores, flaky CI jobs, and runner pressure to recommend safe policy adjustments.",
			Arguments: []mcpPromptArgument{
				{Name: "window", Description: "Analytics time window (24h, 7d, 30d, all; default 7d)", Required: false},
			},
		},
		{
			Name:        "onboard-repo",
			Description: "Safely evaluate and onboard a repository into MergeRail using read-only simulation before applying dry-run or live configuration.",
			Arguments: []mcpPromptArgument{
				{Name: "repo", Description: "Repository full name (owner/repo)", Required: true},
			},
		},
	}
}

func handlePromptsList() map[string]any {
	return map[string]any{
		"prompts": mcpPromptDefinitions(),
	}
}

func handlePromptsGet(rawParams json.RawMessage) (map[string]any, *rpcError) {
	var params struct {
		Name      string            `json:"name"`
		Arguments map[string]string `json:"arguments"`
	}
	if err := json.Unmarshal(rawParams, &params); err != nil {
		return nil, &rpcError{Code: -32602, Message: "invalid prompts/get params: " + err.Error()}
	}
	name := strings.TrimSpace(params.Name)
	args := params.Arguments
	if args == nil {
		args = map[string]string{}
	}

	switch name {
	case "triage-ejected-pr":
		repo := strings.TrimSpace(args["repo"])
		pr := strings.TrimSpace(args["pr"])
		if repo == "" || pr == "" {
			return nil, &rpcError{Code: -32602, Message: "triage-ejected-pr requires `repo` and `pr` arguments"}
		}
		text := fmt.Sprintf(
			"Triage ejected pull request %s #%s in MergeRail:\n"+
				"1. Call mq_get_queue_item_diagnostics(repo=%q, pr=%s) to inspect the ejection reason, evidence, and failed CI job log tails.\n"+
				"2. Call mq_list_events(repo=%q, pr=%s, limit=25) to review state transitions leading to ejection.\n"+
				"3. Call mq_get_flaky_jobs(repo=%q) to check whether the failing job is a known flaky job.\n"+
				"4. Summarize root cause and propose whether to fix code, retry via mq_operate_queue(action=\"retry\"), or add a flaky retry pattern.",
			repo, pr, repo, pr, repo, pr, repo,
		)
		return map[string]any{
			"description": "Guided triage workflow for an ejected merge queue pull request.",
			"messages": []mcpPromptMessage{
				{Role: "user", Content: toolContent{Type: "text", Text: text}},
			},
		}, nil

	case "tune-merge-queue":
		window := strings.TrimSpace(args["window"])
		if window == "" {
			window = "7d"
		}
		text := fmt.Sprintf(
			"Audit and tune MergeRail merge queue performance over window=%q:\n"+
				"1. Call mq_diagnose(window=%q) and mq_get_analytics(window=%q) to inspect P50/P95 lead, wait, and CI times plus repo health scores.\n"+
				"2. Call mq_get_flaky_jobs(window=%q) and mq_list_runners() to spot flaky jobs and runner pool bottlenecks.\n"+
				"3. Preview any policy changes with mq_patch_policy(..., dry_run=true) or mq_simulate_policy before applying mutations.",
			window, window, window, window,
		)
		return map[string]any{
			"description": "Guided merge queue performance and reliability tuning workflow.",
			"messages": []mcpPromptMessage{
				{Role: "user", Content: toolContent{Type: "text", Text: text}},
			},
		}, nil

	case "onboard-repo":
		repo := strings.TrimSpace(args["repo"])
		if repo == "" {
			return nil, &rpcError{Code: -32602, Message: "onboard-repo requires `repo` argument"}
		}
		text := fmt.Sprintf(
			"Onboard repository %s into MergeRail safely:\n"+
				"1. Call mq_list_available_repos(q=%q) and mq_list_repos() to check bot access, branch protection, and batch compatibility.\n"+
				"2. Call mq_simulate_policy(repo=%q) to preview 4-layer policy provenance, eligible/rejected PRs, and batch grouping without mutating Forge or SQLite.\n"+
				"3. Preview linking via mq_link_repo(repo=%q, sync_labels=true, dry_run=true) before executing the live link.",
			repo, repo, repo, repo,
		)
		return map[string]any{
			"description": "Safe read-only simulation and onboarding checklist for a repository.",
			"messages": []mcpPromptMessage{
				{Role: "user", Content: toolContent{Type: "text", Text: text}},
			},
		}, nil

	default:
		return nil, &rpcError{Code: -32602, Message: "unknown prompt: " + name}
	}
}
