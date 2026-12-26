package domain

// Authoritative batch incompatibility codes emitted by RepoDiagnostic.
const (
	BatchIncompatApprovalsRequired    = "repo.batch.approvals_required"
	BatchIncompatFastForwardDisabled  = "repo.batch.fast_forward_disabled"
	BatchIncompatManualMergeDisabled  = "repo.batch.manual_merge_disabled"
	BatchIncompatBranchProtUnreadable = "repo.batch.branch_protection_unreadable"
)

// AllBatchIncompatibilityCodes returns every registered batch incompatibility code.
func AllBatchIncompatibilityCodes() []string {
	return []string{
		BatchIncompatApprovalsRequired,
		BatchIncompatBranchProtUnreadable,
		BatchIncompatFastForwardDisabled,
		BatchIncompatManualMergeDisabled,
	}
}

// AllNamingErrorCodes returns every structured naming validation error code.
func AllNamingErrorCodes() []string {
	return []string{
		"naming.empty",
		"naming.hash_before_internal_ref",
		"naming.malformed_placeholder",
		"naming.missing_required_variable",
		"naming.newline_in_title",
		"naming.too_long",
		"naming.unknown_slot",
		"naming.unknown_variable",
		"naming.variable_not_allowed_in_slot",
	}
}

// AllUserSources returns every user authentication source enum stored in users.source.
func AllUserSources() []string {
	return []string{
		"break_glass",
		"forgejo_oauth",
		"gitea_oauth",
		"github_oauth",
		"gitlab_oauth",
		"manual",
	}
}

// AllWebhookOutcomes returns every webhook delivery outcome enum recorded in webhook_deliveries.outcome.
func AllWebhookOutcomes() []string {
	return []string{
		"accepted",
		"bad_request",
		"ignored",
		"invalid_signature",
	}
}

// AllRuntimeMessageKeys returns every structured runtime message key rendered by the Web UI.
// Keep sorted for deterministic snapshot diffs and 2-way frontend parity checking.
func AllRuntimeMessageKeys() []string {
	out := make([]string, len(runtimeMessageKeys))
	copy(out, runtimeMessageKeys)
	return out
}

var runtimeMessageKeys = []string{
	// Security audit summaries (audit_summary.*)
	"audit_summary.admin_token_login",
	"audit_summary.api_token_created",
	"audit_summary.api_token_revoked",
	"audit_summary.api_token_rotated",
	"audit_summary.batch_prereqs_enabled",
	"audit_summary.cli_approved",
	"audit_summary.cli_denied",
	"audit_summary.cli_exchanged",
	"audit_summary.diagnostics_bundle_created",
	"audit_summary.global_policy_updated",
	"audit_summary.login_failed",
	"audit_summary.logout",
	"audit_summary.mcp_approved",
	"audit_summary.mcp_client_registered",
	"audit_summary.mcp_denied",
	"audit_summary.mcp_exchanged",
	"audit_summary.naming_updated",
	"audit_summary.notify_channel_created",
	"audit_summary.notify_channel_deleted",
	"audit_summary.notify_channel_updated",
	"audit_summary.oauth_login",
	"audit_summary.passkey_clone_warning",
	"audit_summary.passkey_deleted",
	"audit_summary.passkey_login",
	"audit_summary.passkey_registered",
	"audit_summary.passkey_renamed",
	"audit_summary.pool_deleted",
	"audit_summary.pool_updated",
	"audit_summary.pr_command_denied",
	"audit_summary.pr_command_executed",
	"audit_summary.pr_command_failed",
	"audit_summary.queue_rerun_failed",
	"audit_summary.repo_linked",
	"audit_summary.repo_override_deleted",
	"audit_summary.repo_override_updated",
	"audit_summary.repo_paused",
	"audit_summary.repo_resumed",
	"audit_summary.repo_unlinked",
	"audit_summary.role_created",
	"audit_summary.role_deleted",
	"audit_summary.role_modified",
	"audit_summary.role_permissions_updated",
	"audit_summary.role_updated",
	"audit_summary.session_revoked",
	"audit_summary.system_backup_created",
	"audit_summary.system_settings_updated",
	"audit_summary.system_update_applied",
	"audit_summary.token_replay_revoked",
	"audit_summary.user_created",
	"audit_summary.user_deleted",
	"audit_summary.webhook_delivery_replayed",

	// CI evaluation & observation summaries (ci.*)
	"ci.actions_run_concluded",
	"ci.actions_run_concluded_quoted",
	"ci.actions_run_status",
	"ci.actions_run_still",
	"ci.all_checks_passed",
	"ci.all_required_actions_verified",
	"ci.all_required_checks_passed",
	"ci.batch_waiting_ci",
	"ci.check_failed",
	"ci.check_status",
	"ci.checks_in_progress",
	"ci.early_job_failed",
	"ci.missing_verified_actions_run",
	"ci.no_checks_appeared",
	"ci.prefixed_summary",
	"ci.required_check_failed",
	"ci.required_checks_missing",
	"ci.train_waiting_predecessor",
	"ci.waiting_checks_appear",
	"ci.waiting_for_runner",
	"ci.waiting_required_checks",
	"ci.waiting_verified_actions_run",

	// Queue item diagnostic evidence (diag.*)
	"diag.candidate_confirmation_pending",
	"diag.ejection_classified",
	"diag.event_transition",
	"diag.merge_confirmation_pending",
	"diag.runner_pool_full",
	"diag.terminal_state_reached",
	"diag.unknown_blocker",
	"diag.waiting_dependencies",

	// Queue lifecycle event messages (event_msg.*)
	"event_msg.author_push_limit_requeued",
	"event_msg.author_push_requeued",
	"event_msg.author_push_reverify",
	"event_msg.base_drifted_before_merge",
	"event_msg.base_retargeted",
	"event_msg.batch_aborted",
	"event_msg.batch_ci_passed",
	"event_msg.batch_conflict_ejected",
	"event_msg.batch_created",
	"event_msg.batch_fallback",
	"event_msg.batch_member_changed",
	"event_msg.batch_member_deferred",
	"event_msg.batch_merged",
	"event_msg.batch_preempted",
	"event_msg.batch_timeout_retry",
	"event_msg.behind_base",
	"event_msg.branch_updated",
	"event_msg.candidate_ci_cancelled",
	"event_msg.ci_early_fail_fast",
	"event_msg.ci_flaky_retried",
	"event_msg.conflict_auto_resolve",
	"event_msg.dependencies_changed",
	"event_msg.dependencies_satisfied",
	"event_msg.dry_run_requeued",
	"event_msg.enqueued",
	"event_msg.head_drifted_before_merge",
	"event_msg.main_ci_cancelled",
	"event_msg.manual_promote",
	"event_msg.manual_rerun_failed",
	"event_msg.manual_retry",
	"event_msg.merge_head_drift",
	"event_msg.merged",
	"event_msg.merged_externally",
	"event_msg.pr_command_hold",
	"event_msg.pr_command_unhold",
	"event_msg.promoted_to_head",
	"event_msg.queued_pr_ci_cancelled",
	"event_msg.queued_pr_ci_retriggered",
	"event_msg.train_promoted",
	"event_msg.up_to_date",
	"event_msg.up_to_date_ci_retriggered",
	"event_msg.verified_candidate_drifted",
	"event_msg.verified_candidate_requires_build",
	"event_msg.verified_checks_changed",

	// Queue / batch last_error messages (queue_err.*)
	"queue_err.merge_rejected",
	"queue_err.merge_write_pending_candidate_readback",
	"queue_err.merge_write_pending_readback",
	"queue_err.raw_detail",
}
