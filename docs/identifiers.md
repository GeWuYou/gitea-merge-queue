# Identifier Standard & Governance Gates

MergeRail enforces a single, machine-verified identifier standard across SQLite persistence, Go services, OpenAPI contracts, the React console, CLI/MCP clients, and E2E tests.

## Canonical Format

All public business entity IDs (`ResourceID`) and request/operation diagnostic correlation IDs (`DiagnosticID`) use **canonical lowercase RFC 9562 UUIDv7** (`36` characters):

```text
^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$
```

- **Time-ordered**: Leading 48-bit Unix millisecond timestamp preserves chronological ordering in SQLite B-tree indexes and keyset cursor pagination (`ORDER BY created_at DESC, id DESC`).
- **Fail-closed generation**: All UUIDv7 values are minted server-side via `backend/internal/identifier` (`businessid.New()`, `diagnosticid.New()`, and `identifier.NewV7At(...)` for historical migration backfill). Entropy failures propagate immediately with zero fallback to UUIDv4 or timestamps.
- **No client-minted entity IDs**: Frontend and E2E code never synthesize business entity IDs; they treat server-returned IDs as opaque strings and validate format exclusively through `frontend/src/platform/businessId.ts` (`isBusinessId`) and `frontend/src/platform/diagnosticId.ts` (`isDiagnosticId`).

## SQLite Table Classification (18 Owned Tables)

Every owned SQLite table MUST be classified in `backend/internal/store/sqlite/identifier_policy.go`:

| Kind | Tables | Primary Key Contract |
| :--- | :--- | :--- |
| `entity` (9) | `users`, `api_tokens`, `user_passkeys`, `queue_items`, `queue_batches`, `audit_events`, `security_audit_logs`, `auth_sessions`, `cli_auth_requests` | `TEXT PRIMARY KEY CHECK (length(id) = 36 AND id GLOB ...)` generated via `businessid.New()`. Optional foreign keys (`queue_items.batch_id`, `queue_batches.parent_batch_id`, `auth_sessions.rotated_from_id`, `cli_auth_requests.approved_user_id`) use true SQL `NULL` rather than `0` sentinels. |
| `internal` (1) | `webhook_deliveries` | Internal 30-day rolling telemetry; never exposed as a public resource ID. |
| `singleton` (2) | `global_policy`, `system_settings` | Fixed `id = 1` singleton row guarded by `CHECK (id = 1)` and CAS `version`. |
| `natural` (4) | `runner_pools`, `repo_overrides`, `known_repos`, `schema_migrations` | Domain natural keys (`name`, `repo_full_name`, `full_name`, migration filename). |
| `security` (2) | `system_secrets`, `oauth_clients` | Internal secret purpose key or opaque RFC 7591 OAuth 2.1 `client_id`. |

## OpenAPI & Contract Annotations

- `openapi/openapi.yaml` defines `components.schemas.ResourceID` and `components.schemas.DiagnosticID` with the canonical lowercase UUIDv7 regex pattern and `x-go-type: string`.
- Every schema property and path/query parameter named `id` or `*_id` MUST either `$ref` `ResourceID`/`DiagnosticID` or declare both:
  - `x-identifier-kind`: one of `natural`, `security`, `idempotency`, `client`, `diagnostic`, `historical`, or `third-party`.
  - `x-identifier-reason`: non-empty justification explaining why the identifier is not a `ResourceID`.
- Paginated endpoints declare `minimum: 1` on `limit` and `minimum: 0` on `offset`. `/api/v1/events` and `/api/v1/audit-logs` additionally expose integrity-checked opaque HMAC-SHA256 keyset cursors (`cursor`, `next_cursor`, `has_more`) bound to normalized query filters while keeping `offset` backward-compatible.
- `ErrorResponse` includes optional `message_key` (`error.<code>`) and structured `details[]` (`location`, `path`, `code`, `message`, `message_key`) for localized client rendering.

## Static & Schema Enforcement Gates (`just check-identifiers`)

Run `just check-identifiers` locally to execute both backend and frontend gates:

### Backend Gates (`backend/cmd/id-check`, `backend/internal/idguard`)

- **ID001**: Every SQLite table in the migrated schema is classified in `IdentifierPolicies` with a valid kind, and non-`entity` tables include a non-empty `Reason`.
- **ID002**: Every `entity` table has a single `TEXT` primary key named `id`.
- **ID003**: No `entity` table uses `AUTOINCREMENT`.
- **ID004**: Every `entity` table enforces the canonical lowercase UUIDv7 `CHECK` constraint (`identifier.SQLiteIDCheck`).
- **ID005**: Every SQLite `FOREIGN KEY` column matches the storage type of its target primary key.
- **ID006**: Every non-PK `*_id` column has either a real SQLite `FOREIGN KEY`, a declared `References` table with matching type, or a reasoned `TextReferences` exception with `TEXT` storage.
- **ID007**: Direct `github.com/google/uuid` imports and `uuid.New*`/`uuid.Must*` calls are forbidden outside `internal/identifier`.
- **ID008**: Local ad-hoc ID factories (`new*ID`, `generate*ID`, etc.) synthesizing IDs from clocks, randomness, hashes, formatting, or counters are forbidden outside approved identifier packages.
- **ID009**: Duplicated UUIDv7 regex/glob patterns and manual `len(x) == 36` checks are forbidden outside approved identifier packages.
- **ID010**: No stale tables or column names remain in `IdentifierPolicies`.

### Frontend, OpenAPI & E2E Gates (`frontend/checks/check-identifiers.ts`)

- **ID101**: `openapi/openapi.yaml` defines canonical `ResourceID` and `DiagnosticID`, every `id`/`*_id` field and parameter references them or declares valid `x-identifier-kind` + `x-identifier-reason`, and paginated `limit`/`offset` bounds are declared.
- **ID102**: Frontend production code (`frontend/src/`) never imports UUID/ID generator packages or synthesizes IDs via `crypto.randomUUID()` or local factories.
- **ID103**: Frontend production code never duplicates UUIDv7 regexes or manual `.length === 36` checks outside `src/platform/{businessId,diagnosticId}.ts`.
- **ID104**: E2E tests (`tests/e2e/`) never import UUID generator libraries, duplicate UUIDv7 regexes, or fabricate entity IDs with `crypto.randomUUID()`.

## Related Documents

- [ADR-002: UUIDv7 Entity Primary Keys, Nullable Foreign Keys, and Identifier Governance](./architecture/adr/adr-002-uuidv7-identifiers.md)
- [Reference & Naming Registry](./naming.md)
- [Documentation Index](./README.md)
