# AGENTS.md

Contributor and AI agent guide for `mergerail` (aligned with the Aruhaia full-stack architecture, adapted for Go + React `shadcn/ui`).

## Architecture Boundaries

- **OpenAPI (`openapi/openapi.yaml`)**: Single source of truth for `/api/v1/*` HTTP contracts. Run `just generate-api` to regenerate both Go strict handlers (`backend/internal/api/generated/api.gen.go`) and TypeScript types (`frontend/src/api/generated/schema.d.ts`). Never hand-edit generated files.
- **Backend (`backend/`)**: Go 1.26, Gin (`gin.New()`, `ContextWithFallback = true`), pure-Go SQLite (`modernc.org/sqlite`) with WAL mode and forward-only migrations.
  - `backend/cmd/mergeraild/`: process entry (`main.go`) and explicit constructor assembly (`assemble_*.go`). Zero `init()` side effects.
  - `backend/internal/api/generated/`: `oapi-codegen` strict server interface & wire DTOs.
  - `backend/internal/requestid/` & `backend/internal/httpresponse/`: canonical UUIDv7 request IDs, structured JSON `RequestLog`, panic `Recovery`, and safe error envelope.
  - `backend/internal/router/`: Gin router wiring strict API handlers, raw `POST /webhook` (preserving raw bytes for HMAC-SHA256 verification), capability-guarded `GET /metrics` (`metrics.read`), Gitea OAuth2 browser routes (`/api/v1/auth/oauth/forge/start|callback`), authenticated SSE stream (`GET /api/v1/stream`), dual-token auth middleware, and embedded SPA fallback.
  - `backend/internal/realtime/`: In-process coalescing SSE topic broker (`Broker`) and `ObserveStore` persistence decorator publishing capability-filterable invalidation topics (`overview`, `queues`, `events`, `analytics`, `repos`, `policies`, `settings`). Close `Broker` before `http.Server.Shutdown` so open SSE streams exit immediately.
  - `backend/internal/auth/`: Standard Dual-Token Auth (in-memory HS256 Access JWT + rotating HttpOnly opaque Refresh Token with atomic family reuse detection), Gitea OAuth2 + PKCE (`MERGERAIL_FORGE_PUBLIC_URL` vs internal `MERGERAIL_FORGE_URL`), break-glass `MERGERAIL_ADMIN_TOKEN`, revocable `mrk_...` Service API Tokens, R1 3-role × 11-capability RBAC (`Authorize`), Origin CSRF guard, and per-IP sliding-window rate limiter.
  - `backend/internal/domain/`: pure domain models, queue & batch state machine enums, structured `EjectCategory` classification, stage timing helpers (`LeadTimeSec`/`WaitTimeSec`/`CITimeSec`), sentinel errors (`ErrForbidden`, `ErrTokenReused`, `ErrLastAdmin`), policy merging & validation, and the authoritative reference & naming registry (`refs.go`, `naming*.go`). Must not import Gin, generated DTOs, or SQL drivers.
- **Reference & Naming Registry ([docs/naming.md](docs/naming.md))**:
  - `backend/internal/domain/refs.go` and `backend/internal/domain/naming.go` are the single source of truth for internal reference prefixes (`B-` candidate, `A-` attempt, reserved `Q-/E-/R-/P-/S-`), candidate kinds (`batch`/`train`/`single`, reserved `bisect`/`priority`/`rollback`), frozen wire identifiers (`mq-batch-`, `mq:batch`), and the 5 configurable naming slots. Any new prefix or kind must be registered there first, and `docs/naming.md` regenerated via `UPDATE_NAMING_DOCS=1 go test ./internal/domain -run TestNamingDocsUpToDate` (enforced by `TestNamingDocsUpToDate`).
  - **Forge Reference Hygiene**: `#N` is reserved strictly for real Forge PR/issue numbers. Internal IDs must always render via `domain.FormatRef` / `FormatCandidateRef` / `FormatAttemptRef` (enforced by `TestForgeReferenceHygiene`) so Gitea/Forgejo never creates false cross-references to unrelated issues. Frozen wire identifiers (`mq-batch-`, `mq:batch`) must never be renamed.
  - **PR vs. Commit Text Hygiene**: User PR titles embedded into ephemeral candidate PR titles/bodies must pass through `NeutralizeForgeTitleRefs` / `ForgeInlineLiteral`; commit subjects preserve `{title}` verbatim so author issue-closing keywords remain intact.
  - **AI-Native Entrypoints**: Agents inspecting or updating naming templates should prefer `mq_get_naming`, `mq_preview_naming`, `mq_set_naming` (MCP) or `mergerail naming show|preview|set --json` (CLI), backed by `GET /api/v1/naming/catalog`, `POST /api/v1/naming/preview`, `PATCH /api/v1/naming`, and `.mergerail.toml` `[naming]`.
  - `backend/internal/forge/`: Forge provider port (`Client`) and Gitea REST v1 adapter (`forge/gitea`), including ephemeral batch PR creation/close, branch deletion, `manually-merged` close, and repo merge-setting updates.
  - `backend/internal/gitops/`: Isolated local git workspace builder (`ExecBuilder`) for speculative batch branches (`mq-batch-<id>`), passing credentials via `GIT_CONFIG_COUNT` env vars (never argv or `.git/config`) with `core.hooksPath=/dev/null` and single-PR conflict ejection.
  - `backend/internal/store/`: Persistence port (`Store`) and pure-Go SQLite adapter (`store/sqlite`, forward-only migrations `001_init.sql`..`004_auth_and_rbac.sql`, 30-day rolling `webhook_deliveries` retention, expired `auth_sessions` pruning).
  - `backend/internal/policy/`: Dynamic runtime policy manager (Global + Runner Pools + Per-Repo Overrides + optional `.gitea/merge-queue.toml`). Hot read paths (`/api/v1/analytics`, `/metrics`) MUST call `EffectiveLocal(...)` to guarantee zero outbound Gitea HTTP calls.
  - `backend/internal/scheduler/`: Serial + Speculative Batching + Runner-Pool-throttled merge queue engine, preempted queued-PR CI cancellation (`cancel_queued_pr_ci`), dual-source CI check evaluator, `Depends-On` parser, superseded `main` CI canceller, background reconciler, stage telemetry & `ManualRetry`.
  - `backend/internal/metrics/`: Zero-dependency Prometheus / OpenMetrics v0.0.4 `/metrics` exporter (`MERGERAIL_METRICS_ENABLED`, default `true`, guarded by `metrics.read`).
  - `backend/internal/resolver/`: Phase-2 conflict resolver extension port (`NoopResolver` default).
  - `backend/internal/webhook/`: HMAC-SHA256 Gitea webhook receiver, delivery outcome recorder, & debounced wakeup dispatcher.
  - `backend/internal/handler/`: `generated.StrictServerInterface` implementation mapping DTOs to domain services (`overview`, `analytics`, `queues`, `repos`, `policies`, `events`, `auth`, `access`, `system_update`). Always unwrap `*gin.Context` via `requestContext(ctx)` before passing to `database/sql` transactions/queries so pooled Gin contexts never race with `sql.Rows.awaitDone`.
  - `backend/internal/webui/`: `go:embed` SPA serving built React assets (keep the tracked placeholder `backend/internal/webui/dist/index.html` clean in Git).
- **Frontend (`frontend/`)**: React 19, TypeScript, Vite, Tailwind CSS v4, Radix UI Primitives (`shadcn/ui` architecture), Apache ECharts (`echarts/core` + `SVGRenderer`), TanStack Query, React Router v7, Zustand, Lucide React, Vitest, managed with Bun.
  - Layout mirrors Aruhaia: `src/{app,api,components,modules,stores,locales}`. Keep handwritten API adapters outside `src/api/generated/`.
- **Documentation & Shared-Asset Registries**:
  - Every tracked Markdown document under `docs/` MUST be indexed from [docs/README.md](docs/README.md), and every ADR under `docs/architecture/adr/` from [docs/architecture/adr/README.md](docs/architecture/adr/README.md) (enforced by `checks/docs/validate_docs_indexes.py` and `checks/docs/check_doc_links.py`).
  - Curated reusable primitives live in `registries/frontend-shared-assets.json` and `registries/backend-shared-assets.json` (enforced by `checks/repository/validate_shared_asset_registries.py`); check existing shared assets before introducing new abstractions.

## AI-Native Parity (Hard Invariant)

MergeRail is **AI-native by design**:

- Every new or modified operational `/api/v1/*` HTTP capability MUST be exposed to AI agents via **both** the `mergerail` CLI (`backend/cmd/mergerail`) and `mcpserver` MCP tools (`backend/internal/mcpserver`, shared across stdio and Streamable HTTP transports) in the **same change**, unless the endpoint is genuinely browser/ceremony-only (for example interactive OAuth2 redirects, Passkey/WebAuthn browser ceremonies, or SSE UI push streams) and explicitly documented with a reasoned exemption in the parity manifest.
- Never let HTTP/UI capabilities drift ahead of agent tools. Update `openapi/openapi.yaml`, `backend/internal/handler/`, `backend/internal/railclient/`, `backend/cmd/mergerail/`, and `backend/internal/mcpserver/` together so human operators and AI agents share the exact same operational surface.

## Frontend, Charts & Responsive Rules

Full specification in [docs/observability-and-ui.md](docs/observability-and-ui.md). Preserve these invariants on every UI change:

- **Route Split & Navigation**: `/` is **Dashboard** (`仪表盘` in zh-CN — never `首页仪表盘` or `合并队列仪表盘`); `/queues` is **Live Queues & Completed History** (`?tab=history`, including active Batch card); `/access` is **Access Control** (Users & Roles, Active Sessions, Service API Tokens). Top-left Logo / Brand title ALWAYS navigates to `/`; version pill / `检查更新` is an independent button opening `UpdateDialog`.
- **Dual-Token Client & Capabilities**: Hold Access JWT strictly in memory (`frontend/src/api/client.ts`), coalesce concurrent `401` refreshes through `refreshSessionOnce()`, connect to `GET /api/v1/stream` via `src/api/eventStream.ts` + `useRealtimeStream.ts` (relaxing `useAdaptiveRefetchInterval` fallback polling to `60s` while SSE is connected), and hide mutating controls when `useAuthCapabilities()` reports missing capabilities.
- **Container Runtime**: Runtime image uses `alpine:3.25` + `git` running as exact `nonroot` UID/GID `65532:65532` (never change UID/GID; existing `/data` volumes depend on `65532:65532`).
- **Single Color Authority & Fixed Data-Viz Palette**: `frontend/src/styles/tokens.css` is the sole authority for colors. Never hardcode `#hex`, `rgb()/hsl()`, Tailwind raw color utilities (`text-white`, `bg-slate-*`), or duplicate JS color maps in `src/`. Charts use fixed accent-independent `--app-chart-*` tokens (never overridden by `[data-accent=...]`).
- **Generic Data Tables & Shared Controls**: Never write raw `<table>` in `src/modules/` or native `<select>` / `<input type="checkbox">` anywhere in `src/`. Use `src/components/data/` (`AppListPanel`, `AppListFilterToolbar`, `AppAppliedFilters`, `AppDataTable`, `AppTableColumnSettings`, `useTableColumnSettings`) and `<AppCheckbox />`. Keep `AuthParticleStage` (`three`) strictly `React.lazy`-loaded.
- **Modular ECharts Only**: Use `frontend/src/components/charts/EChart.tsx` (`echarts/core` + `SVGRenderer`) and `useChartPalette.ts` (live CSS variables). Never hand-code SVG charts or use ECharts 6 deprecated `grid.containLabel` (use `grid.outerBoundsMode: 'same'`).
- **Frontend Governance Gate**: Run `cd frontend && bun run check:all` (also invoked by `just check-frontend` and CI): `typecheck`, `lint`, `format:check`, `stylelint`, `deadcode:check`, `dupcode:check`, `theme-tokens:check`, `design-tokens:check`, `governance:check`, `a11y:check`, `skeleton:check`, `scrollbar:check`, `select-layout:check`, `i18n:check`, `boundaries:check`, `file-size:check`, `event-parity:check`, `identifiers:check`, `test`, `build`, `mock-exclusion:check`, and `performance:check`.
- **Scrollbars, Selects & Web-Only i18n**: Lock `html, body, #root` to `overflow: hidden` and use `<AppScrollArea type="hover">` for every scrollable region (no raw `overflow(-x|-y)?-(auto|scroll)`, `.app-scroll`, or `::-webkit-scrollbar`). Every `<AppSelect>` must declare explicit `layout="compact" | "field" | "inline"` with zero unbounded width classes. Use `<AppHoverPopover>` for rich secondary breakdowns instead of crowded inline subtext. CLI (`mergerail`) and MCP (`mcpserver`) responses stay **English-first** for AI agents; only the Web UI localizes using static catalogs plus additive optional `*_key`/`*_params`/`batch_incompatibility_code` fields and `resolveApiErrorMessage(err, t.apiErrors)`. Whenever backend naming/error/user-source/webhook-outcome/runtime-message keys change, update `backend/internal/domain/localized_keys.go` and regenerate `frontend/checks/backend-presentation.json` via `cd backend && go run ./cmd/i18n-snapshot -out ../frontend/checks/backend-presentation.json`.
- **Responsive Breakpoints**: Fixed desktop sidebar activates at `lg:` (`1024px`); `< 1024px` (phones + `768px` tablets) uses the slide-out drawer. Every data table MUST pair with a narrow-viewport card-list fallback (`data-testid="*-mobile-cards"`): `lg:hidden` (`md:grid-cols-2`) for wide tables (`QueueHistoryTable`, `ReposPage`, `AuditLogPage`) and `md:hidden` for `RepoImpactCard`.
- **Anti-Overflow Controls**: `PageHeader` uses split grid `sm:grid-cols-[minmax(0,1fr)_auto]`, `TabsList` wraps (`flex-wrap sm:flex-nowrap`), `AppSelect` enforces left-aligned single-line ellipsis (`text-left min-w-0 [&>span]:truncate`), never put `shrink-0` on wrapping card metadata rows, and keep zero horizontal page overflow across `360px` / `390px` / `768px` / `1440px`.

## Git, Branch & Pull Request Workflow (MUST)

Aligned with `GFramework` repository governance:

- **PR-Only `main` Branch**: Direct pushes, force-pushes, and branch deletions on `main` are blocked by the repository `main` Ruleset (`bypass_actors: []`). Never push commits directly to `main`.
- **Task Branch Startup**: When starting a new task on `main`, first fast-forward local `main` from `origin/main`, then create and switch to a dedicated branch named `<type>/<topic-or-scope>` (for example `feat/batch-bisect`, `fix/oauth-state-cookie`, `chore/repo-workflow-governance`).
- **Conventional Commits Release Semantics**: Use `<type>(<scope>): <summary>` matching release semantics rather than author intent:
  - `feat` → minor release bump (user-facing capability only; never use `feat` for docs/chore/CI changes).
  - `fix`, `perf`, `refactor` → patch release bump.
  - `docs`, `test`, `chore`, `build`, `ci`, `style` → non-releasing maintenance categories.
  - `BREAKING CHANGE` / `!:` → major bump (or minor on `0.x`).
- **Required Merge Gate (`CI Result`)**: Every PR targeting `main` MUST pass the aggregated **`CI Result`** status check (`Governance & Secret Scan`, `Backend`, `Frontend`, `Docker`) against an up-to-date `main` branch (`strict_required_status_checks_policy: true`). Merged PR branches are deleted automatically (`delete_branch_on_merge: true`).
- **PR Review Discipline**: Inspect and resolve all review comments, inline threads, and CI findings with concrete verification evidence before merging.
- **Public Artifact Neutrality**: Keep issues, PRs, commits, and documentation product-neutral and free of secrets, tokens, or private downstream repository internals.

## Validation

- **Repository Governance & Local DevX Entrypoints**:
  - `just check-governance` — unified governance suite (`check_suite.py --group governance`: doc links, docs indexes, shared-asset registries, backend file-size budget, SQL migration immutability, container image vulnerability allowlist schema, and Python governance unit tests).
  - `just check-compose` — validates `deployments/docker-compose.standalone.yml` and `deployments/docker-compose.forge-sidecar.yml` (including `--profile self-update`).
  - `just check-local-plan [--json]` / `just check-local` — bounded working-tree validation planner and runner selecting targeted Go tests, frontend companion tests/lint, and governance checks while reporting explicit coverage gaps and deferred CI gates.
  - `just install-git-hooks [light|standard]` / `just check-git-hooks` — opt-in dual-profile Git hooks (`.githooks-light` default; `.githooks-standard` adds staged `gofmt` and frontend ESLint).
  - Container image security gate: `checks/repository/check_image_security.py` enforces `deployments/security/image-vulnerability-allowlist.json` (reviewed, expiring `HIGH`-only exceptions; fails closed on `CRITICAL`, secrets, or scanner errors) on PR `server`/`updater` builds and scheduled GHCR scans.
- Run `just check` (`go vet`, `go test -race ./...`, frontend `typecheck` + `test` + `build`, static Go binary build), `cd backend && golangci-lint run ./...`, `bun install --frozen-lockfile`, and `just check-api-generated` before committing.
- After `just check` / `just build-web`, restore the tracked placeholder `git checkout -- backend/internal/webui/dist/index.html` before staging so hashed Vite output never leaks into Git history.
- Never log, echo, or commit PATs, webhook secrets, or admin tokens.
- **Deterministic E2E (`just check-e2e-smoke`)**: The Playwright suite runs with `reducedMotion: 'reduce'` and must gate Axe / layout assertions on `waitForUiSettled` (route `h1` visible, zero `[data-slot="skeleton"]`, finite animations finished) rather than fixed `waitForTimeout` sleeps; fixed sleeps race CSS fade-ins on slow CI runners and produce false contrast violations. Keep `data-slot="skeleton"` on `Skeleton` so the settle check can see loading placeholders.
