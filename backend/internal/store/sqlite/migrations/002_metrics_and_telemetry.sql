ALTER TABLE queue_items ADD COLUMN promoted_at TEXT NOT NULL DEFAULT '';
ALTER TABLE queue_items ADD COLUMN ci_started_at TEXT NOT NULL DEFAULT '';
ALTER TABLE queue_items ADD COLUMN completed_at TEXT NOT NULL DEFAULT '';
ALTER TABLE queue_items ADD COLUMN branch_update_count INTEGER NOT NULL DEFAULT 0;
ALTER TABLE queue_items ADD COLUMN eject_category TEXT NOT NULL DEFAULT '';
ALTER TABLE queue_items ADD COLUMN merged_by_queue INTEGER NOT NULL DEFAULT 0;

UPDATE queue_items
  SET completed_at = updated_at
  WHERE completed_at = '' AND state IN ('MERGED', 'EJECTED', 'REMOVED');

UPDATE queue_items
  SET merged_by_queue = 1
  WHERE state = 'MERGED'
    AND merged_by_queue = 0
    AND EXISTS (
      SELECT 1 FROM audit_events e
      WHERE lower(e.repo_full_name) = lower(queue_items.repo_full_name)
        AND e.pr_number = queue_items.pr_number
        AND e.kind = 'merged'
    );

CREATE INDEX IF NOT EXISTS idx_queue_items_state_updated
  ON queue_items(state, updated_at DESC);

CREATE INDEX IF NOT EXISTS idx_queue_items_completed
  ON queue_items(completed_at DESC)
  WHERE state IN ('MERGED', 'EJECTED', 'REMOVED');

CREATE INDEX IF NOT EXISTS idx_audit_events_kind_created
  ON audit_events(kind, created_at DESC);

CREATE TABLE IF NOT EXISTS webhook_deliveries (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  event TEXT NOT NULL,
  event_type TEXT NOT NULL DEFAULT '',
  action TEXT NOT NULL DEFAULT '',
  repo_full_name TEXT NOT NULL DEFAULT '',
  outcome TEXT NOT NULL,
  message TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_webhook_deliveries_created_at
  ON webhook_deliveries(created_at DESC);
