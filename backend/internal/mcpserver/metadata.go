package mcpserver

import (
	"context"
	"fmt"

	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
)

type toolMeta struct {
	requiredCaps []auth.Capability
	annotations  toolAnnotations
}

func boolHint(v bool) *bool {
	return &v
}

func ann(readOnly, destructive, idempotent, openWorld bool) toolAnnotations {
	return toolAnnotations{
		ReadOnlyHint:    boolHint(readOnly),
		DestructiveHint: boolHint(destructive),
		IdempotentHint:  boolHint(idempotent),
		OpenWorldHint:   boolHint(openWorld),
	}
}

var toolMetadataRegistry = map[string]toolMeta{
	// Diagnostics, overview, analytics & queues
	"mq_diagnose":                   {[]auth.Capability{auth.CapDashboardRead}, ann(true, false, true, true)},
	"mq_get_overview":               {[]auth.Capability{auth.CapDashboardRead}, ann(true, false, true, false)},
	"mq_list_runners":               {[]auth.Capability{auth.CapDashboardRead}, ann(true, false, true, true)},
	"mq_get_analytics":              {[]auth.Capability{auth.CapDashboardRead}, ann(true, false, true, false)},
	"mq_get_flaky_jobs":             {[]auth.Capability{auth.CapDashboardRead}, ann(true, false, true, false)},
	"mq_create_diagnostics_bundle":  {[]auth.Capability{auth.CapDashboardRead}, ann(true, false, true, true)},
	"mq_list_queues":                {[]auth.Capability{auth.CapQueuesRead}, ann(true, false, true, false)},
	"mq_get_queue_item_diagnostics": {[]auth.Capability{auth.CapQueuesRead}, ann(true, false, true, false)},
	"mq_wait_pr":                    {[]auth.Capability{auth.CapQueuesRead}, ann(true, false, true, false)},
	"mq_list_queue_history":         {[]auth.Capability{auth.CapQueuesRead}, ann(true, false, true, false)},
	"mq_list_events":                {[]auth.Capability{auth.CapEventsRead}, ann(true, false, true, false)},

	// Webhook deliveries & DLQ replay
	"mq_list_webhook_deliveries": {[]auth.Capability{auth.CapDashboardRead}, ann(true, false, true, false)},
	"mq_get_webhook_delivery":    {[]auth.Capability{auth.CapDashboardRead}, ann(true, false, true, false)},
	"mq_replay_webhook_delivery": {[]auth.Capability{auth.CapQueuesOperate}, ann(false, false, false, true)},

	// Repositories & queue operations
	"mq_list_repos":           {[]auth.Capability{auth.CapReposRead}, ann(true, false, true, true)},
	"mq_list_available_repos": {[]auth.Capability{auth.CapReposRead}, ann(true, false, true, true)},
	"mq_link_repo":            {[]auth.Capability{auth.CapReposWrite, auth.CapPoliciesWrite}, ann(false, false, true, true)},
	"mq_unlink_repo":          {[]auth.Capability{auth.CapReposWrite, auth.CapPoliciesWrite}, ann(false, true, true, false)},
	"mq_operate_queue":        {[]auth.Capability{auth.CapQueuesOperate}, ann(false, true, false, true)},
	"mq_reconcile_all":        {[]auth.Capability{auth.CapQueuesOperate}, ann(false, false, true, true)},

	// Policies, simulator & runner pools
	"mq_get_policy":           {[]auth.Capability{auth.CapPoliciesRead}, ann(true, false, true, false)},
	"mq_patch_policy":         {[]auth.Capability{auth.CapPoliciesWrite}, ann(false, false, true, false)},
	"mq_list_repo_overrides":  {[]auth.Capability{auth.CapPoliciesRead}, ann(true, false, true, false)},
	"mq_set_repo_override":    {[]auth.Capability{auth.CapPoliciesWrite}, ann(false, false, true, false)},
	"mq_delete_repo_override": {[]auth.Capability{auth.CapPoliciesWrite}, ann(false, true, true, false)},
	"mq_simulate_policy":      {[]auth.Capability{auth.CapPoliciesRead}, ann(true, false, true, true)},
	"mq_list_pools":           {[]auth.Capability{auth.CapPoliciesRead}, ann(true, false, true, false)},
	"mq_upsert_pool":          {[]auth.Capability{auth.CapPoliciesWrite}, ann(false, false, true, false)},
	"mq_delete_pool":          {[]auth.Capability{auth.CapPoliciesWrite}, ann(false, true, true, false)},

	// Naming catalog & templates
	"mq_get_naming":     {[]auth.Capability{auth.CapPoliciesRead}, ann(true, false, true, false)},
	"mq_preview_naming": {[]auth.Capability{auth.CapPoliciesRead}, ann(true, false, true, false)},
	"mq_set_naming":     {[]auth.Capability{auth.CapPoliciesWrite}, ann(false, false, true, false)},

	// Access, tokens, sessions, passkeys & audit logs
	"mq_list_audit_logs":      {[]auth.Capability{auth.CapUsersManage}, ann(true, false, true, false)},
	"mq_list_users":           {[]auth.Capability{auth.CapUsersManage}, ann(true, false, true, false)},
	"mq_get_user":             {[]auth.Capability{auth.CapUsersManage}, ann(true, false, true, false)},
	"mq_create_user":          {[]auth.Capability{auth.CapUsersManage}, ann(false, false, false, false)},
	"mq_update_user":          {[]auth.Capability{auth.CapUsersManage}, ann(false, false, true, false)},
	"mq_delete_user":          {[]auth.Capability{auth.CapUsersManage}, ann(false, true, true, false)},
	"mq_list_permissions":     {[]auth.Capability{auth.CapDashboardRead}, ann(true, false, true, false)},
	"mq_list_roles":           {[]auth.Capability{auth.CapDashboardRead}, ann(true, false, true, false)},
	"mq_get_role":             {[]auth.Capability{auth.CapDashboardRead}, ann(true, false, true, false)},
	"mq_create_role":          {[]auth.Capability{auth.CapUsersManage}, ann(false, false, false, false)},
	"mq_update_role":          {[]auth.Capability{auth.CapUsersManage}, ann(false, false, true, false)},
	"mq_delete_role":          {[]auth.Capability{auth.CapUsersManage}, ann(false, true, true, false)},
	"mq_set_role_permissions": {[]auth.Capability{auth.CapUsersManage}, ann(false, false, true, false)},
	"mq_list_sessions":        {[]auth.Capability{auth.CapDashboardRead}, ann(true, false, true, false)},
	"mq_revoke_session":       {[]auth.Capability{auth.CapDashboardRead}, ann(false, true, true, false)},
	"mq_list_tokens":          {[]auth.Capability{auth.CapDashboardRead}, ann(true, false, true, false)},
	"mq_create_token":         {[]auth.Capability{auth.CapDashboardRead}, ann(false, false, false, false)},
	"mq_revoke_token":         {[]auth.Capability{auth.CapDashboardRead}, ann(false, true, true, false)},
	"mq_rotate_api_token":     {[]auth.Capability{auth.CapDashboardRead}, ann(false, true, false, false)},
	"mq_list_passkeys":        {[]auth.Capability{auth.CapDashboardRead}, ann(true, false, true, false)},
	"mq_rename_passkey":       {[]auth.Capability{auth.CapDashboardRead}, ann(false, false, true, false)},
	"mq_delete_passkey":       {[]auth.Capability{auth.CapDashboardRead}, ann(false, true, true, false)},

	// Notifications
	"mq_list_notify_channels":   {[]auth.Capability{auth.CapUsersManage}, ann(true, false, true, false)},
	"mq_create_notify_channel":  {[]auth.Capability{auth.CapUsersManage}, ann(false, false, false, false)},
	"mq_update_notify_channel":  {[]auth.Capability{auth.CapUsersManage}, ann(false, false, true, false)},
	"mq_delete_notify_channel":  {[]auth.Capability{auth.CapUsersManage}, ann(false, true, true, false)},
	"mq_test_notify_channel":    {[]auth.Capability{auth.CapUsersManage}, ann(false, false, false, true)},
	"mq_list_notify_deliveries": {[]auth.Capability{auth.CapUsersManage}, ann(true, false, true, false)},

	// System settings, backups & self-update
	"mq_get_settings":             {[]auth.Capability{auth.CapUsersManage}, ann(true, false, true, false)},
	"mq_update_settings":          {[]auth.Capability{auth.CapUsersManage}, ann(false, false, true, false)},
	"mq_probe_forge":              {[]auth.Capability{auth.CapUsersManage}, ann(true, false, true, true)},
	"mq_backup_database":          {[]auth.Capability{auth.CapUsersManage}, ann(false, false, false, false)},
	"mq_list_system_backups":      {[]auth.Capability{auth.CapUsersManage}, ann(true, false, true, false)},
	"mq_test_notify":              {[]auth.Capability{auth.CapUsersManage}, ann(false, false, false, true)},
	"mq_get_server_update":        {[]auth.Capability{auth.CapDashboardRead}, ann(true, false, true, false)},
	"mq_check_server_update":      {[]auth.Capability{auth.CapSystemUpdate}, ann(false, false, true, true)},
	"mq_apply_server_update":      {[]auth.Capability{auth.CapSystemUpdate}, ann(false, true, false, true)},
	"mq_get_server_update_status": {[]auth.Capability{auth.CapDashboardRead}, ann(true, false, true, false)},
}

func applyToolMetadata(defs []toolDefinition) []toolDefinition {
	for i := range defs {
		if meta, ok := toolMetadataRegistry[defs[i].Name]; ok {
			a := meta.annotations
			defs[i].Annotations = &a
		}
	}
	return defs
}

func (s *Server) visibleToolDefinitions(ctx context.Context) []toolDefinition {
	all := toolDefinitions()
	actor := auth.ActorFromContext(ctx)
	if actor == nil {
		return all
	}
	out := make([]toolDefinition, 0, len(all))
	for _, def := range all {
		meta, ok := toolMetadataRegistry[def.Name]
		if !ok || len(meta.requiredCaps) == 0 {
			out = append(out, def)
			continue
		}
		allowed := true
		for _, capReq := range meta.requiredCaps {
			if capReq != "" && auth.Authorize(actor, capReq) != nil {
				allowed = false
				break
			}
		}
		if allowed {
			out = append(out, def)
		}
	}
	return out
}

func authorizeTool(ctx context.Context, name string) error {
	actor := auth.ActorFromContext(ctx)
	if actor == nil {
		return nil
	}
	meta, ok := toolMetadataRegistry[name]
	if !ok {
		return nil
	}
	for _, capReq := range meta.requiredCaps {
		if capReq != "" && auth.Authorize(actor, capReq) != nil {
			return fmt.Errorf("403 forbidden: %w: missing capability %s", domain.ErrForbidden, capReq)
		}
	}
	return nil
}
