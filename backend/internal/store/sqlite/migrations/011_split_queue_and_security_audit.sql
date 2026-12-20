-- Split overloaded audit_events into pure queue state transitions (audit_events)
-- and append-only security & administrative audit logs (security_audit_logs).

CREATE TABLE IF NOT EXISTS security_audit_logs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  category TEXT NOT NULL,
  action TEXT NOT NULL,
  result TEXT NOT NULL DEFAULT 'success',
  actor_type TEXT NOT NULL DEFAULT 'system',
  actor_id TEXT NOT NULL DEFAULT '',
  actor_name TEXT NOT NULL DEFAULT '',
  target_type TEXT NOT NULL DEFAULT '',
  target_id TEXT NOT NULL DEFAULT '',
  ip_address TEXT NOT NULL DEFAULT '',
  request_id TEXT NOT NULL DEFAULT '',
  summary TEXT NOT NULL DEFAULT '',
  metadata_json TEXT NOT NULL DEFAULT '{}',
  created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_sec_audit_created_id
  ON security_audit_logs(created_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS idx_sec_audit_category_id
  ON security_audit_logs(category, id DESC);

CREATE INDEX IF NOT EXISTS idx_sec_audit_action_id
  ON security_audit_logs(action, id DESC);

CREATE INDEX IF NOT EXISTS idx_sec_audit_actor_nocase_id
  ON security_audit_logs(actor_name COLLATE NOCASE, id DESC);

CREATE INDEX IF NOT EXISTS idx_sec_audit_target_id
  ON security_audit_logs(target_type, target_id, id DESC);

CREATE TRIGGER IF NOT EXISTS trg_sec_audit_no_update
BEFORE UPDATE ON security_audit_logs
BEGIN
  SELECT RAISE(ABORT, 'security_audit_logs is append-only');
END;

CREATE INDEX IF NOT EXISTS idx_audit_events_repo_nocase_id
  ON audit_events(repo_full_name COLLATE NOCASE, pr_number, id DESC);

CREATE INDEX IF NOT EXISTS idx_audit_events_kind_id
  ON audit_events(kind, id DESC);

-- Idempotent data backfill: move legacy security/admin rows out of audit_events into security_audit_logs.
INSERT INTO security_audit_logs (
  category,
  action,
  result,
  actor_type,
  actor_id,
  actor_name,
  target_type,
  target_id,
  ip_address,
  request_id,
  summary,
  metadata_json,
  created_at
)
SELECT
  CASE kind
    WHEN 'auth_login' THEN 'auth'
    WHEN 'auth_token_reuse_detected' THEN 'auth'
    WHEN 'passkey_registered' THEN 'auth'
    WHEN 'passkey_login' THEN 'auth'
    WHEN 'passkey_clone_warning' THEN 'auth'
    WHEN 'passkey_renamed' THEN 'auth'
    WHEN 'passkey_deleted' THEN 'auth'
    WHEN 'cli_auth_approved' THEN 'auth'
    WHEN 'cli_auth_denied' THEN 'auth'
    WHEN 'cli_auth_exchanged' THEN 'auth'
    WHEN 'mcp_oauth_exchanged' THEN 'auth'
    WHEN 'role_updated' THEN 'access'
    WHEN 'api_token_created' THEN 'access'
    WHEN 'api_token_revoked' THEN 'access'
    WHEN 'policy_updated' THEN 'policy'
    WHEN 'pool_updated' THEN 'policy'
    WHEN 'pool_deleted' THEN 'policy'
    WHEN 'repo_override_updated' THEN 'policy'
    WHEN 'repo_override_deleted' THEN 'policy'
    WHEN 'repo_linked' THEN 'repo'
    WHEN 'repo_unlinked' THEN 'repo'
    WHEN 'repo_paused' THEN 'repo'
    WHEN 'repo_resumed' THEN 'repo'
    WHEN 'batch_prerequisites_enabled' THEN 'repo'
    WHEN 'system_settings_updated' THEN 'system'
    WHEN 'system_backup_created' THEN 'system'
    ELSE 'system'
  END AS category,
  CASE kind
    WHEN 'auth_login' THEN
      CASE
        WHEN instr(lower(message), 'admin_token') > 0 OR instr(lower(message), 'admin token') > 0 THEN 'auth.admin_token_login'
        ELSE 'auth.oauth_login'
      END
    WHEN 'auth_token_reuse_detected' THEN 'auth.token_replay_revoked'
    WHEN 'passkey_registered' THEN 'auth.passkey_registered'
    WHEN 'passkey_login' THEN 'auth.passkey_login'
    WHEN 'passkey_clone_warning' THEN 'auth.passkey_clone_warning'
    WHEN 'passkey_renamed' THEN 'auth.passkey_renamed'
    WHEN 'passkey_deleted' THEN 'auth.passkey_deleted'
    WHEN 'cli_auth_approved' THEN 'auth.cli_approved'
    WHEN 'cli_auth_denied' THEN 'auth.cli_denied'
    WHEN 'cli_auth_exchanged' THEN 'auth.cli_exchanged'
    WHEN 'mcp_oauth_exchanged' THEN 'auth.mcp_exchanged'
    WHEN 'role_updated' THEN 'access.role_updated'
    WHEN 'api_token_created' THEN 'access.api_token_created'
    WHEN 'api_token_revoked' THEN 'access.api_token_revoked'
    WHEN 'policy_updated' THEN 'policy.global_updated'
    WHEN 'pool_updated' THEN 'policy.pool_updated'
    WHEN 'pool_deleted' THEN 'policy.pool_deleted'
    WHEN 'repo_override_updated' THEN 'policy.repo_override_updated'
    WHEN 'repo_override_deleted' THEN 'policy.repo_override_deleted'
    WHEN 'repo_linked' THEN 'repo.linked'
    WHEN 'repo_unlinked' THEN 'repo.unlinked'
    WHEN 'repo_paused' THEN 'repo.paused'
    WHEN 'repo_resumed' THEN 'repo.resumed'
    WHEN 'batch_prerequisites_enabled' THEN 'repo.batch_prerequisites_enabled'
    WHEN 'system_settings_updated' THEN 'system.settings_updated'
    WHEN 'system_backup_created' THEN 'system.backup_created'
    ELSE 'system.' || kind
  END AS action,
  CASE
    WHEN kind = 'cli_auth_denied' THEN 'denied'
    ELSE 'success'
  END AS result,
  CASE
    WHEN COALESCE(actor, '') = '' THEN 'system'
    ELSE 'user'
  END AS actor_type,
  '' AS actor_id,
  COALESCE(actor, '') AS actor_name,
  CASE kind
    WHEN 'auth_login' THEN 'user'
    WHEN 'auth_token_reuse_detected' THEN 'session'
    WHEN 'passkey_registered' THEN 'passkey'
    WHEN 'passkey_login' THEN 'passkey'
    WHEN 'passkey_clone_warning' THEN 'passkey'
    WHEN 'passkey_renamed' THEN 'passkey'
    WHEN 'passkey_deleted' THEN 'passkey'
    WHEN 'cli_auth_approved' THEN 'cli_auth'
    WHEN 'cli_auth_denied' THEN 'cli_auth'
    WHEN 'cli_auth_exchanged' THEN 'session'
    WHEN 'mcp_oauth_exchanged' THEN 'session'
    WHEN 'role_updated' THEN 'user'
    WHEN 'api_token_created' THEN 'api_token'
    WHEN 'api_token_revoked' THEN 'api_token'
    WHEN 'policy_updated' THEN 'policy'
    WHEN 'pool_updated' THEN 'pool'
    WHEN 'pool_deleted' THEN 'pool'
    WHEN 'repo_override_updated' THEN 'repo'
    WHEN 'repo_override_deleted' THEN 'repo'
    WHEN 'repo_linked' THEN 'repo'
    WHEN 'repo_unlinked' THEN 'repo'
    WHEN 'repo_paused' THEN 'repo'
    WHEN 'repo_resumed' THEN 'repo'
    WHEN 'batch_prerequisites_enabled' THEN 'repo'
    WHEN 'system_settings_updated' THEN 'system'
    WHEN 'system_backup_created' THEN 'backup'
    ELSE CASE WHEN repo_full_name != '_system' AND repo_full_name != '' THEN 'repo' ELSE 'system' END
  END AS target_type,
  CASE
    WHEN kind = 'policy_updated' THEN 'global'
    WHEN kind = 'system_settings_updated' THEN 'settings'
    WHEN kind = 'auth_login' THEN COALESCE(actor, '')
    WHEN repo_full_name != '_system' AND repo_full_name != '' THEN repo_full_name
    ELSE ''
  END AS target_id,
  '' AS ip_address,
  '' AS request_id,
  message AS summary,
  COALESCE(NULLIF(details_json, ''), '{}') AS metadata_json,
  created_at
FROM audit_events
WHERE repo_full_name = '_system'
   OR kind IN (
     'auth_login',
     'auth_token_reuse_detected',
     'role_updated',
     'api_token_created',
     'api_token_revoked',
     'passkey_registered',
     'passkey_login',
     'passkey_clone_warning',
     'passkey_renamed',
     'passkey_deleted',
     'cli_auth_approved',
     'cli_auth_denied',
     'cli_auth_exchanged',
     'mcp_oauth_exchanged',
     'policy_updated',
     'pool_updated',
     'pool_deleted',
     'repo_override_updated',
     'repo_override_deleted',
     'repo_linked',
     'repo_unlinked',
     'repo_paused',
     'repo_resumed',
     'batch_prerequisites_enabled',
     'system_settings_updated',
     'system_backup_created'
   )
ORDER BY id ASC;

DELETE FROM audit_events
WHERE repo_full_name = '_system'
   OR kind IN (
     'auth_login',
     'auth_token_reuse_detected',
     'role_updated',
     'api_token_created',
     'api_token_revoked',
     'passkey_registered',
     'passkey_login',
     'passkey_clone_warning',
     'passkey_renamed',
     'passkey_deleted',
     'cli_auth_approved',
     'cli_auth_denied',
     'cli_auth_exchanged',
     'mcp_oauth_exchanged',
     'policy_updated',
     'pool_updated',
     'pool_deleted',
     'repo_override_updated',
     'repo_override_deleted',
     'repo_linked',
     'repo_unlinked',
     'repo_paused',
     'repo_resumed',
     'batch_prerequisites_enabled',
     'system_settings_updated',
     'system_backup_created'
   );
