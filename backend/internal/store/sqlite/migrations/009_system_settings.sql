CREATE TABLE IF NOT EXISTS system_settings (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  version INTEGER NOT NULL DEFAULT 1,
  settings_json TEXT NOT NULL,
  updated_at DATETIME NOT NULL
);
