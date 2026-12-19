ALTER TABLE cli_auth_requests ADD COLUMN flow_kind TEXT NOT NULL DEFAULT 'cli';
ALTER TABLE cli_auth_requests ADD COLUMN oauth_client_id TEXT NOT NULL DEFAULT '';
ALTER TABLE cli_auth_requests ADD COLUMN oauth_state TEXT NOT NULL DEFAULT '';
ALTER TABLE cli_auth_requests ADD COLUMN oauth_resource TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS oauth_clients (
  client_id TEXT PRIMARY KEY,
  client_name TEXT NOT NULL,
  redirect_uris_json TEXT NOT NULL,
  token_endpoint_auth_method TEXT NOT NULL DEFAULT 'none',
  created_at TEXT NOT NULL,
  last_used_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_oauth_clients_last_used
  ON oauth_clients(last_used_at);
