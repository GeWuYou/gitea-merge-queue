ALTER TABLE users ADD COLUMN gitea_access_token_enc TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN gitea_refresh_token_enc TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN gitea_token_expires_at TEXT NOT NULL DEFAULT '';
