# ADR-001: Single-Binary SQLite, OpenAPI-First, and AI-Native Parity

- **Status**: Accepted
- **Date**: 2026-12-20
- **Scope**: Repository architecture (`backend/`, `frontend/`, `openapi/`, `checks/`)

## Context

MergeRail is a self-hosted merge queue service targeting Gitea and Forgejo deployments—ranging from single-node homelabs to compact team CI hosts. Operators expect zero-dependency installation, predictable memory usage (`512m` container limit), and safe crash recovery, while both human operators and AI coding agents need complete, deterministic visibility and control over queue state, policies, and diagnostics.

At the same time, MergeRail adopts Aruhaia-style repository governance (OpenAPI contract gates, deterministic frontend design-token/UI checks, unified check suites, and expiring container vulnerability allowlists) without inheriting infrastructure weight designed for multi-service PostgreSQL/Turborepo platforms.

## Decision

1. **Single-Binary Deployment with Pure-Go SQLite & Embedded SPA**:
   - Ship `mergeraild` as a single static `CGO_ENABLED=0` Go binary embedding the built React console via `go:embed` (`backend/internal/webui/`) and persisting state in pure-Go SQLite (`modernc.org/sqlite`) with WAL mode and forward-only embedded SQL migrations (`backend/internal/store/sqlite/migrations/`).
   - Keep runtime container images minimal (`alpine:3.25` + `git`, running as non-root `65532:65532`).
   - Enforce migration immutability and static parameterized SQL queries via `checks/backend/check_sql_migrations.py`.

2. **OpenAPI-First Contract (`openapi/openapi.yaml`)**:
   - Treat `openapi/openapi.yaml` as the single source of truth for all `/api/v1/*` HTTP contracts.
   - Generate Go strict server interfaces/DTOs (`oapi-codegen`) and TypeScript wire types (`openapi-typescript`) via `just generate-api`, enforced in CI with `check-api-generated`, `check-openapi`, and `check-api-breaking`.

3. **AI-Native Parity (Hard Invariant)**:
   - Every new or modified operational `/api/v1/*` HTTP capability MUST be exposed to AI agents via both the native `mergerail` CLI (`backend/cmd/mergerail`) and `mcpserver` MCP tools (`backend/internal/mcpserver`, shared across stdio and Streamable HTTP transports) in the same change.
   - Only genuinely browser/ceremony-only flows (such as interactive OAuth2 redirects, WebAuthn/Passkey browser ceremonies, or SSE UI push streams) may be exempted, and every exemption must be explicitly documented with its rationale.

4. **Deliberate Non-Adoptions**:
   - **No Ent ORM**: Explicit SQL queries in `backend/internal/store/sqlite` keep transaction boundaries, partial unique indexes (`idx_queue_batches_active_pos`), SQLite locking semantics, and binary size transparent without code-generated ORM indirection.
   - **No PostgreSQL**: Requiring an external database server breaks MergeRail's single-binary / single-volume (`/data`) deployment model and adds operational overhead unnecessary for per-repo mutexed merge-queue workloads.
   - **No Turborepo**: MergeRail has a single Go module (`backend/`) and a single React SPA (`frontend/`) coordinated cleanly by `Justfile`, Bun workspaces, and `checks/repository/check_suite.py`; adding a Node/Turbo build orchestrator would duplicate task graphs without meaningful caching benefit.

## Consequences

- **Positive**:
  - Zero external database dependencies, trivial backup/restore of `/data`, and fast local/CI test execution using isolated in-memory or temporary SQLite databases.
  - AI agents and CLI users never lag behind WebUI features; operational workflows remain scriptable and verifiable end-to-end.
  - Governance checks (`just check-governance`, `just check-compose`, `just check-local-plan`) run with Python stdlib and native project tools alone.
- **Tradeoffs**:
  - MergeRail runs as a single active writer instance per SQLite database rather than horizontally scaled active-active API replicas.
  - Contributors adding operational `/api/v1/*` endpoints must update OpenAPI, handler, `railclient`, `mergerail` CLI, and `mcpserver` together in one cohesive change.
