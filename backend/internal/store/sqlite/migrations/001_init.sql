CREATE TABLE IF NOT EXISTS schema_migrations (
  version TEXT PRIMARY KEY,
  applied_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS global_policy (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  version INTEGER NOT NULL,
  policy_json TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS runner_pools (
  name TEXT PRIMARY KEY,
  max_active INTEGER NOT NULL CHECK (max_active >= 1),
  repo_patterns_json TEXT NOT NULL,
  enabled INTEGER NOT NULL DEFAULT 1,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS repo_overrides (
  repo_full_name TEXT PRIMARY KEY,
  paused INTEGER NOT NULL DEFAULT 0,
  override_json TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS queue_items (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  repo_full_name TEXT NOT NULL,
  pr_number INTEGER NOT NULL,
  base_branch TEXT NOT NULL,
  head_branch TEXT NOT NULL,
  head_sha TEXT NOT NULL,
  base_sha TEXT NOT NULL DEFAULT '',
  bot_updated_sha TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL,
  author TEXT NOT NULL DEFAULT '',
  html_url TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL,
  priority_weight INTEGER NOT NULL DEFAULT 50,
  priority_label TEXT NOT NULL DEFAULT '',
  depends_on_json TEXT NOT NULL DEFAULT '[]',
  author_push_count INTEGER NOT NULL DEFAULT 0,
  conflict_check_count INTEGER NOT NULL DEFAULT 0,
  last_error TEXT NOT NULL DEFAULT '',
  last_ci_summary TEXT NOT NULL DEFAULT '',
  last_ci_url TEXT NOT NULL DEFAULT '',
  enqueued_at TEXT NOT NULL,
  state_entered_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

-- Enforce at most one open queue entry per (repo, pr_number).
CREATE UNIQUE INDEX IF NOT EXISTS idx_queue_items_open_pr
  ON queue_items(repo_full_name, pr_number)
  WHERE state IN ('QUEUED', 'WAITING_DEP', 'CHECKING_HEAD', 'UPDATING', 'AUTO_RESOLVE', 'WAITING_CI', 'MERGING');

-- Enforce at most one active head PR per (repo, base_branch).
CREATE UNIQUE INDEX IF NOT EXISTS idx_queue_items_single_active_head
  ON queue_items(repo_full_name, base_branch)
  WHERE state IN ('CHECKING_HEAD', 'UPDATING', 'AUTO_RESOLVE', 'WAITING_CI', 'MERGING');

CREATE INDEX IF NOT EXISTS idx_queue_items_repo_state
  ON queue_items(repo_full_name, state);

CREATE TABLE IF NOT EXISTS audit_events (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  repo_full_name TEXT NOT NULL,
  pr_number INTEGER NOT NULL DEFAULT 0,
  kind TEXT NOT NULL,
  from_state TEXT NOT NULL DEFAULT '',
  to_state TEXT NOT NULL DEFAULT '',
  head_sha TEXT NOT NULL DEFAULT '',
  message TEXT NOT NULL,
  details_json TEXT NOT NULL DEFAULT '{}',
  created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_audit_events_created_at
  ON audit_events(created_at DESC);

CREATE INDEX IF NOT EXISTS idx_audit_events_repo_pr
  ON audit_events(repo_full_name, pr_number);

CREATE TABLE IF NOT EXISTS known_repos (
  full_name TEXT PRIMARY KEY,
  default_branch TEXT NOT NULL,
  default_merge_style TEXT NOT NULL DEFAULT 'merge',
  html_url TEXT NOT NULL DEFAULT '',
  last_seen_at TEXT NOT NULL
);
