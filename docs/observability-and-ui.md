# Observability, Dashboard & Responsive UI Contract

This document is the authoritative design and operational reference for `mergerail` telemetry, Prometheus `/metrics`, Apache ECharts analytics, and mobile/tablet responsive behavior. Future UI or observability changes must preserve these invariants.

---

## 1. Prometheus / OpenMetrics (`GET /metrics`)

`mergerail` exposes a zero-dependency OpenMetrics v0.0.4 endpoint (`text/plain; version=0.0.4; charset=utf-8`) implemented in `backend/internal/metrics/prometheus.go`.

- **Toggle**: Controlled by `MERGERAIL_METRICS_ENABLED` (default `true`; returns `404` when `false`).
- **Authentication**: Protected by the standard Dual-Token / RBAC authentication layer (`metrics.read` capability required). Recommended for Prometheus: mint a revocable `mrk_...` Service API Token scoped exclusively to `["metrics.read"]` under `/access` (backward-compatible `Bearer <MERGERAIL_ADMIN_TOKEN>` also remains supported).
- **Zero-HTTP Read Invariant**: `/metrics` and `/api/v1/analytics` MUST evaluate repository policy via `policy.Manager.EffectiveLocal(...)` (SQLite + in-memory cache only) and never trigger outbound Gitea HTTP calls.
- **Scrape Caching**: `/metrics` caches rendered exposition bytes for 5 seconds so rapid/concurrent Prometheus scrapes do not contend on single-connection SQLite.

### Exported Metrics

| Metric | Type | Labels | Description |
| :--- | :--- | :--- | :--- |
| `mergerail_info` | gauge | `version`, `forge_type`, `bot_login` | Build version, forge type, and resolved bot identity (`1`) |
| `mergerail_uptime_seconds` | gauge | — | Process uptime in seconds |
| `mergerail_engine_enabled` | gauge | — | Global scheduling switch (`1` enabled, `0` disabled) |
| `mergerail_engine_dry_run` | gauge | — | Global dry-run flag (`1` dry-run, `0` live) |
| `mergerail_active_heads` | gauge | — | Active head PR count across all repositories |
| `mergerail_queued_items` | gauge | — | Waiting PR count across all repositories |
| `mergerail_managed_repos` | gauge | — | Discovered repositories allowed by allowlist/denylist |
| `mergerail_paused_repos` | gauge | — | Managed repositories currently paused |
| `mergerail_unprotected_repos` | gauge | — | Managed repositories missing default branch protection (passively observed) |
| `mergerail_pool_max_active` | gauge | `pool` | Configured `max_active` concurrency cap per runner pool |
| `mergerail_pool_active` | gauge | `pool` | Active repository branches in each pool, including batches under construction |
| `mergerail_pool_queued` | gauge | `pool` | Queued PRs waiting behind each pool |
| `mergerail_events_total` | gauge | `kind` | Retained queue state transition event count by kind in SQLite (`enqueued`, `branch_updated`, `merged`, `merge_reconciled`, `merged_externally`, `ejected`, `removed`, `superseded_main_ci_cancelled`, `queued_pr_ci_cancelled`, `candidate_ci_cancelled`, `batch_created`, `batch_merged`, `batch_fallback`, `batch_aborted`, etc.) |
| `mergerail_active_batches` | gauge | — | Active speculative batches currently in `BUILDING` / `WAITING_CI` / `MERGING` |
| `mergerail_repo_events_total` | gauge | `repo`, `kind` | Retained key queue event count per repository in SQLite (including `merge_reconciled`) |
| `mergerail_ejected_by_category_total` | gauge | `category` | Retained ejected PR count by structured root-cause category aggregated via SQL `GROUP BY` (`ci_failed`, `conflict`, `ci_timeout`, `ci_missing`, `active_push`, `manual`, `update_failed`, `merge_rejected`, `other`) |
| `mergerail_webhook_deliveries_total` | gauge | `outcome` | Recorded webhook deliveries over the 30-day rolling retention window (`accepted`, `ignored`, `invalid_signature`, `bad_request`) |
| `mergerail_lead_time_seconds_avg` | gauge | — | Average end-to-end merge lead time in seconds (30d window, emitted when samples > 0) |
| `mergerail_lead_time_seconds_p50` | gauge | — | Median (P50) end-to-end merge lead time in seconds (30d window, emitted when samples > 0) |
| `mergerail_wait_time_seconds_avg` | gauge | — | Average queue wait time before promotion in seconds (30d window, emitted when samples > 0) |
| `mergerail_ci_time_seconds_avg` | gauge | — | Average CI verification time in seconds (30d window, emitted when samples > 0) |
| `mergerail_sqlite_db_bytes` | gauge | — | Current SQLite main database file size in bytes |
| `mergerail_sqlite_wal_bytes` | gauge | — | Current SQLite WAL file size in bytes |
| `mergerail_sse_subscribers` | gauge | — | Current active SSE stream subscriber count |
| `mergerail_go_goroutines` | gauge | — | Current Go goroutine count |
| `mergerail_go_mem_alloc_bytes` | gauge | — | Allocated Go heap bytes |

### Prometheus Scrape Example

```yaml
scrape_configs:
  - job_name: mergerail
    scrape_interval: 30s
    metrics_path: /metrics
    authorization:
      type: Bearer
      credentials: "<MERGERAIL_ADMIN_TOKEN>"
    static_configs:
      - targets: ["mergerail:8090"]
```

---

## 2. Analytics & Operational APIs

All `/api/v1/*` routes are defined in `openapi/openapi.yaml`:

- `GET /api/v1/analytics?window=24h|7d|30d|all&repo=&tz_offset_min=0`
  - Returns value KPIs (`merged_by_queue`, `merged_externally`, `automation_rate`, `branch_updates`, `ejected_total`, `merge_success_rate`, `cancelled_main_ci`, `batches_created`, `batches_merged`, `batches_fallback`, `batches_aborted`, `prs_merged_in_batches`, `batch_ci_runs_saved`, `automated_actions`, `avg_lead_time_sec`, `p50_lead_time_sec`, `avg_wait_time_sec`, `avg_ci_time_sec`), time-bucketed throughput series, per-repository leaderboard, ejection root-cause breakdown, webhook health stats, and runtime pulse.
- `GET /api/v1/queues/history?repo=&state=&limit=20&offset=0`
  - Paginated completed queue items (`MERGED`, `EJECTED`, `REMOVED`) with per-stage timing (`lead_time_sec`, `wait_time_sec`, `ci_time_sec`), `branch_update_count`, `batch_id`, `eject_category`, and `merged_by_queue`.
- `GET /api/v1/queues/{owner}/{repo}/items/{pr}/diagnostics?attempt_id=…`
  - Reads one attempt under the existing `queues.read` capability. It defaults to the current attempt, or the latest terminal attempt when the PR is no longer queued. Queue History supplies an exact attempt ID so a later retry does not change the displayed result.
  - Returns a stable reason and suggested next step, with an observation timestamp and a start only when known. Dependency evidence lists the dependencies recorded for the attempt. Pool pressure comes from a single SQLite read of active repository branches, including batches under construction. Missing, expired or mismatched CI evidence yields `unknown`. An active CI observation is valid for up to two configured active reconciliation intervals, with a minimum of 30 seconds.
  - PR and candidate write intents remain visible until reconciled. Evidence includes safe CI links and recorded stage events. The endpoint performs local reads and does not re-run checks or submit actions.
  - `mergerail queues diagnose --json <owner/repo> <pr>` and the MCP tool `mq_get_queue_item_diagnostics` return the same result. Use `--attempt-id` in the CLI or `attempt_id` in MCP to select a historical attempt.
- `POST /api/v1/queues/reconcile-all`
  - Triggers an immediate asynchronous reconciliation pass across all eligible repositories.
- `POST /api/v1/queues/{owner}/{repo}/items/{pr}/retry`
  - Re-enrolls an ejected PR back into the queue (clears `merge-queue:failed` / adds queue label as appropriate); returns `409 Conflict` if the PR is already queued or no longer open.
- `GET /api/v1/stream` (Server-Sent Events, `text/event-stream; charset=utf-8`)
  - Authenticated invalidation stream (`Authorization: Bearer` only, R1 per-topic capability filtering across `overview`, `queues`, `events`, `audit` (`users.manage` only), `analytics`, `repos`, `policies`, `settings`, `access`, `update`) emitting `connected`, 120ms-coalesced `invalidate` (`{topics, ts}`), and 25s `heartbeat` frames.
  - The frontend connects via native `fetch` + `ReadableStream` (`frontend/src/api/eventStream.ts` + `useRealtimeStream.ts`), debounces TanStack Query invalidations over 150ms, surfaces interactive live connection state in the global `AppShell` header via `<RealtimeStatusBadge />` (clicking when degraded triggers immediate reconnect + active query catch-up), relaxes fallback polling (`useAdaptiveRefetchInterval`) to `60s` while connected, and automatically falls back to standard polling intervals (`5s`–`10s`) when disconnected or unavailable.

---

## 3. Dashboard Information Architecture & ECharts Conventions

### Route & Navigation Conventions
- **`/` (`仪表盘` / `Dashboard`)**: Answers *"What value is the merge queue delivering right now?"* — 8-KPI Bento impact summary (including saved queued-PR CI & superseded main CI), ECharts throughput trend, ECharts ejection root-cause donut, per-repo leaderboard, compact active-queue snapshot, and engine/webhook pulse. Note: in zh-CN, always label the primary nav item and heading **`仪表盘`** (never `首页仪表盘` or `合并队列仪表盘`).
- **Top-Left Brand vs. Check Updates Separation**: Clicking the Logo or `MergeRail` brand title ALWAYS navigates to `/` (expanded sidebar, collapsed sidebar, header breadcrumb, and mobile drawer). The version pill / `检查更新` trigger is a separate `<button>` that opens `UpdateDialog` (with a dedicated update icon button in the collapsed sidebar footer).
- **`/queues` (Live Queues & Completed History)**: Operational workbench with two URL-synced tabs (`Live Queues` and `?tab=history` Completed History), multi-slot active speculative **Batch / Train cards** (`Train #pos`, member PRs, batch PR link, and Abort-to-Serial button), `Batch #N` history badges, live stage elapsed timers, repo-averaged ETA estimates, and one-click retry for ejected PRs. Open **Queue details** from a live PR, a batch member, or a history row to inspect its recorded blocker, evidence, and available next step.
- **`/repos` (Repository Diagnostics)**: Displays Branch Protection status and **Batch Readiness** badges (`FF-Only`, `Manual Merge`, `Approvals=0`) with one-click **Enable Batch Prerequisites**.
- **`/policies` (Dynamic Policies & Pools)**: Global defaults (including `speculative_depth` and collapsible **Advanced Policy Settings** for queue/failed/paused labels, priority weights, explicit required checks, active push retries, and hot-reloadable `pr_status_comment_enabled`), Runner Pools, and per-repository overrides (`ci_timeout_min`, `update_style`, `delete_branch_after_merge`, `batch_max_size`, `speculative_depth`, and tri-state `pr_status_comment_enabled`).
- **`/events` (Queue State Transitions, `events.read`)**: Pure merge-queue state transition log (`audit_events`) covering enrollments, branch updates, CI verdicts, merges, reconciliations, speculative batches, and ejections, with repo substring/exact filtering and zero `_system` or security audit noise.
- **`/access` (Access Control)**: Capability-aware 4-tab management console (`users`, `sessions`, `passkeys`, `tokens`) backed by live 3-table RBAC (`GET /api/v1/roles`, `GET /api/v1/permissions`). Top role cards act as interactive role-filter toggles displaying live `user_count` badges; role filter & inline assignment selects populate dynamically from built-in and custom roles; and the `PageHeader` **Permission Matrix** button opens `RolePermissionsDialog` for both admins and non-admins (with in-dialog create/edit/delete custom role controls for `users.manage` while protecting system role slugs and built-in `admin`'s `users.manage` capability). Viewer accounts see a read-only banner and mutating buttons are hidden.
- **`/audit` (Security & Operations Audit, admin only)**: Guarded strictly by `users.manage` (`GET /api/v1/audit-logs`), backed by the append-only `security_audit_logs` table (`trg_sec_audit_no_update`) with category/action/result/search filtering, copyable Request IDs, expandable structured metadata, and isolated `audit` SSE live updates.
- **`/settings` (System Settings, admin only)**: Guarded by `users.manage`, structured as an Aruhaia 2-pane workspace with URL-synced `?section=diagnostics|security|maintenance|updates` (responsive wrapping pills on mobile/tablet). Covers read-only integration endpoints & live **Probe Forge** action, live session/OAuth2/WebAuthn defaults, live `slog.LevelVar` log level + retention days (webhooks, queue events, and security audits) + on-demand `VACUUM INTO` SQLite backup, and update channel + HMAC-SHA256 outbound webhook notifications with live **Send Test Notification**.

### Apache ECharts Rules
- Always use **Apache ECharts (`echarts/core`)** with modular on-demand imports and `SVGRenderer` via `frontend/src/components/charts/EChart.tsx` and `frontend/src/components/charts/useChartPalette.ts`.
- Never hand-code raw SVG charts or import the full monolithic `echarts` bundle.
- Read colors dynamically from CSS variables (`--app-border`, `--app-fg-muted`, `--app-surface-raised`, etc.) and use the fixed accent-independent data-viz tokens (`--app-chart-merged`, `--app-chart-updates`, `--app-chart-ejected`, `--app-chart-saved-ci`, `--app-chart-timeout`, `--app-chart-missing`, `--app-chart-push`, `--app-chart-rejected`, `--app-chart-neutral`) so series colors never collide with theme accents across Light/Dark × 4 accent presets (*Cobalt*, *Sakura*, *Astral*, *Emerald*).
- Never use ECharts 6 deprecated `grid.containLabel: true`; use `grid: { ..., outerBoundsMode: 'same' }` instead.
- Observe container width (`ResizeObserver` / `onWidthChange`) and switch to compact mobile layout (`< 480px`: shorter height, wrapping left-aligned legend, adjusted grid top) so legends and axes never collide.

---

## 4. Responsive Breakpoint & Layout Contract

The React console follows the Aruhaia responsive design system so phone (`360px` / `390px`), tablet (`768px`), and desktop (`1440px`) viewports remain clean and overflow-free.

### Viewport Tiers
| Tier | Width | Navigation | Data Presentation |
| :--- | :--- | :--- | :--- |
| **Mobile** | `< 768px` (`< md`) | Clean top bar (Brand + Page Title on left; max 3 right controls on `< sm`: `RealtimeStatusBadge`, quick-jump search, `UserAccountMenu`) + persistent frosted 5-slot App Bottom Tab Bar (`AppShellMobileBottomNav`: Dashboard, Queues with live badge, Repos, Events, More) + compact content-fit "More" Bottom Sheet (`AppShellMoreSheet` with 2-col overflow governance tiles, `< sm`-only inline theme/accent/locale preferences, and single-row bot status + update trigger) | Stacked toolbars, 2-col KPI Bento, single-column mobile card lists (`md:grid-cols-2` where space permits) |
| **Tablet** | `768px – 1023px` (`md`–`lg`) | Persistent `72px` left icon-rail (`aside`) + header overlay expand trigger opening navigation-only `AppShellMobileDrawer` (no duplicate header preferences or bot card) | 2-column card grids for wide tables (`QueueHistoryTable`, `ReposPage`, `AuditLogPage`); compact 5-col table on `RepoImpactCard` |
| **Desktop** | `>= 1024px` (`lg+`) | Collapsible left sidebar (`248px` / `72px`) + default-ON `WorkspaceTabBar` (`data-testid="workspace-tab-bar"`, toggleable in Personalization / `AppearanceMenu`) + `@container/main` & `@container/card` container queries | Full multi-column tables + 4×2 KPI Bento + 12-col asymmetric chart grid |

### Mandatory Generic Data Table (`src/components/data/`) & Table-to-Card Fallbacks
All business module tables MUST use the shared generic data table primitives in `frontend/src/components/data/` (`AppListPanel`, `AppListFilterToolbar`, `AppAppliedFilters`, `AppDataTable`, `AppTableColumnSettings`, `useTableColumnSettings`) rather than hand-written `<table>` elements in `src/modules/`. Each `AppDataTable` pairs its desktop `<table>` with a structured narrow-viewport card list tagged with `data-testid="*-mobile-cards"` and persisted column visibility/order (`mergerail.table-columns.v1.<tableId>`):
- `RepoImpactCard`: `md:hidden` (`data-testid="repo-impact-mobile-cards"`) / `hidden md:block`
- `QueueHistoryTable`: `lg:hidden grid grid-cols-1 md:grid-cols-2` (`data-testid="queue-history-mobile-cards"`) / `hidden lg:block`
- `ReposPage`: `lg:hidden grid grid-cols-1 md:grid-cols-2` (`data-testid="repos-mobile-cards"`) / `hidden lg:block`
- `AuditLogPage`: `lg:hidden grid grid-cols-1 md:grid-cols-2` (`data-testid="audit-events-mobile-cards"`) / `hidden lg:block`
- `SecurityAuditPage`: `lg:hidden grid grid-cols-1 md:grid-cols-2` (`data-testid="security-audit-mobile-cards"`) / `hidden lg:block`
- `AccessUsersTab`: `lg:hidden grid grid-cols-1 md:grid-cols-2` (`data-testid="access-users-mobile-cards"`) / `hidden lg:block` for Users

### Shared Control & Navigation Invariants
1. **`BrandMark`, Single Color Authority & Zero-Flicker Static Themed Favicons**: Never reference static `/logo.png` or duplicate JS color maps (`FAVICON_PALETTE`, `LIGHT_FALLBACK`, `ACCENT_SWATCHES`). `frontend/src/styles/tokens.css` is the single color authority. `BrandMark` and the 8 static themed SVG favicons (`frontend/public/favicons/{light,dark}-{cobalt,sakura,astral,emerald}.svg`, regenerated via `cd frontend && bun run brand:export`) share `brandMarkGeometry.ts` (Precision Switch Rail 40×40 geometric grid with aligned 58%/42% sRGB gradient blend). `index.html` synchronously injects a single `<link id="app-favicon" rel="icon" type="image/svg+xml">` from `localStorage` without any competing `rel="alternate icon"` PNG, and `uiStore.ts` switches that single HTTP-cacheable SVG URL on appearance changes so Chromium never flashes the default icon on `history.pushState`. `AppShell` and `AuthGate` keep `document.title` synchronized with the active page and locale.
2. **Lazy Three.js Login Motion (`AuthGate` + `AuthParticleStage`)**: `AuthParticleStage.tsx` (Three.js directional micro-capsule particle field with cursor spring follow and 2.4s idle auto-homing onto the frosted glass login card) MUST remain strictly `React.lazy`-loaded so `three` contributes 0 bytes to the authenticated main entry bundle.
3. **Account, Appearance & Locale Menus**: Header authentication uses `UserAccountMenu`, theme/accent switching uses shared `AppearanceMenu` (`--app-swatch-*` tokens, reused on both `AppShell` and `AuthGate`), and language switching uses `LocaleMenu` keeping `document.documentElement.lang` synchronized.
4. **`AppPagination` & `AppCheckbox`**: All paginated tables MUST use `AppDataTable` / `AppPagination`. All checkboxes MUST use `<AppCheckbox />` (never raw `<input type="checkbox">`). Ad-hoc `prevPage`/`nextPage` bars are forbidden.
5. **Centralized Locale Date/Time & Number Formatting**: Use `formatDateTime`, `formatDateOnly`, `formatTimeOnly`, `formatNumber`, and 2-argument `formatRelativeTime(iso, locale)` from `frontend/src/lib/utils.ts`. Never call bare `.toLocaleString()` / `.toLocaleDateString()` / `.toLocaleTimeString()` or `new Intl.DateTimeFormat()` in components/modules.
6. **`PageHeader`**: Split grid `grid-cols-1 sm:grid-cols-[minmax(0,1fr)_auto]` so titles and action rows never force horizontal scroll.
7. **`TabsList`**: Use `flex-wrap sm:flex-nowrap` so multi-tab headers never clip the last tab on `360px` screens. Sync multi-tab workbenches (`/queues`, `/policies`, `/access`) with URL `?tab=...` query parameters.
8. **`AppSelect`**: Requires explicit `layout` (`"compact" | "field" | "inline"`) backed by `--app-select-compact-w`, `--app-select-field-max-w`, and `--app-select-inline-w` tokens in `tokens.css` (no unbounded `w-full` / `flex-1` stretches). Trigger enforces `text-left min-w-0 [&>span]:truncate [&>span]:text-left [&>span]:min-w-0`; popup width is capped to `max-w-[min(28rem,calc(100vw-2rem))]`. Never use native `<select>`.
9. **Unified Scroll Areas (`<AppScrollArea>`)**: `src/index.css` locks `html, body, #root { block-size: 100%; overflow: hidden; }` to eliminate dual native/styled scrollbars. All scrollable pages, sidebars, dialogs, tables, lists, and code blocks MUST use `<AppScrollArea type="hover">` (`src/components/ui/scroll-area.tsx`, styled via `--app-scrollbar-size`, `--app-scrollbar-thumb`, and `--app-scrollbar-thumb-hover` tokens). Never use raw `overflow(-x|-y)?-(auto|scroll)`, `.app-scroll`, `::-webkit-scrollbar*`, or `window.scroll*`.
10. **Progressive Disclosure (`<AppHoverPopover>`)**: Rich secondary details (such as the 8 Dashboard KPI breakdowns in `PlatformImpactCard.tsx` and the 4-preset comparison in `NamingPolicySection.tsx`) live inside WCAG 1.4.13 hover/focus/click popovers (`src/components/ui/hover-popover.tsx`) instead of crowded inline subtext or native `title` attributes.
11. **Web-Only Localization (English-First CLI & MCP)**: CLI (`mergerail`) and MCP (`mcpserver`) responses MUST remain English-first for AI agents. Only the Web UI localizes, using static catalogs (`src/locales/{zh-CN,en}.ts`, `src/locales/namingPresentation.ts`) plus additive optional `*_key` / `*_params` / `batch_incompatibility_code` runtime fields persisted by SQLite migration `014_localized_message_keys.sql` and resolved via `src/locales/runtimeMessages.ts` (`src/locales/runtime/{zh-CN,en}.ts`). Toast errors must go through `resolveApiErrorMessage(err, t.apiErrors)`. Two-way parity between Go domain authorities and Web UI catalogs is enforced by `backend/cmd/i18n-snapshot` ↔ `frontend/checks/backend-presentation.json` ↔ `i18n:check`.
12. **Wrapping metadata rows**: Never put `shrink-0` on flex containers that hold timestamps, CI summaries, or action links inside cards; use `min-w-0 max-w-full flex-wrap`.
13. **`StateStepper`**: Hide horizontal connector lines below `sm:` (`hidden sm:inline-block`) so wrapped pills never show dangling dashes.
14. **Zero Overflow Gate**: `document.documentElement.scrollWidth <= window.innerWidth + 1`, `document.documentElement.scrollHeight <= window.innerHeight + 1`, `getComputedStyle(html/body).overflowY === 'hidden'`, and `main.scrollWidth <= main.clientWidth + 2` across `360×800`, `390×844`, `768×1024`, `1024×768`, and `1440×900` on all 8 routes.

---

## 5. Static Frontend Governance Matrix

`cd frontend && bun run check:all` (wired into `just check-frontend`, CI `frontend`, and `publish.yml`) enforces the full Aruhaia-grade governance matrix on every PR:

1. **TypeScript & Static Linters**: `typecheck` (`tsc -b`), `lint` (ESLint 9 flat config + `react-hooks` + `@typescript-eslint`, `--max-warnings=0`), `stylelint` (`stylelint-config-standard` on `src/**/*.css`), and `deadcode:check` (`knip`).
2. **Theme Token Governance (`theme-tokens:check`)**: AST-parses `src/styles/tokens.css` via `css-tree` to verify Light/Dark required tokens, complete 4-accent overrides, **zero `--app-chart-*` overrides inside `[data-accent=...]`**, and zero undefined `var(--app-*)` references across `src/`.
3. **Design Token Governance (`design-tokens:check`)**: Enforces single color authority — forbids raw `#hex`, `rgb()/rgba()/hsl()/oklch()`, Tailwind raw color utilities (`text-white`, `bg-slate-*`, etc.), and duplicate JS color maps outside `src/styles/tokens.css`.
4. **UI & A11y Governance (`governance:check`, 15 rules)**: Enforces `i18n-key-parity`, `datetime-locale-helper`, `no-static-logo-img`, `no-native-select`, `no-native-controls`, `no-native-dialogs`, `no-hardcoded-a11y-or-toast`, `no-raw-table-in-modules`, `table-mobile-fallback`, `shared-pagination-only`, `no-raw-hex-in-modules`, `document-lang-sync`, `no-explicit-any`, `a11y-button-img-guard`, and `no-direct-fetch-in-modules`.
5. **Scrollbar, Select Layout & i18n Governance (`scrollbar:check`, `select-layout:check`, `i18n:check`)**:
   - `scrollbar:check`: Verifies root `overflow: hidden` lock in `src/index.css` and forbids raw `overflow(-x|-y)?-(auto|scroll)`, `.app-scroll`, `::-webkit-scrollbar*`, and `window.scroll*` / `document.scrollingElement` outside `src/components/ui/scroll-area.tsx`.
   - `select-layout:check`: TSX AST gate requiring explicit `layout="compact" | "field" | "inline"` on every `<AppSelect>` and forbidding unbounded width classes (`w-full`, `max-w-none`, `max-w-full`, `flex-1`, `grow`, `basis-full`) or `width: 100%` inline styles.
   - `i18n:check`: Enforces catalog key/placeholder parity, locale script purity (`zh-CN` vs `en` with minimal brand/protocol allowlist), no inline `{ en, 'zh-CN' }` maps, no raw `showToast('error', e.message)`, no hardcoded JSX prose, and **100% 2-way parity** against `frontend/checks/backend-presentation.json` (regenerate via `cd backend && go run ./cmd/i18n-snapshot -out ../frontend/checks/backend-presentation.json`).
6. **Module Boundaries (`boundaries:check`)**: Enforces clean DAG (`components/ui` & `components/data` cannot import `modules/*` or `api/*`; `lib/*` cannot import `modules/*`; `three` / `AuthParticleStage` may only load lazily).
7. **File Size Ratchet (`file-size:check`)**: Enforces a 450-line cap on new `.ts`/`.tsx` files with a monotonic ratchet baseline (`checks/file-size-baseline.json`) for existing large pages.
8. **Bundle Performance Budget (`performance:check`)**: Audits `dist/.vite/manifest.json` gzip sizes and asserts `three` / `WebGLRenderer` never leaks into the authenticated main entry closure.
