package mcpserver

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/railclient"
)

type dryRunChange struct {
	Before any `json:"before"`
	After  any `json:"after"`
}

func buildDryRunResult(action string, before, after any) map[string]any {
	beforeMap := toJSONObjectMap(before)
	afterMap := toJSONObjectMap(after)
	changes := make(map[string]dryRunChange)

	for k, afterVal := range afterMap {
		beforeVal, exists := beforeMap[k]
		if !exists || !reflect.DeepEqual(beforeVal, afterVal) {
			changes[k] = dryRunChange{Before: beforeVal, After: afterVal}
		}
	}
	for k, beforeVal := range beforeMap {
		if _, exists := afterMap[k]; !exists {
			changes[k] = dryRunChange{Before: beforeVal, After: nil}
		}
	}
	return map[string]any{
		"dry_run": true,
		"action":  action,
		"before":  before,
		"after":   after,
		"changes": changes,
	}
}

func toJSONObjectMap(v any) map[string]any {
	raw, err := json.Marshal(v)
	if err != nil {
		return map[string]any{}
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil || out == nil {
		return map[string]any{}
	}
	return out
}

func (s *Server) dryRunPatchPolicy(ctx context.Context, patch railclient.PolicyPatch) (any, error) {
	before, err := s.client.GetGlobalPolicy(ctx)
	if err != nil {
		return nil, err
	}
	after := railclient.ApplyGlobalPolicyPatch(before, patch)
	return buildDryRunResult("mq_patch_policy", before, after), nil
}

func (s *Server) dryRunSetRepoOverride(ctx context.Context, owner, repo string, patch railclient.RepoOverridePatch) (any, error) {
	fullName := owner + "/" + repo
	before := generated.RepoOverride{RepoFullName: fullName}
	if list, err := s.client.ListRepoOverrides(ctx); err == nil {
		for _, item := range list.Overrides {
			if strings.EqualFold(item.RepoFullName, fullName) {
				before = item
				break
			}
		}
	}
	after := railclient.ApplyRepoOverridePatch(before, patch)
	after.RepoFullName = fullName
	return buildDryRunResult("mq_set_repo_override", before, after), nil
}

func (s *Server) dryRunLinkRepo(ctx context.Context, owner, repo string, req generated.LinkRepoRequest) (any, error) {
	fullName := owner + "/" + repo
	gp, err := s.client.GetGlobalPolicy(ctx)
	if err != nil {
		return nil, err
	}
	before := map[string]any{
		"repo_full_name": fullName,
		"repo_allowlist": gp.RepoAllowlist,
		"repo_denylist":  gp.RepoDenylist,
	}
	afterAllow := append([]string(nil), gp.RepoAllowlist...)
	afterDeny := make([]string, 0, len(gp.RepoDenylist))
	for _, p := range gp.RepoDenylist {
		if !strings.EqualFold(strings.TrimSpace(p), fullName) {
			afterDeny = append(afterDeny, p)
		}
	}
	if len(afterAllow) > 0 && !containsFold(afterAllow, fullName) && !containsFold(afterAllow, "*") && !containsFold(afterAllow, "*/*") {
		afterAllow = append(afterAllow, fullName)
	}
	after := map[string]any{
		"repo_full_name":             fullName,
		"repo_allowlist":             afterAllow,
		"repo_denylist":              afterDeny,
		"grant_bot_collaborator":     req.GrantBotCollaborator,
		"bot_permission":             req.BotPermission,
		"enrollment_mode":            req.EnrollmentMode,
		"pool_name":                  req.PoolName,
		"policy_dry_run":             req.DryRun,
		"sync_labels":                req.SyncLabels,
		"enable_batch_prerequisites": req.EnableBatchPrerequisites,
	}
	return buildDryRunResult("mq_link_repo", before, after), nil
}

func (s *Server) dryRunUpdateSettings(ctx context.Context, patch railclient.SystemSettingsPatch) (any, error) {
	cur, err := s.client.GetSystemSettings(ctx)
	if err != nil {
		return nil, err
	}
	nextReq := railclient.ApplySystemSettingsPatch(cur, patch)
	return buildDryRunResult("mq_update_settings", cur.Settings, nextReq.Settings), nil
}

func containsFold(items []string, target string) bool {
	for _, it := range items {
		if strings.EqualFold(strings.TrimSpace(it), target) {
			return true
		}
	}
	return false
}
