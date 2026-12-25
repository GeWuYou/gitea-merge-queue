-- 020: Monorepo opt-in disjoint path glob lanes on queue_items and queue_batches,
-- and deterministic conflict auto-resolve attempt counter on queue_items.

ALTER TABLE queue_items ADD COLUMN lane TEXT NOT NULL DEFAULT '';
ALTER TABLE queue_items ADD COLUMN auto_resolve_count INTEGER NOT NULL DEFAULT 0;
ALTER TABLE queue_batches ADD COLUMN lane TEXT NOT NULL DEFAULT '';

DROP INDEX IF EXISTS idx_queue_batches_active_pos;

CREATE UNIQUE INDEX IF NOT EXISTS idx_queue_batches_active_pos_lane
  ON queue_batches(repo_full_name, base_branch, lane, train_position)
  WHERE state IN ('BUILDING', 'WAITING_CI', 'MERGING');

DROP INDEX IF EXISTS idx_queue_items_single_active_serial_head;

CREATE UNIQUE INDEX IF NOT EXISTS idx_queue_items_single_active_serial_head_lane
  ON queue_items(repo_full_name, base_branch, lane)
  WHERE batch_id IS NULL AND state IN ('CHECKING_HEAD', 'UPDATING', 'AUTO_RESOLVE', 'WAITING_CI', 'MERGING');
