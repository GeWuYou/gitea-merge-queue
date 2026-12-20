ALTER TABLE queue_batches ADD COLUMN parent_batch_id INTEGER NOT NULL DEFAULT 0;
ALTER TABLE queue_batches ADD COLUMN train_position INTEGER NOT NULL DEFAULT 0;

DROP INDEX IF EXISTS idx_queue_batches_single_active;

CREATE UNIQUE INDEX IF NOT EXISTS idx_queue_batches_active_pos
  ON queue_batches(repo_full_name, base_branch, train_position)
  WHERE state IN ('BUILDING', 'WAITING_CI', 'MERGING');

CREATE INDEX IF NOT EXISTS idx_queue_batches_created_at
  ON queue_batches(created_at);
