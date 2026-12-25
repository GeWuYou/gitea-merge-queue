-- Add missing composite, partial, and COLLATE NOCASE indexes for hot webhook,
-- auth session, speculative batch pruning, audit event, and duration queries.

CREATE INDEX IF NOT EXISTS idx_webhook_deliveries_repo_outcome_id
  ON webhook_deliveries(repo_full_name COLLATE NOCASE, outcome, id DESC);

CREATE INDEX IF NOT EXISTS idx_auth_sessions_active_family
  ON auth_sessions(family_id, id DESC)
  WHERE consumed_at = '' AND revoked_at = '';

CREATE INDEX IF NOT EXISTS idx_auth_sessions_expires_at
  ON auth_sessions(expires_at);

CREATE INDEX IF NOT EXISTS idx_auth_sessions_consumed_at
  ON auth_sessions(consumed_at)
  WHERE consumed_at != '';

CREATE INDEX IF NOT EXISTS idx_auth_sessions_rotated_from
  ON auth_sessions(rotated_from_id)
  WHERE rotated_from_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_queue_batches_parent
  ON queue_batches(parent_batch_id)
  WHERE parent_batch_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_audit_events_kind_repo
  ON audit_events(kind, repo_full_name COLLATE NOCASE);

CREATE INDEX IF NOT EXISTS idx_queue_items_repo_nocase_state
  ON queue_items(repo_full_name COLLATE NOCASE, state);

CREATE INDEX IF NOT EXISTS idx_queue_batches_repo_nocase_state
  ON queue_batches(repo_full_name COLLATE NOCASE, state);

CREATE INDEX IF NOT EXISTS idx_queue_items_terminal_completed
  ON queue_items(state, completed_at DESC)
  WHERE completed_at != '';
