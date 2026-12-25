-- 016: Normalized 3-table RBAC schema (users, roles, role_permissions) with deterministic UUIDv7 system roles.

CREATE TABLE IF NOT EXISTS roles (
  id TEXT PRIMARY KEY CHECK (length(id) = 36 AND id GLOB '[0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f]-[0-9a-f][0-9a-f][0-9a-f][0-9a-f]-7[0-9a-f][0-9a-f][0-9a-f]-[89ab][0-9a-f][0-9a-f][0-9a-f]-[0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f]'),
  slug TEXT NOT NULL UNIQUE COLLATE NOCASE,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  is_system INTEGER NOT NULL DEFAULT 0,
  rank INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS role_permissions (
  role_id TEXT NOT NULL REFERENCES roles(id) ON DELETE CASCADE,
  capability TEXT NOT NULL,
  created_at TEXT NOT NULL,
  PRIMARY KEY (role_id, capability)
);

CREATE INDEX IF NOT EXISTS idx_role_permissions_cap
  ON role_permissions(capability);

ALTER TABLE users ADD COLUMN role_id TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_users_role_id
  ON users(role_id);

-- Deterministic canonical UUIDv7 system roles: viewer (10), operator (20), admin (30).
INSERT OR IGNORE INTO roles (id, slug, name, description, is_system, rank, created_at, updated_at) VALUES
  ('01900000-0000-7000-8000-000000000001', 'viewer', 'Viewer', 'Read-only access to dashboards, queues, repositories, policies, events, and metrics.', 1, 10, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z'),
  ('01900000-0000-7000-8000-000000000002', 'operator', 'Operator', 'Operate merge queues and manage repository enrollment in addition to read access.', 1, 20, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z'),
  ('01900000-0000-7000-8000-000000000003', 'admin', 'Administrator', 'Full administrative control including policies, system updates, and RBAC management.', 1, 30, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z');

-- Seed canonical capabilities for viewer (6).
INSERT OR IGNORE INTO role_permissions (role_id, capability, created_at) VALUES
  ('01900000-0000-7000-8000-000000000001', 'dashboard.read', '2026-01-01T00:00:00Z'),
  ('01900000-0000-7000-8000-000000000001', 'queues.read', '2026-01-01T00:00:00Z'),
  ('01900000-0000-7000-8000-000000000001', 'repos.read', '2026-01-01T00:00:00Z'),
  ('01900000-0000-7000-8000-000000000001', 'policies.read', '2026-01-01T00:00:00Z'),
  ('01900000-0000-7000-8000-000000000001', 'events.read', '2026-01-01T00:00:00Z'),
  ('01900000-0000-7000-8000-000000000001', 'metrics.read', '2026-01-01T00:00:00Z');

-- Seed canonical capabilities for operator (8).
INSERT OR IGNORE INTO role_permissions (role_id, capability, created_at) VALUES
  ('01900000-0000-7000-8000-000000000002', 'dashboard.read', '2026-01-01T00:00:00Z'),
  ('01900000-0000-7000-8000-000000000002', 'queues.read', '2026-01-01T00:00:00Z'),
  ('01900000-0000-7000-8000-000000000002', 'queues.operate', '2026-01-01T00:00:00Z'),
  ('01900000-0000-7000-8000-000000000002', 'repos.read', '2026-01-01T00:00:00Z'),
  ('01900000-0000-7000-8000-000000000002', 'repos.write', '2026-01-01T00:00:00Z'),
  ('01900000-0000-7000-8000-000000000002', 'policies.read', '2026-01-01T00:00:00Z'),
  ('01900000-0000-7000-8000-000000000002', 'events.read', '2026-01-01T00:00:00Z'),
  ('01900000-0000-7000-8000-000000000002', 'metrics.read', '2026-01-01T00:00:00Z');

-- Seed canonical capabilities for admin (11).
INSERT OR IGNORE INTO role_permissions (role_id, capability, created_at) VALUES
  ('01900000-0000-7000-8000-000000000003', 'dashboard.read', '2026-01-01T00:00:00Z'),
  ('01900000-0000-7000-8000-000000000003', 'queues.read', '2026-01-01T00:00:00Z'),
  ('01900000-0000-7000-8000-000000000003', 'queues.operate', '2026-01-01T00:00:00Z'),
  ('01900000-0000-7000-8000-000000000003', 'repos.read', '2026-01-01T00:00:00Z'),
  ('01900000-0000-7000-8000-000000000003', 'repos.write', '2026-01-01T00:00:00Z'),
  ('01900000-0000-7000-8000-000000000003', 'policies.read', '2026-01-01T00:00:00Z'),
  ('01900000-0000-7000-8000-000000000003', 'policies.write', '2026-01-01T00:00:00Z'),
  ('01900000-0000-7000-8000-000000000003', 'events.read', '2026-01-01T00:00:00Z'),
  ('01900000-0000-7000-8000-000000000003', 'metrics.read', '2026-01-01T00:00:00Z'),
  ('01900000-0000-7000-8000-000000000003', 'system.update', '2026-01-01T00:00:00Z'),
  ('01900000-0000-7000-8000-000000000003', 'users.manage', '2026-01-01T00:00:00Z');

-- Backfill users.role_id from matching role slug (falling back to viewer for any unmatched legacy value).
UPDATE users
SET role_id = COALESCE(
  (SELECT id FROM roles WHERE lower(roles.slug) = lower(users.role)),
  '01900000-0000-7000-8000-000000000001'
)
WHERE role_id = '';
