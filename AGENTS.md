# AGENTS.md

Contributor and AI agent guide for `gitea-merge-queue` (aligned with the Aruhaia full-stack architecture, adapted for Go + React `shadcn/ui`).

## Architecture Boundaries

- **OpenAPI (`openapi/openapi.yaml`)**: Single source of truth for `/api/v1/*` HTTP contracts. Run `just generate-api` to regenerate both Go strict handlers (`backend/internal/api/generated/api.gen.go`) and TypeScript types (`frontend/src/api/generated/schema.d.ts`). Never hand-edit generated files.
- **Backend (`backend/`)**: Go 1.26, Gin (`gin.New()`, `ContextWithFallback = true`), pure-Go SQLite (`modernc.org/sqlite`) with WAL mode and forward-only migrations.
  - `backend/cmd/mergequeue/`: process entry (`main.go`) and explicit constructor assembly (`assemble_*.go`). Zero `init()` side effects.
  - `backend/internal/api/generated/`: `oapi-codegen` strict server interface & wire DTOs.
  - `backend/internal/requestid/` & `backend/internal/httpresponse/`: canonical UUIDv7 request IDs, structured JSON `RequestLog`, panic `Recovery`, and safe error envelope.
  - `backend/internal/router/`: Gin router wiring strict API handlers, raw `POST /webhook` (preserving raw bytes for HMAC-SHA256 verification), auth-guarded `GET /metrics`, auth middleware, and embedded SPA fallback.
  - `backend/internal/domain/`: pure domain models, state machine enums, structured `EjectCategory` classification, stage timing helpers (`LeadTimeSec`/`WaitTimeSec`/`CITimeSec`), sentinel errors, policy merging & validation. Must not import Gin, generated DTOs, or SQL drivers.
  - `backend/internal/forge/`: Forge provider port (`Client`) and Gitea REST v1 adapter (`forge/gitea`).
  - `backend/internal/store/`: Persistence port (`Store`) and pure-Go SQLite adapter (`store/sqlite`, forward-only migrations `001_init.sql` & `002_metrics_and_telemetry.sql`, 30-day rolling `webhook_deliveries` retention).
  - `backend/internal/policy/`: Dynamic runtime policy manager (Global + Runner Pools + Per-Repo Overrides + optional `.gitea/merge-queue.toml`). Hot read paths (`/api/v1/analytics`, `/metrics`) MUST call `EffectiveLocal(...)` to guarantee zero outbound Gitea HTTP calls.
  - `backend/internal/scheduler/`: Serial + Runner-Pool-throttled merge queue engine, dual-source CI check evaluator, `Depends-On` parser, superseded `main` CI canceller, background reconciler, stage telemetry & `ManualRetry`.
  - `backend/internal/metrics/`: Zero-dependency Prometheus / OpenMetrics v0.0.4 `/metrics` exporter (`MQ_METRICS_ENABLED`, default `true`).
  - `backend/internal/resolver/`: Phase-2 conflict resolver extension port (`NoopResolver` default).
  - `backend/internal/webhook/`: HMAC-SHA256 Gitea webhook receiver, delivery outcome recorder, & debounced wakeup dispatcher.
  - `backend/internal/handler/`: `generated.StrictServerInterface` implementation mapping DTOs to domain services (`overview`, `analytics`, `queues`, `repos`, `policies`, `events`, `auth`, `system_update`).
  - `backend/internal/webui/`: `go:embed` SPA serving built React assets (keep the tracked placeholder `backend/internal/webui/dist/index.html` clean in Git).
- **Frontend (`frontend/`)**: React 19, TypeScript, Vite, Tailwind CSS v4, Radix UI Primitives (`shadcn/ui` architecture), Apache ECharts (`echarts/core` + `SVGRenderer`), TanStack Query, React Router v7, Zustand, Lucide React, Vitest, managed with Bun.
  - Layout mirrors Aruhaia: `src/{app,api,components,modules,stores,locales}`. Keep handwritten API adapters outside `src/api/generated/`.

## Frontend, Charts & Responsive Rules

Full specification in [docs/observability-and-ui.md](docs/observability-and-ui.md). Preserve these invariants on every UI change:

- **Route Split**: `/` is **Dashboard Overview** (value KPIs, trends, repo impact, ejection breakdown, compact active queue snapshot, engine pulse); `/queues` is **Live Queues & Completed History** (`?tab=history`).
- **Modular ECharts Only**: Use `frontend/src/components/charts/EChart.tsx` (`echarts/core` + `SVGRenderer`) and `useChartPalette.ts` (CSS-variable colors for Light/Dark + 4 accents). Never hand-code SVG charts or use ECharts 6 deprecated `grid.containLabel` (use `grid.outerBoundsMode: 'same'`).
- **Responsive Breakpoints**: Fixed desktop sidebar activates at `lg:` (`1024px`); `< 1024px` (phones + `768px` tablets) uses the slide-out drawer. Every data table MUST pair with a narrow-viewport card-list fallback (`data-testid="*-mobile-cards"`): `lg:hidden` (`md:grid-cols-2`) for wide tables (`QueueHistoryTable`, `ReposPage`, `AuditLogPage`) and `md:hidden` for `RepoImpactCard`.
- **Anti-Overflow Controls**: `PageHeader` uses split grid `sm:grid-cols-[minmax(0,1fr)_auto]`, `TabsList` wraps (`flex-wrap sm:flex-nowrap`), `AppSelect` enforces left-aligned single-line ellipsis (`text-left min-w-0 [&>span]:truncate`), never put `shrink-0` on wrapping card metadata rows, and keep zero horizontal page overflow across `360px` / `390px` / `768px` / `1440px`.

## Validation

- Run `just check` (`go vet`, `go test -race ./...`, frontend `typecheck` + `test` + `build`, static Go binary build), `cd backend && golangci-lint run ./...`, `bun install --frozen-lockfile`, and `just check-api-generated` before committing.
- After `just check` / `just build-web`, restore the tracked placeholder `git checkout -- backend/internal/webui/dist/index.html` before staging so hashed Vite output never leaks into Git history.
- Never log, echo, or commit PATs, webhook secrets, or admin tokens.
