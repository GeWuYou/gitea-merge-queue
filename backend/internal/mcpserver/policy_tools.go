package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/railclient"
)

func policyToolDefinitions() []toolDefinition {
	namingSchema := policyNamingSchema()
	defs := repoOverrideToolDefinitions(namingSchema)
	return append(defs, globalPolicyAndPoolToolDefinitions(namingSchema)...)
}

func policyFreezeWindowsSchema() map[string]any {
	return map[string]any{
		"type":        "array",
		"description": "Recurring UTC maintenance windows or one-shot ad-hoc merge freeze windows.",
		"items": map[string]any{
			"type":     "object",
			"required": []string{"name"},
			"properties": map[string]any{
				"name":                map[string]any{"type": "string"},
				"days_of_week":        map[string]any{"type": "array", "items": map[string]any{"type": "integer", "minimum": 0, "maximum": 6}},
				"start_utc":           map[string]any{"type": "string", "description": "HH:MM UTC"},
				"end_utc":             map[string]any{"type": "string", "description": "HH:MM UTC"},
				"until":               map[string]any{"type": "string", "format": "date-time"},
				"reason":              map[string]any{"type": "string"},
				"allow_urgent_bypass": map[string]any{"type": "boolean"},
			},
		},
	}
}

func policyLanesSchema() map[string]any {
	return map[string]any{
		"type":        "array",
		"description": "Opt-in monorepo scheduling lanes mapping lane names to path globs.",
		"items": map[string]any{
			"type":     "object",
			"required": []string{"name", "paths"},
			"properties": map[string]any{
				"name":  map[string]any{"type": "string", "description": "Lane identifier (reserved: shared)"},
				"paths": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Slash-separated path globs (supports **)"},
			},
		},
	}
}

func policyNamingSchema() map[string]any {
	return map[string]any{
		"type":        "object",
		"description": "Optional naming template overrides (prefer mq_get_naming / mq_preview_naming / mq_set_naming for discovery, preview, and reset).",
		"properties": map[string]any{
			"candidate_pr_title":  map[string]any{"type": "string"},
			"merge_commit_title":  map[string]any{"type": "string"},
			"merge_commit_body":   map[string]any{"type": "string"},
			"squash_commit_title": map[string]any{"type": "string"},
			"squash_commit_body":  map[string]any{"type": "string"},
		},
	}
}

func repoOverrideToolDefinitions(namingSchema map[string]any) []toolDefinition {
	return []toolDefinition{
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
			Description: "Create or partially update a per-repository merge queue policy override (merges onto existing override). For naming template changes, prefer mq_get_naming / mq_preview_naming / mq_set_naming.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"repo"},
				"properties": map[string]any{
					"repo":                                  map[string]any{"type": "string", "description": "Repository full name (owner/repo)"},
					"paused":                                map[string]any{"type": "boolean"},
					"dry_run":                               map[string]any{"type": "boolean", "description": "When true, preview before/after/changes without mutating policy state"},
					"policy_dry_run":                        map[string]any{"type": "boolean", "description": "Set the repository override's merge-queue dry_run mode"},
					"enrollment_mode":                       map[string]any{"type": "string", "enum": []string{"label", "auto_ready"}},
					"merge_method":                          map[string]any{"type": "string", "enum": []string{"auto", "merge", "squash", "rebase", "rebase-merge", "fast-forward-only"}},
					"update_style":                          map[string]any{"type": "string", "enum": []string{"merge", "rebase"}},
					"delete_branch_after_merge":             map[string]any{"type": "string", "enum": []string{"repo_default", "true", "false"}},
					"required_checks_mode":                  map[string]any{"type": "string", "enum": []string{"branch_protection", "explicit", "any_success"}},
					"explicit_required_checks":              map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"on_active_push":                        map[string]any{"type": "string", "enum": []string{"reverify", "requeue_tail", "eject"}},
					"ci_timeout_min":                        map[string]any{"type": "integer", "minimum": 1, "maximum": 360},
					"ci_queue_wait_timeout_min":             map[string]any{"type": "integer", "minimum": 0, "maximum": 1440},
					"ci_early_fail_fast":                    map[string]any{"type": "boolean"},
					"ci_flaky_retry_max":                    map[string]any{"type": "integer", "minimum": 0, "maximum": 3},
					"ci_flaky_retry_max_failed_jobs":        map[string]any{"type": "integer", "minimum": 1, "maximum": 5},
					"ci_flaky_retry_job_patterns":           map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"cancel_superseded_main_ci":             map[string]any{"type": "boolean"},
					"cancel_queued_pr_ci":                   map[string]any{"type": "boolean"},
					"pr_commands_enabled":                   map[string]any{"type": "boolean"},
					"require_approvals_before_enqueue":      map[string]any{"type": "boolean"},
					"auto_ready_skip_failed_ci":             map[string]any{"type": "boolean"},
					"preempt_on_urgent":                     map[string]any{"type": "boolean"},
					"freeze_windows":                        policyFreezeWindowsSchema(),
					"lanes":                                 policyLanesSchema(),
					"author_priority_weights":               map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "integer", "minimum": 0, "maximum": 1000}},
					"bot_authors":                           map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"superseded_main_workflows":             map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"batch_enabled":                         map[string]any{"type": "boolean"},
					"batch_max_size":                        map[string]any{"type": "integer", "minimum": 2, "maximum": 10},
					"batch_min_wait_sec":                    map[string]any{"type": "integer", "minimum": 0, "maximum": 300},
					"batch_fallback_strategy":               map[string]any{"type": "string", "enum": []string{"bisect", "serial"}},
					"batch_commit_style":                    map[string]any{"type": "string", "enum": []string{"merge", "squash"}},
					"speculative_depth":                     map[string]any{"type": "integer", "minimum": 1, "maximum": 4},
					"runner_backpressure_enabled":           map[string]any{"type": "boolean"},
					"runner_backpressure_waiting_threshold": map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
					"naming":                                namingSchema,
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
	}
}

func globalPolicyAndPoolToolDefinitions(namingSchema map[string]any) []toolDefinition {
	return []toolDefinition{
		{
			Name:        "mq_patch_policy",
			Description: "Partially update global merge queue policy settings with automatic CAS version handling. For naming template changes, prefer mq_get_naming / mq_preview_naming / mq_set_naming.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"enabled":                               map[string]any{"type": "boolean"},
					"dry_run":                               map[string]any{"type": "boolean", "description": "When true, preview before/after/changes without mutating global policy state"},
					"policy_dry_run":                        map[string]any{"type": "boolean", "description": "Set the global policy's merge-queue dry_run mode"},
					"enrollment_mode":                       map[string]any{"type": "string", "enum": []string{"label", "auto_ready"}},
					"merge_method":                          map[string]any{"type": "string", "enum": []string{"auto", "merge", "squash", "rebase", "rebase-merge", "fast-forward-only"}},
					"update_style":                          map[string]any{"type": "string", "enum": []string{"merge", "rebase"}},
					"delete_branch_after_merge":             map[string]any{"type": "string", "enum": []string{"repo_default", "true", "false"}},
					"on_active_push":                        map[string]any{"type": "string", "enum": []string{"reverify", "requeue_tail", "eject"}},
					"ci_queue_wait_timeout_min":             map[string]any{"type": "integer", "minimum": 0, "maximum": 1440},
					"ci_early_fail_fast":                    map[string]any{"type": "boolean"},
					"ci_flaky_retry_max":                    map[string]any{"type": "integer", "minimum": 0, "maximum": 3},
					"ci_flaky_retry_max_failed_jobs":        map[string]any{"type": "integer", "minimum": 1, "maximum": 5},
					"ci_flaky_retry_job_patterns":           map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"cancel_superseded_main_ci":             map[string]any{"type": "boolean"},
					"cancel_queued_pr_ci":                   map[string]any{"type": "boolean"},
					"pr_commands_enabled":                   map[string]any{"type": "boolean"},
					"require_approvals_before_enqueue":      map[string]any{"type": "boolean"},
					"auto_ready_skip_failed_ci":             map[string]any{"type": "boolean"},
					"preempt_on_urgent":                     map[string]any{"type": "boolean"},
					"freeze_windows":                        policyFreezeWindowsSchema(),
					"author_priority_weights":               map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "integer", "minimum": 0, "maximum": 1000}},
					"bot_authors":                           map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"batch_enabled":                         map[string]any{"type": "boolean"},
					"batch_max_size":                        map[string]any{"type": "integer", "minimum": 2, "maximum": 10},
					"batch_min_wait_sec":                    map[string]any{"type": "integer", "minimum": 0, "maximum": 300},
					"batch_fallback_strategy":               map[string]any{"type": "string", "enum": []string{"bisect", "serial"}},
					"batch_commit_style":                    map[string]any{"type": "string", "enum": []string{"merge", "squash"}},
					"speculative_depth":                     map[string]any{"type": "integer", "minimum": 1, "maximum": 4},
					"runner_backpressure_enabled":           map[string]any{"type": "boolean"},
					"runner_backpressure_waiting_threshold": map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
					"naming":                                namingSchema,
					"repo_allowlist":                        map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"repo_denylist":                         map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
			},
		},
		{
			Name:        "mq_list_pools",
			Description: "List all configured runner concurrency pools and their repository match patterns.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "mq_upsert_pool",
			Description: "Create or update a runner concurrency pool limiting simultaneous active merge pipelines across matching repositories.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"name", "max_active"},
				"properties": map[string]any{
					"name":          map[string]any{"type": "string", "description": "Runner pool name"},
					"max_active":    map[string]any{"type": "integer", "minimum": 1, "description": "Maximum concurrent active pipelines"},
					"enabled":       map[string]any{"type": "boolean", "description": "Whether the pool is enabled (default true)"},
					"repo_patterns": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Glob patterns matching owner/repo (default [\"*\"])"},
				},
			},
		},
		{
			Name:        "mq_delete_pool",
			Description: "Delete a runner concurrency pool by name.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"name"},
				"properties": map[string]any{
					"name": map[string]any{"type": "string", "description": "Runner pool name"},
				},
			},
		},
		{
			Name:        "mq_reconcile_all",
			Description: "Trigger an immediate merge queue reconciliation pass across all managed repositories.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
	}
}

func (s *Server) callSetRepoOverride(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		Repo                               string                     `json:"repo"`
		Paused                             *bool                      `json:"paused"`
		DryRun                             *bool                      `json:"dry_run"`
		PolicyDryRun                       *bool                      `json:"policy_dry_run"`
		EnrollmentMode                     *string                    `json:"enrollment_mode"`
		MergeMethod                        *string                    `json:"merge_method"`
		UpdateStyle                        *string                    `json:"update_style"`
		DeleteBranchAfterMerge             *string                    `json:"delete_branch_after_merge"`
		RequiredChecksMode                 *string                    `json:"required_checks_mode"`
		ExplicitRequiredChecks             *[]string                  `json:"explicit_required_checks"`
		OnActivePush                       *string                    `json:"on_active_push"`
		CITimeoutMin                       *int                       `json:"ci_timeout_min"`
		CIQueueWaitTimeoutMin              *int                       `json:"ci_queue_wait_timeout_min"`
		CIEarlyFailFast                    *bool                      `json:"ci_early_fail_fast"`
		CIFlakyRetryMax                    *int                       `json:"ci_flaky_retry_max"`
		CIFlakyRetryMaxFailedJobs          *int                       `json:"ci_flaky_retry_max_failed_jobs"`
		CIFlakyRetryJobPatterns            *[]string                  `json:"ci_flaky_retry_job_patterns"`
		CancelSupersededMainCI             *bool                      `json:"cancel_superseded_main_ci"`
		CancelQueuedPRCI                   *bool                      `json:"cancel_queued_pr_ci"`
		PRCommandsEnabled                  *bool                      `json:"pr_commands_enabled"`
		RequireApprovalsBeforeEnqueue      *bool                      `json:"require_approvals_before_enqueue"`
		AutoReadySkipFailedCI              *bool                      `json:"auto_ready_skip_failed_ci"`
		PreemptOnUrgent                    *bool                      `json:"preempt_on_urgent"`
		FreezeWindows                      *[]generated.FreezeWindow  `json:"freeze_windows"`
		Lanes                              *[]generated.QueueLane     `json:"lanes"`
		AuthorPriorityWeights              *map[string]int            `json:"author_priority_weights"`
		BotAuthors                         *[]string                  `json:"bot_authors"`
		SupersededMainWorkflows            *[]string                  `json:"superseded_main_workflows"`
		BatchEnabled                       *bool                      `json:"batch_enabled"`
		BatchMaxSize                       *int                       `json:"batch_max_size"`
		BatchMinWaitSec                    *int                       `json:"batch_min_wait_sec"`
		BatchFallbackStrategy              *string                    `json:"batch_fallback_strategy"`
		BatchCommitStyle                   *string                    `json:"batch_commit_style"`
		SpeculativeDepth                   *int                       `json:"speculative_depth"`
		RunnerBackpressureEnabled          *bool                      `json:"runner_backpressure_enabled"`
		RunnerBackpressureWaitingThreshold *int                       `json:"runner_backpressure_waiting_threshold"`
		Naming                             *generated.NamingTemplates `json:"naming"`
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
	patch := railclient.RepoOverridePatch{
		Paused:                             a.Paused,
		DryRun:                             policyDryRun,
		EnrollmentMode:                     a.EnrollmentMode,
		MergeMethod:                        a.MergeMethod,
		UpdateStyle:                        a.UpdateStyle,
		DeleteBranchAfterMerge:             a.DeleteBranchAfterMerge,
		RequiredChecksMode:                 a.RequiredChecksMode,
		ExplicitRequiredChecks:             a.ExplicitRequiredChecks,
		OnActivePush:                       a.OnActivePush,
		CITimeoutMin:                       a.CITimeoutMin,
		CIQueueWaitTimeoutMin:              a.CIQueueWaitTimeoutMin,
		CIEarlyFailFast:                    a.CIEarlyFailFast,
		CIFlakyRetryMax:                    a.CIFlakyRetryMax,
		CIFlakyRetryMaxFailedJobs:          a.CIFlakyRetryMaxFailedJobs,
		CIFlakyRetryJobPatterns:            a.CIFlakyRetryJobPatterns,
		CancelSupersededMainCI:             a.CancelSupersededMainCI,
		CancelQueuedPRCI:                   a.CancelQueuedPRCI,
		PRCommandsEnabled:                  a.PRCommandsEnabled,
		RequireApprovalsBeforeEnqueue:      a.RequireApprovalsBeforeEnqueue,
		AutoReadySkipFailedCI:              a.AutoReadySkipFailedCI,
		PreemptOnUrgent:                    a.PreemptOnUrgent,
		FreezeWindows:                      a.FreezeWindows,
		Lanes:                              a.Lanes,
		AuthorPriorityWeights:              a.AuthorPriorityWeights,
		BotAuthors:                         a.BotAuthors,
		SupersededMainWorkflows:            a.SupersededMainWorkflows,
		BatchEnabled:                       a.BatchEnabled,
		BatchMaxSize:                       a.BatchMaxSize,
		BatchMinWaitSec:                    a.BatchMinWaitSec,
		BatchFallbackStrategy:              a.BatchFallbackStrategy,
		BatchCommitStyle:                   a.BatchCommitStyle,
		SpeculativeDepth:                   a.SpeculativeDepth,
		RunnerBackpressureEnabled:          a.RunnerBackpressureEnabled,
		RunnerBackpressureWaitingThreshold: a.RunnerBackpressureWaitingThreshold,
		Naming:                             a.Naming,
	}
	if preview {
		return s.dryRunSetRepoOverride(ctx, owner, repo, patch)
	}
	return s.client.PatchRepoOverride(ctx, owner, repo, patch)
}

func (s *Server) callPatchPolicy(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		Enabled                            *bool                      `json:"enabled"`
		DryRun                             *bool                      `json:"dry_run"`
		PolicyDryRun                       *bool                      `json:"policy_dry_run"`
		EnrollmentMode                     *string                    `json:"enrollment_mode"`
		MergeMethod                        *string                    `json:"merge_method"`
		UpdateStyle                        *string                    `json:"update_style"`
		DeleteBranchAfterMerge             *string                    `json:"delete_branch_after_merge"`
		OnActivePush                       *string                    `json:"on_active_push"`
		CIQueueWaitTimeoutMin              *int                       `json:"ci_queue_wait_timeout_min"`
		CIEarlyFailFast                    *bool                      `json:"ci_early_fail_fast"`
		CIFlakyRetryMax                    *int                       `json:"ci_flaky_retry_max"`
		CIFlakyRetryMaxFailedJobs          *int                       `json:"ci_flaky_retry_max_failed_jobs"`
		CIFlakyRetryJobPatterns            *[]string                  `json:"ci_flaky_retry_job_patterns"`
		CancelSupersededMainCI             *bool                      `json:"cancel_superseded_main_ci"`
		CancelQueuedPRCI                   *bool                      `json:"cancel_queued_pr_ci"`
		PRCommandsEnabled                  *bool                      `json:"pr_commands_enabled"`
		RequireApprovalsBeforeEnqueue      *bool                      `json:"require_approvals_before_enqueue"`
		AutoReadySkipFailedCI              *bool                      `json:"auto_ready_skip_failed_ci"`
		PreemptOnUrgent                    *bool                      `json:"preempt_on_urgent"`
		FreezeWindows                      *[]generated.FreezeWindow  `json:"freeze_windows"`
		AuthorPriorityWeights              *map[string]int            `json:"author_priority_weights"`
		BotAuthors                         *[]string                  `json:"bot_authors"`
		BatchEnabled                       *bool                      `json:"batch_enabled"`
		BatchMaxSize                       *int                       `json:"batch_max_size"`
		BatchMinWaitSec                    *int                       `json:"batch_min_wait_sec"`
		BatchFallbackStrategy              *string                    `json:"batch_fallback_strategy"`
		BatchCommitStyle                   *string                    `json:"batch_commit_style"`
		SpeculativeDepth                   *int                       `json:"speculative_depth"`
		RunnerBackpressureEnabled          *bool                      `json:"runner_backpressure_enabled"`
		RunnerBackpressureWaitingThreshold *int                       `json:"runner_backpressure_waiting_threshold"`
		Naming                             *generated.NamingTemplates `json:"naming"`
		RepoAllowlist                      *[]string                  `json:"repo_allowlist"`
		RepoDenylist                       *[]string                  `json:"repo_denylist"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	preview := a.DryRun != nil && *a.DryRun
	policyDryRun := a.PolicyDryRun
	if policyDryRun == nil && a.DryRun != nil && !*a.DryRun {
		policyDryRun = a.DryRun
	}
	patch := railclient.PolicyPatch{
		Enabled:                            a.Enabled,
		DryRun:                             policyDryRun,
		EnrollmentMode:                     a.EnrollmentMode,
		MergeMethod:                        a.MergeMethod,
		UpdateStyle:                        a.UpdateStyle,
		DeleteBranchAfterMerge:             a.DeleteBranchAfterMerge,
		OnActivePush:                       a.OnActivePush,
		CIQueueWaitTimeoutMin:              a.CIQueueWaitTimeoutMin,
		CIEarlyFailFast:                    a.CIEarlyFailFast,
		CIFlakyRetryMax:                    a.CIFlakyRetryMax,
		CIFlakyRetryMaxFailedJobs:          a.CIFlakyRetryMaxFailedJobs,
		CIFlakyRetryJobPatterns:            a.CIFlakyRetryJobPatterns,
		CancelSupersededMainCI:             a.CancelSupersededMainCI,
		CancelQueuedPRCI:                   a.CancelQueuedPRCI,
		PRCommandsEnabled:                  a.PRCommandsEnabled,
		RequireApprovalsBeforeEnqueue:      a.RequireApprovalsBeforeEnqueue,
		AutoReadySkipFailedCI:              a.AutoReadySkipFailedCI,
		PreemptOnUrgent:                    a.PreemptOnUrgent,
		FreezeWindows:                      a.FreezeWindows,
		AuthorPriorityWeights:              a.AuthorPriorityWeights,
		BotAuthors:                         a.BotAuthors,
		BatchEnabled:                       a.BatchEnabled,
		BatchMaxSize:                       a.BatchMaxSize,
		BatchMinWaitSec:                    a.BatchMinWaitSec,
		BatchFallbackStrategy:              a.BatchFallbackStrategy,
		BatchCommitStyle:                   a.BatchCommitStyle,
		SpeculativeDepth:                   a.SpeculativeDepth,
		RunnerBackpressureEnabled:          a.RunnerBackpressureEnabled,
		RunnerBackpressureWaitingThreshold: a.RunnerBackpressureWaitingThreshold,
		Naming:                             a.Naming,
		RepoAllowlist:                      a.RepoAllowlist,
		RepoDenylist:                       a.RepoDenylist,
	}
	if preview {
		return s.dryRunPatchPolicy(ctx, patch)
	}
	return s.client.PatchGlobalPolicy(ctx, patch)
}

func (s *Server) callUpsertPool(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		Name         string    `json:"name"`
		MaxActive    int       `json:"max_active"`
		Enabled      *bool     `json:"enabled"`
		RepoPatterns *[]string `json:"repo_patterns"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(a.Name)
	if name == "" {
		return nil, fmt.Errorf("pool name is required")
	}
	if a.MaxActive < 1 {
		return nil, fmt.Errorf("max_active must be >= 1")
	}
	enabled := true
	if a.Enabled != nil {
		enabled = *a.Enabled
	}
	patterns := []string{"*"}
	if a.RepoPatterns != nil {
		patterns = append([]string(nil), (*a.RepoPatterns)...)
	}
	return s.client.UpsertRunnerPool(ctx, name, generated.RunnerPool{
		Name:         name,
		MaxActive:    a.MaxActive,
		Enabled:      enabled,
		RepoPatterns: patterns,
	})
}

func (s *Server) callDeletePool(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var a struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(a.Name)
	if name == "" {
		return nil, fmt.Errorf("pool name is required")
	}
	return s.client.DeleteRunnerPool(ctx, name)
}
