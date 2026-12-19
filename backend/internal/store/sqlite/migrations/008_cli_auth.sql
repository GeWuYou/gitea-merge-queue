ALTER TABLE auth_sessions ADD COLUMN session_kind TEXT NOT NULL DEFAULT 'web';
ALTER TABLE auth_sessions ADD COLUMN client_name TEXT NOT NULL DEFAULT '';
ALTER TABLE auth_sessions ADD COLUMN role_cap TEXT NOT NULL DEFAULT '';
ALTER TABLE auth_sessions ADD COLUMN scopes_json TEXT NOT NULL DEFAULT '[]';

CREATE TABLE IF NOT EXISTS cli_auth_requests (
  id TEXT PRIMARY KEY,
  user_code TEXT NOT NULL UNIQUE,
  device_code_hash TEXT NOT NULL UNIQUE,
  code_challenge TEXT NOT NULL,
  loopback_uri TEXT NOT NULL DEFAULT '',
  client_name TEXT NOT NULL,
  requested_ip TEXT NOT NULL DEFAULT '',
  requested_preset TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'pending',
  approved_user_id INTEGER NOT NULL DEFAULT 0,
  approved_role TEXT NOT NULL DEFAULT '',
  approved_scopes_json TEXT NOT NULL DEFAULT '[]',
  approved_expires_in_days INTEGER NOT NULL DEFAULT 0,
  auth_code_hash TEXT NOT NULL DEFAULT '',
  auth_code_expires_at TEXT NOT NULL DEFAULT '',
  expires_at TEXT NOT NULL,
  created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_cli_auth_requests_expires
  ON cli_auth_requests(expires_at);

CREATE INDEX IF NOT EXISTS idx_cli_auth_requests_auth_code
  ON cli_auth_requests(auth_code_hash);
