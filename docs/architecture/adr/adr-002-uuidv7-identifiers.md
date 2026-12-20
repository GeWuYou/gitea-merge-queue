# ADR-002: UUIDv7 Entity Primary Keys, Nullable Foreign Keys, and Identifier Governance

- **Status**: Accepted
- **Date**: 2026-12-20
- **Scope**: SQLite schema (`backend/internal/store/sqlite/`), OpenAPI contract (`openapi/openapi.yaml`), backend services/CLI/MCP, React console, and CI gates

## Context

Prior to migration `013_uuidv7_identifiers`, MergeRail stored primary keys for 8 of its 9 independent business entities (`users`, `api_tokens`, `user_passkeys`, `queue_items`, `queue_batches`, `audit_events`, `security_audit_logs`, `auth_sessions`) as SQLite `INTEGER PRIMARY KEY AUTOINCREMENT`, while `cli_auth_requests` used unvalidated UUIDv4 strings and optional foreign keys (`queue_items.batch_id`, `queue_batches.parent_batch_id`, `auth_sessions.rotated_from_id`, `cli_auth_requests.approved_user_id`) relied on `0` integer sentinels instead of real SQL `FOREIGN KEY` constraints.

This created four concrete risks:
1. Public API endpoints exposed sequential integer IDs (`/api/v1/users/{id}`, `/api/v1/auth/tokens/{id}`, `/api/v1/auth/passkeys/{id}`, `attempt_id`), making enumeration trivial and coupling public identifiers to SQLite rowid allocation.
2. Zero-sentinel foreign keys prevented SQLite from enforcing referential integrity (`PRAGMA foreign_key_check`) across optional relationships.
3. Scattered `github.com/google/uuid` UUIDv4 calls lacked canonical validation, timestamp ordering, and centralized governance.
4. High-volume `/api/v1/events` and `/api/v1/audit-logs` queries relied exclusively on `offset` pagination, which drifts when new rows arrive, and error responses lacked stable `message_key` / structured `details[]` contracts for client localization.

## Decision

1. **Canonical Lowercase RFC 9562 UUIDv7 for All 9 Business Entities**:
   - Migrate all 9 `entity` tables via forward-only SQLite migration `013_uuidv7_identifiers` to `TEXT PRIMARY KEY CHECK (length(id) = 36 AND id GLOB ...)` generated via `businessid.New()` before `INSERT` (eliminating `LastInsertId()` on entity tables).
   - For non-empty file-backed SQLite databases, take an automatic `VACUUM INTO '<dbPath>.pre-013.bak'` backup before rebuilding tables on a dedicated `*sql.Conn` with `PRAGMA foreign_keys = OFF` prior to `BEGIN TRANSACTION`, followed by `PRAGMA foreign_keys = ON` and a fail-closed `PRAGMA foreign_key_check` after commit.
   - Seed migrated historical rows with timestamp-ordered UUIDv7s (`identifier.NewV7At`) derived from `created_at`/`enqueued_at`, and remap historical numeric `security_audit_logs.{actor_id,target_id}` references to their new UUIDv7s.

2. **True Nullable Foreign Keys (Zero-Sentinel Removal)**:
   - Convert `queue_items.batch_id`, `queue_batches.parent_batch_id`, `auth_sessions.rotated_from_id`, and `cli_auth_requests.approved_user_id` from `INTEGER NOT NULL DEFAULT 0` to nullable `TEXT REFERENCES <parent>(id)` columns (`0 -> NULL`), updating partial indexes to `IS NULL` / `IS NOT NULL`.

3. **OpenAPI & Backward-Compatible Contract Extensions**:
   - Define `ResourceID` and `DiagnosticID` in `openapi/openapi.yaml` (`x-go-type: string`) and switch all entity ID fields/parameters to `ResourceID`, recording the intentional `integer -> string` breaking changes in `checks/openapi/approved-breaking.json`.
   - Require every non-resource `id`/`*_id` field/parameter to declare `x-identifier-kind` and `x-identifier-reason`.
   - Backward-compatibly extend `ErrorResponse` with optional `message_key` and `details[]`, and add integrity-checked HMAC-SHA256 opaque keyset `cursor` / `next_cursor` / `has_more` pagination on `/api/v1/events` and `/api/v1/audit-logs` while preserving `offset`.

4. **Machine-Verified Governance (`just check-identifiers`)**:
   - Enforce schema & Go AST rules `ID001`–`ID010` via `backend/cmd/id-check` (`backend/internal/idguard`) and OpenAPI/frontend/E2E rules `ID101`–`ID104` via `frontend/checks/check-identifiers.ts`, wired into `Justfile`, `checks/repository/check_suite.py`, `frontend/package.json` (`check:all`), and `.github/workflows/ci.yml`.
   - Keep non-entity tables (`webhook_deliveries`, `global_policy`, `system_settings`, `runner_pools`, `repo_overrides`, `known_repos`, `schema_migrations`, `system_secrets`, `oauth_clients`) explicitly classified and unchanged.

## Consequences

- **Positive**:
  - Chronologically sortable, non-enumerable UUIDv7 primary keys across every public entity with database-enforced format `CHECK` and verified SQLite foreign-key integrity.
  - Zero scattered `uuid.New*` calls or duplicated UUID regexes across Go and TypeScript, guaranteed continuously in CI.
  - Stable cursor pagination and i18n-ready structured API errors without breaking existing `offset`-based or `code`/`message` consumers.
- **Tradeoffs**:
  - Existing external API/CLI/MCP callers passing integer IDs for users, API tokens, passkeys, or `attempt_id` must update to UUIDv7 strings (documented as a SemVer breaking change in `approved-breaking.json`).
  - Migration `013` requires temporary disk headroom equal to the existing SQLite database size to write `<dbPath>.pre-013.bak` safely before rebuilding.

## References

- [Identifier Standard & Governance Gates](../../identifiers.md)
- [ADR Index](./README.md)
