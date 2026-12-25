package domain

// QueueEventKind enumerates every pure merge-queue state transition event kind
// stored in audit_events and exposed via GET /api/v1/events.
// Kept cleanly formatted so frontend/checks/check-event-kind-parity.ts can parse
// every QueueEvent* constant deterministically.
type QueueEventKind string

// Supported merge-queue state transition event kinds.
const (
	QueueEventEnqueued                       QueueEventKind = "enqueued"
	QueueEventPromotedToHead                 QueueEventKind = "promoted_to_head"
	QueueEventPromotedPriority               QueueEventKind = "promoted_priority"
	QueueEventManualRetry                    QueueEventKind = "manual_retry"
	QueueEventDependenciesSatisfied          QueueEventKind = "dependencies_satisfied"
	QueueEventDependenciesChanged            QueueEventKind = "dependencies_changed"
	QueueEventBaseRetargeted                 QueueEventKind = "base_retargeted"
	QueueEventBehindBase                     QueueEventKind = "behind_base"
	QueueEventUpToDate                       QueueEventKind = "up_to_date"
	QueueEventUpToDateCIRetriggered          QueueEventKind = "up_to_date_ci_retriggered"
	QueueEventBranchUpdated                  QueueEventKind = "branch_updated"
	QueueEventConflictAutoResolve            QueueEventKind = "conflict_auto_resolve"
	QueueEventConflictResolved               QueueEventKind = "conflict_resolved"
	QueueEventCIPassed                       QueueEventKind = "ci_passed"
	QueueEventCIFlakyRetried                 QueueEventKind = "ci_flaky_retried"
	QueueEventCIEarlyFailFast                QueueEventKind = "ci_early_fail_fast"
	QueueEventMerged                         QueueEventKind = "merged"
	QueueEventMergeReconciled                QueueEventKind = "merge_reconciled"
	QueueEventMergedExternally               QueueEventKind = "merged_externally"
	QueueEventEjected                        QueueEventKind = "ejected"
	QueueEventRemoved                        QueueEventKind = "removed"
	QueueEventBaseDrifted                    QueueEventKind = "base_drifted"
	QueueEventBaseDriftedBeforeMerge         QueueEventKind = "base_drifted_before_merge"
	QueueEventHeadDriftedBeforeMerge         QueueEventKind = "head_drifted_before_merge"
	QueueEventMergeHeadDrift                 QueueEventKind = "merge_head_drift"
	QueueEventAuthorPushReverify             QueueEventKind = "author_push_reverify"
	QueueEventAuthorPushRequeued             QueueEventKind = "author_push_requeued"
	QueueEventAuthorPushLimitRequeued        QueueEventKind = "author_push_limit_requeued"
	QueueEventVerifiedCandidateDrifted       QueueEventKind = "verified_candidate_drifted"
	QueueEventVerifiedCandidateRequiresBuild QueueEventKind = "verified_candidate_requires_build"
	QueueEventVerifiedChecksChanged          QueueEventKind = "verified_checks_changed"
	QueueEventSupersededMainCICancelled      QueueEventKind = "superseded_main_ci_cancelled"
	QueueEventQueuedPRCICancelled            QueueEventKind = "queued_pr_ci_cancelled"
	QueueEventQueuedPRCIRetriggered          QueueEventKind = "queued_pr_ci_retriggered"
	QueueEventCandidateCICancelled           QueueEventKind = "candidate_ci_cancelled"
	QueueEventBatchCreated                   QueueEventKind = "batch_created"
	QueueEventBatchCIPassed                  QueueEventKind = "batch_ci_passed"
	QueueEventBatchMemberChanged             QueueEventKind = "batch_member_changed"
	QueueEventBatchMemberDeferred            QueueEventKind = "batch_member_deferred"
	QueueEventBatchMerged                    QueueEventKind = "batch_merged"
	QueueEventBatchConflictEjected           QueueEventKind = "batch_conflict_ejected"
	QueueEventBatchFallback                  QueueEventKind = "batch_fallback"
	QueueEventBatchAborted                   QueueEventKind = "batch_aborted"
	QueueEventBatchPreempted                 QueueEventKind = "batch_preempted"
	QueueEventTrainPromoted                  QueueEventKind = "train_promoted"
	QueueEventTrainCascadeAborted            QueueEventKind = "train_cascade_aborted"
	QueueEventDryRunCheck                    QueueEventKind = "dry_run_check"
	QueueEventDryRunMergeReady               QueueEventKind = "dry_run_merge_ready"
	QueueEventDryRunRequeued                 QueueEventKind = "dry_run_requeued"
	QueueEventPRCommand                      QueueEventKind = "pr_command"
)

// SecurityAuditCategory groups admin-only security & operations audit records.
type SecurityAuditCategory string

// Supported security audit categories.
const (
	AuditCategoryAuth   SecurityAuditCategory = "auth"
	AuditCategoryAccess SecurityAuditCategory = "access"
	AuditCategoryPolicy SecurityAuditCategory = "policy"
	AuditCategoryRepo   SecurityAuditCategory = "repo"
	AuditCategorySystem SecurityAuditCategory = "system"
)

// SecurityAuditResult captures the outcome of an audited security/admin operation.
type SecurityAuditResult string

// Supported security audit outcomes.
const (
	AuditResultSuccess SecurityAuditResult = "success"
	AuditResultDenied  SecurityAuditResult = "denied"
	AuditResultFailed  SecurityAuditResult = "failed"
)

// SecurityAuditActorType identifies the principal category that initiated an audited operation.
type SecurityAuditActorType string

// Supported security audit actor types.
const (
	AuditActorUser     SecurityAuditActorType = "user"
	AuditActorAPIToken SecurityAuditActorType = "api_token"
	AuditActorCLI      SecurityAuditActorType = "cli"
	AuditActorMCP      SecurityAuditActorType = "mcp"
	AuditActorSystem   SecurityAuditActorType = "system"
)

// SecurityAuditAction enumerates every dot-namespaced security & operations audit action
// stored in security_audit_logs and exposed via admin-only GET /api/v1/audit-logs.
// Kept cleanly formatted so frontend/checks/check-event-kind-parity.ts can parse
// every AuditAction* constant deterministically.
type SecurityAuditAction string

// Supported security and administrative audit actions.
const (
	AuditActionOAuthLogin                SecurityAuditAction = "auth.oauth_login"
	AuditActionAdminTokenLogin           SecurityAuditAction = "auth.admin_token_login"
	AuditActionPasskeyLogin              SecurityAuditAction = "auth.passkey_login"
	AuditActionPasskeyRegistered         SecurityAuditAction = "auth.passkey_registered"
	AuditActionPasskeyRenamed            SecurityAuditAction = "auth.passkey_renamed"
	AuditActionPasskeyDeleted            SecurityAuditAction = "auth.passkey_deleted"
	AuditActionPasskeyCloneWarning       SecurityAuditAction = "auth.passkey_clone_warning"
	AuditActionTokenReplayRevoked        SecurityAuditAction = "auth.token_replay_revoked"
	AuditActionCLIApproved               SecurityAuditAction = "auth.cli_approved"
	AuditActionCLIDenied                 SecurityAuditAction = "auth.cli_denied"
	AuditActionCLIExchanged              SecurityAuditAction = "auth.cli_exchanged"
	AuditActionMCPApproved               SecurityAuditAction = "auth.mcp_approved"
	AuditActionMCPDenied                 SecurityAuditAction = "auth.mcp_denied"
	AuditActionMCPExchanged              SecurityAuditAction = "auth.mcp_exchanged"
	AuditActionMCPClientRegistered       SecurityAuditAction = "auth.mcp_client_registered"
	AuditActionLogout                    SecurityAuditAction = "auth.logout"
	AuditActionLoginFailed               SecurityAuditAction = "auth.login_failed"
	AuditActionRoleUpdated               SecurityAuditAction = "access.role_updated"
	AuditActionRoleCreated               SecurityAuditAction = "access.role_created"
	AuditActionRoleModified              SecurityAuditAction = "access.role_modified"
	AuditActionRoleDeleted               SecurityAuditAction = "access.role_deleted"
	AuditActionRolePermissionsUpdated    SecurityAuditAction = "access.role_permissions_updated"
	AuditActionUserCreated               SecurityAuditAction = "access.user_created"
	AuditActionUserDeleted               SecurityAuditAction = "access.user_deleted"
	AuditActionSessionRevoked            SecurityAuditAction = "access.session_revoked"
	AuditActionAPITokenCreated           SecurityAuditAction = "access.api_token_created"
	AuditActionAPITokenRotated           SecurityAuditAction = "access.api_token_rotated"
	AuditActionAPITokenRevoked           SecurityAuditAction = "access.api_token_revoked"
	AuditActionPolicyGlobalUpdated       SecurityAuditAction = "policy.global_updated"
	AuditActionPolicyPoolUpdated         SecurityAuditAction = "policy.pool_updated"
	AuditActionPolicyPoolDeleted         SecurityAuditAction = "policy.pool_deleted"
	AuditActionPolicyRepoOverrideUpdated SecurityAuditAction = "policy.repo_override_updated"
	AuditActionPolicyRepoOverrideDeleted SecurityAuditAction = "policy.repo_override_deleted"
	AuditActionPolicyNamingUpdated       SecurityAuditAction = "policy.naming_updated"
	AuditActionRepoLinked                SecurityAuditAction = "repo.linked"
	AuditActionRepoUnlinked              SecurityAuditAction = "repo.unlinked"
	AuditActionRepoPaused                SecurityAuditAction = "repo.paused"
	AuditActionRepoResumed               SecurityAuditAction = "repo.resumed"
	AuditActionRepoBatchPrereqsEnabled   SecurityAuditAction = "repo.batch_prerequisites_enabled"
	AuditActionQueueRerunFailed          SecurityAuditAction = "repo.queue_rerun_failed"
	AuditActionPRCommand                 SecurityAuditAction = "repo.pr_command"
	AuditActionSystemSettingsUpdated     SecurityAuditAction = "system.settings_updated"
	AuditActionSystemBackupCreated       SecurityAuditAction = "system.backup_created"
	AuditActionSystemUpdateApplied       SecurityAuditAction = "system.update_applied"
	AuditActionNotifyChannelCreated      SecurityAuditAction = "system.notify_channel_created"
	AuditActionNotifyChannelUpdated      SecurityAuditAction = "system.notify_channel_updated"
	AuditActionNotifyChannelDeleted      SecurityAuditAction = "system.notify_channel_deleted"
	AuditActionWebhookDeliveryReplayed   SecurityAuditAction = "system.webhook_delivery_replayed"
	AuditActionDiagnosticsBundleCreated  SecurityAuditAction = "system.diagnostics_bundle_created"
)
