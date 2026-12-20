package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/GeWuYou/mergerail/internal/railclient"
)

func (s *Server) callSetRepoOverride(ctx context.Context, rawArgs json.RawMessage) (any, error) {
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
		SpeculativeDepth        *int      `json:"speculative_depth"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	owner, repo, ok := splitRepo(a.Repo)
	if !ok {
		return nil, fmt.Errorf("invalid repo %q: expected owner/repo", a.Repo)
	}
	return s.client.PatchRepoOverride(ctx, owner, repo, railclient.RepoOverridePatch{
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
		SpeculativeDepth:        a.SpeculativeDepth,
	})
}

func (s *Server) callPatchPolicy(ctx context.Context, rawArgs json.RawMessage) (any, error) {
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
		SpeculativeDepth       *int      `json:"speculative_depth"`
		RepoAllowlist          *[]string `json:"repo_allowlist"`
		RepoDenylist           *[]string `json:"repo_denylist"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return nil, err
	}
	return s.client.PatchGlobalPolicy(ctx, railclient.PolicyPatch{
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
		SpeculativeDepth:       a.SpeculativeDepth,
		RepoAllowlist:          a.RepoAllowlist,
		RepoDenylist:           a.RepoDenylist,
	})
}
