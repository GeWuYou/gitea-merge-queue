CREATE TABLE IF NOT EXISTS queue_batches (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  repo_full_name TEXT NOT NULL,
  base_branch TEXT NOT NULL,
  base_sha TEXT NOT NULL DEFAULT '',
  batch_branch TEXT NOT NULL DEFAULT '',
  batch_pr_number INTEGER NOT NULL DEFAULT 0,
  batch_pr_url TEXT NOT NULL DEFAULT '',
  batch_head_sha TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL,
  member_prs_json TEXT NOT NULL DEFAULT '[]',
  member_commits_json TEXT NOT NULL DEFAULT '{}',
  last_error TEXT NOT NULL DEFAULT '',
  last_ci_summary TEXT NOT NULL DEFAULT '',
  last_ci_url TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  state_entered_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  completed_at TEXT NOT NULL DEFAULT ''
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_queue_batches_single_active
  ON queue_batches(repo_full_name, base_branch)
  WHERE state IN ('BUILDING', 'WAITING_CI', 'MERGING');

CREATE INDEX IF NOT EXISTS idx_queue_batches_repo_state
  ON queue_batches(repo_full_name, state);

ALTER TABLE queue_items ADD COLUMN batch_id INTEGER NOT NULL DEFAULT 0;
ALTER TABLE queue_items ADD COLUMN force_serial INTEGER NOT NULL DEFAULT 0;

DROP INDEX IF EXISTS idx_queue_items_single_active_head;

CREATE UNIQUE INDEX IF NOT EXISTS idx_queue_items_single_active_serial_head
  ON queue_items(repo_full_name, base_branch)
  WHERE batch_id = 0 AND state IN ('CHECKING_HEAD', 'UPDATING', 'AUTO_RESOLVE', 'WAITING_CI', 'MERGING');

CREATE INDEX IF NOT EXISTS idx_queue_items_batch_id
  ON queue_items(batch_id)
  WHERE batch_id > 0;
