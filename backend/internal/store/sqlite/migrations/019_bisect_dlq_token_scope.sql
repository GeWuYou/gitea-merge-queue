-- 019: Candidate kind & bisect lineage on queue_batches, webhook DLQ/replay telemetry,
-- and per-credential repository scope restrictions.

ALTER TABLE queue_batches ADD COLUMN candidate_kind TEXT NOT NULL DEFAULT 'batch';
ALTER TABLE queue_batches ADD COLUMN bisect_parent_id TEXT NOT NULL DEFAULT '';
ALTER TABLE queue_batches ADD COLUMN bisect_side TEXT NOT NULL DEFAULT '';
ALTER TABLE queue_batches ADD COLUMN bisect_depth INTEGER NOT NULL DEFAULT 0;

ALTER TABLE webhook_deliveries ADD COLUMN delivery_id TEXT NOT NULL DEFAULT '';
ALTER TABLE webhook_deliveries ADD COLUMN http_status INTEGER NOT NULL DEFAULT 0;
ALTER TABLE webhook_deliveries ADD COLUMN duration_ms INTEGER NOT NULL DEFAULT 0;
ALTER TABLE webhook_deliveries ADD COLUMN payload_json TEXT NOT NULL DEFAULT '';
ALTER TABLE webhook_deliveries ADD COLUMN replayed_at TEXT NOT NULL DEFAULT '';
ALTER TABLE webhook_deliveries ADD COLUMN replayed_by TEXT NOT NULL DEFAULT '';

ALTER TABLE api_tokens ADD COLUMN allowed_repos_json TEXT NOT NULL DEFAULT '[]';
ALTER TABLE auth_sessions ADD COLUMN allowed_repos_json TEXT NOT NULL DEFAULT '[]';
ALTER TABLE cli_auth_requests ADD COLUMN allowed_repos_json TEXT NOT NULL DEFAULT '[]';

CREATE INDEX IF NOT EXISTS idx_webhook_deliveries_outcome_id
  ON webhook_deliveries(outcome, id DESC);

CREATE INDEX IF NOT EXISTS idx_webhook_deliveries_repo_id
  ON webhook_deliveries(repo_full_name COLLATE NOCASE, id DESC);
