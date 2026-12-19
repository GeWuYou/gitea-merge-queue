# Observability, Dashboard & Responsive UI Contract

This document is the authoritative design and operational reference for `mergerail` telemetry, Prometheus `/metrics`, Apache ECharts analytics, and mobile/tablet responsive behavior. Future UI or observability changes must preserve these invariants.

---

## 1. Prometheus / OpenMetrics (`GET /metrics`)

`mergerail` exposes a zero-dependency OpenMetrics v0.0.4 endpoint (`text/plain; version=0.0.4; charset=utf-8`) implemented in `backend/internal/metrics/prometheus.go`.

- **Toggle**: Controlled by `MERGERAIL_METRICS_ENABLED` (default `true`; returns `404` when `false`).
- **Authentication**: Protected by the standard Dual-Token / RBAC authentication layer (`metrics.read` capability required). Recommended for Prometheus: mint a revocable `mrk_...` Service API Token scoped exclusively to `["metrics.read"]` under `/access` (backward-compatible `Bearer <MERGERAIL_ADMIN_TOKEN>` also remains supported).
- **Zero-HTTP Read Invariant**: `/metrics` and `/api/v1/analytics` MUST evaluate repository policy via `policy.Manager.EffectiveLocal(...)` (SQLite + in-memory cache only) and never trigger outbound Gitea HTTP calls.

### Exported Metrics

| Metric | Type | Labels | Description |
| :--- | :--- | :--- | :--- |
| `mergerail_info` | gauge | `version`, `bot_login` | Build version and resolved Gitea bot identity (`1`) |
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
| `mergerail_events_total` | counter | `kind` | Cumulative audit events by kind (`enqueued`, `branch_updated`, `merged`, `merged_externally`, `ejected`, `removed`, `superseded_main_ci_cancelled`, `queued_pr_ci_cancelled`, `batch_created`, `batch_merged`, `batch_fallback`, `batch_aborted`, etc.) |
| `mergerail_active_batches` | gauge | — | Active speculative batches currently in `BUILDING` / `WAITING_CI` / `MERGING` |
| `mergerail_repo_events_total` | counter | `repo`, `kind` | Cumulative key queue events per repository |
| `mergerail_ejected_by_category_total` | counter | `category` | Cumulative ejected PRs by structured root-cause category (`ci_failed`, `conflict`, `ci_timeout`, `ci_missing`, `active_push`, `manual`, `update_failed`, `merge_rejected`, `other`) |
| `mergerail_webhook_deliveries_total` | counter | `outcome` | Recorded webhook deliveries over the 30-day rolling retention window (`accepted`, `ignored`, `invalid_signature`, `bad_request`) |
| `mergerail_lead_time_seconds_avg` | gauge | — | Average end-to-end merge lead time in seconds (30d window, emitted when samples > 0) |
| `mergerail_lead_time_seconds_p50` | gauge | — | Median (P50) end-to-end merge lead time in seconds (30d window, emitted when samples > 0) |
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
  - Returns value KPIs (`merged_by_queue`, `merged_externally`, `automation_rate`, `branch_updates`, `ejected_total`, `merge_success_rate`, `cancelled_main_ci`, `automated_actions`, `avg_lead_time_sec`, `p50_lead_time_sec`, `avg_wait_time_sec`, `avg_ci_time_sec`), time-bucketed throughput series, per-repository leaderboard, ejection root-cause breakdown, webhook health stats, and runtime pulse.
- `GET /api/v1/queues/history?repo=&state=&limit=20&offset=0`
  - Paginated completed queue items (`MERGED`, `EJECTED`, `REMOVED`) with per-stage timing (`lead_time_sec`, `wait_time_sec`, `ci_time_sec`), `branch_update_count`, `eject_category`, and `merged_by_queue`.
- `GET /api/v1/queues/{owner}/{repo}/items/{pr}/diagnostics?attempt_id=…`
  - Reads one attempt under the existing `queues.read` capability. It defaults to the current attempt, or the latest terminal attempt when the PR is no longer queued. Queue History supplies an exact attempt ID so a later retry does not change the displayed result.
  - Returns a stable reason and suggested next step, with an observation timestamp and a start only when known. Dependency evidence lists the dependencies recorded for the attempt. Pool pressure comes from a single SQLite read of active repository branches, including batches under construction. Missing, expired or mismatched CI evidence yields `unknown`. An active CI observation is valid for up to two configured active reconciliation intervals, with a minimum of 30 seconds.
  - PR and candidate write intents remain visible until reconciled. Evidence includes safe CI links and recorded stage events. The endpoint performs local reads and does not re-run checks or submit actions.
  - `mergerail queues diagnose --json <owner/repo> <pr>` and the MCP tool `mq_get_queue_item_diagnostics` return the same result. Use `--attempt-id` in the CLI or `attempt_id` in MCP to select a historical attempt.
- `POST /api/v1/queues/reconcile-all`
  - Triggers an immediate asynchronous reconciliation pass across all eligible repositories.
- `POST /api/v1/queues/{owner}/{repo}/items/{pr}/retry`
  - Re-enrolls an ejected PR back into the queue (clears `merge-queue:failed` / adds queue label as appropriate); returns `409 Conflict` if the PR is already queued or no longer open.

---

## 3. Dashboard Information Architecture & ECharts Conventions

### Route & Navigation Conventions
- **`/` (`仪表盘` / `Dashboard`)**: Answers *"What value is the merge queue delivering right now?"* — 8-KPI Bento impact summary (including saved queued-PR CI & superseded main CI), ECharts throughput trend, ECharts ejection root-cause donut, per-repo leaderboard, compact active-queue snapshot, and engine/webhook pulse. Note: in zh-CN, always label the primary nav item and heading **`仪表盘`** (never `首页仪表盘` or `合并队列仪表盘`).
- **Top-Left Brand vs. Check Updates Separation**: Clicking the Logo or `MergeRail` brand title ALWAYS navigates to `/` (expanded sidebar, collapsed sidebar, header breadcrumb, and mobile drawer). The version pill / `检查更新` trigger is a separate `<button>` that opens `UpdateDialog` (with a dedicated update icon button in the collapsed sidebar footer).
- **`/queues` (Live Queues & Completed History)**: Operational workbench with two URL-synced tabs (`Live Queues` and `?tab=history` Completed History), active speculative **Batch card** (with member PRs, batch PR link, and Abort-to-Serial button), live stage elapsed timers, repo-averaged ETA estimates, and one-click retry for ejected PRs. Open **Queue details** from a live PR, a batch member, or a history row to inspect its recorded blocker, evidence, and available next step.
- **`/repos` (Repository Diagnostics)**: Displays Branch Protection status and **Batch Readiness** badges (`FF-Only`, `Manual Merge`, `Approvals=0`) with one-click **Enable Batch Prerequisites**.
- **`/policies` (Dynamic Policies & Pools)**: Global defaults (including collapsible **Advanced Policy Settings** for queue/failed/paused labels, priority weights, explicit required checks, active push retries, and hot-reloadable `pr_status_comment_enabled`), Runner Pools, and per-repository overrides (`ci_timeout_min`, `update_style`, `delete_branch_after_merge`, `batch_max_size`, and tri-state `pr_status_comment_enabled`).
- **`/access` (Access Control)**: Capability-aware management console for Users & Roles (`viewer`/`operator`/`admin`), Active Refresh Sessions (revoke per family), and revocable Service API Tokens (`mrk_...`). Viewer accounts see a read-only banner and mutating buttons are hidden.
- **`/settings` (System Settings, admin only)**: Guarded by `users.manage`, structured as an Aruhaia 2-pane workspace with URL-synced `?section=diagnostics|security|maintenance|updates` (responsive wrapping pills on mobile/tablet). Covers read-only integration endpoints & live **Probe Forge** action, live session/OAuth2/WebAuthn defaults, live `slog.LevelVar` log level + retention days + on-demand `VACUUM INTO` SQLite backup, and update channel + HMAC-SHA256 outbound webhook notifications with live **Send Test Notification**.

### Apache ECharts Rules
- Always use **Apache ECharts (`echarts/core`)** with modular on-demand imports and `SVGRenderer` via `frontend/src/components/charts/EChart.tsx` and `frontend/src/components/charts/useChartPalette.ts`.
- Never hand-code raw SVG charts or import the full monolithic `echarts` bundle.
- Read colors dynamically from CSS variables (`--app-primary`, `--app-success`, `--app-warning`, `--app-danger`, `--app-border`, `--app-fg-muted`, etc.) so charts automatically match Light/Dark mode and all 4 accent presets (*Cobalt*, *Sakura*, *Astral*, *Emerald*).
- Never use ECharts 6 deprecated `grid.containLabel: true`; use `grid: { ..., outerBoundsMode: 'same' }` instead.
- Observe container width (`ResizeObserver` / `onWidthChange`) and switch to compact mobile layout (`< 480px`: shorter height, wrapping left-aligned legend, adjusted grid top) so legends and axes never collide.

---

## 4. Responsive Breakpoint & Layout Contract

The React console follows the Aruhaia responsive design system so phone (`360px` / `390px`), tablet (`768px`), and desktop (`1440px`) viewports remain clean and overflow-free.

### Viewport Tiers
| Tier | Width | Navigation | Data Presentation |
| :--- | :--- | :--- | :--- |
| **Mobile** | `< 640px` (`< sm`) | Top bar + slide-out Drawer (`AppShell`) | Stacked toolbars, 2-col KPI Bento, single-column mobile card lists |
| **Tablet** | `640px – 1023px` (`sm`–`md`) | Top bar + slide-out Drawer (full-width main canvas) | 2-column card grids for wide tables (`QueueHistoryTable`, `ReposPage`, `AuditLogPage`); compact 5-col table on `RepoImpactCard` |
| **Desktop** | `>= 1024px` (`lg+`) | Collapsible left sidebar (`248px` / `72px`) | Full multi-column tables + 4×2 KPI Bento + 12-col asymmetric chart grid |

### Mandatory Table-to-Card Fallbacks
Every data table must pair its desktop `<table>` with a structured narrow-viewport card list tagged with `data-testid="*-mobile-cards"`:
- `RepoImpactCard`: `md:hidden` (`data-testid="repo-impact-mobile-cards"`) / `hidden md:block`
- `QueueHistoryTable`: `lg:hidden grid grid-cols-1 md:grid-cols-2` (`data-testid="queue-history-mobile-cards"`) / `hidden lg:block`
- `ReposPage`: `lg:hidden grid grid-cols-1 md:grid-cols-2` (`data-testid="repos-mobile-cards"`) / `hidden lg:block`
- `AuditLogPage`: `lg:hidden grid grid-cols-1 md:grid-cols-2` (`data-testid="audit-events-mobile-cards"`) / `hidden lg:block`
- `AccessControlPage`: `lg:hidden grid grid-cols-1 md:grid-cols-2` (`data-testid="access-users-mobile-cards"`) / `hidden lg:block` for Users

### Shared Control & Navigation Invariants
1. **`BrandMark` & Dynamic Favicon**: Never reference static `/logo.png`. Use `frontend/src/components/branding/BrandMark.tsx` (theme-reactive SVG bound to `--app-primary`, `--app-accent-secondary`, and `--app-on-primary` with `useId()` gradient scoping), and keep `<link rel="icon">` synchronized in `uiStore.ts` via `syncDynamicFavicon()` across Light/Dark × 4 accent presets.
2. **Account & Locale Menus**: Header authentication uses `UserAccountMenu` (`UserAvatar` + display name + dropdown with identity header, `/access` quick links, and integrated destructive Sign Out). Language switching uses `LocaleMenu` (`zh-CN` / `en` radio dropdown) and keeps `document.documentElement.lang` synchronized on startup and change.
3. **`AppPagination`**: All paginated tables (`QueueHistoryTable`, `AuditLogPage`, `ReposPage`) MUST use `frontend/src/components/ui/AppPagination.tsx` (status total, page-size selector resetting page to 1, smart ellipsis buttons, desktop quick jump, and compact `>=36px` mobile controls). Ad-hoc `prevPage`/`nextPage` bars are forbidden.
4. **Centralized Locale Date/Time & Number Formatting**: Use `formatDateTime`, `formatDateOnly`, `formatTimeOnly`, `formatNumber`, and 2-argument `formatRelativeTime(iso, locale)` from `frontend/src/lib/utils.ts`. Never call bare `.toLocaleString()` / `.toLocaleDateString()` / `.toLocaleTimeString()` or `new Intl.DateTimeFormat()` in components/modules.
5. **`PageHeader`**: Split grid `grid-cols-1 sm:grid-cols-[minmax(0,1fr)_auto]` so titles and action rows never force horizontal scroll.
6. **`TabsList`**: Use `flex-wrap sm:flex-nowrap` so multi-tab headers never clip the last tab on `360px` screens. Sync multi-tab workbenches (`/queues`, `/policies`, `/access`) with URL `?tab=...` query parameters.
7. **`AppSelect`**: Trigger enforces `text-left min-w-0 [&>span]:truncate [&>span]:text-left [&>span]:min-w-0` so long option labels stay single-line left-aligned with clean ellipsis. Never use native `<select>`.
8. **Wrapping metadata rows**: Never put `shrink-0` on flex containers that hold timestamps, CI summaries, or action links inside cards; use `min-w-0 max-w-full flex-wrap`.
9. **`StateStepper`**: Hide horizontal connector lines below `sm:` (`hidden sm:inline-block`) so wrapped pills never show dangling dashes.
10. **Zero Overflow Gate**: `document.documentElement.scrollWidth <= window.innerWidth` and `main.scrollWidth <= main.clientWidth + 2` across `360×800`, `390×844`, `768×1024`, and `1440×900` on all routes.

---

## 5. Static Frontend UI Governance Gate

`cd frontend && bun run governance:check` (implemented in `frontend/scripts/check-ui-governance.ts`, wired into `just check-frontend` and the CI `frontend` job) enforces 9 static invariants on every change:

1. **`i18n-key-parity`**: Identical recursive key trees and `{placeholder}` sets between `src/locales/zh-CN.ts` and `src/locales/en.ts`.
2. **`datetime-locale-helper`**: Forbids bare `.toLocaleString()` / `.toLocaleDateString()` / `.toLocaleTimeString()`, direct `new Intl.DateTimeFormat()`, and 1-argument `formatRelativeTime(...)` calls outside `src/lib/utils.ts`.
3. **`no-static-logo-img`**: Forbids `/logo.png` references in `src/`.
4. **`no-native-select`**: Forbids native `<select>` elements in `src/`.
5. **`no-hardcoded-a11y-or-toast`**: Forbids hardcoded ASCII string literals in `aria-label="..."`, `title="..."`, and `showToast(..., '...')` under `src/components/` and `src/modules/`.
6. **`table-mobile-fallback`**: Every `src/modules/**/*.tsx` file containing `<table>` must include a narrow-viewport fallback tagged with `data-testid="...-mobile-cards"`.
7. **`shared-pagination-only`**: Forbids ad-hoc `prevPage` / `nextPage` references outside `src/components/ui/AppPagination.tsx`.
8. **`no-raw-hex-in-modules`**: Forbids raw `#rgb` / `#rrggbb` / `#rrggbbaa` color literals in `src/modules/`.
9. **`document-lang-sync`**: Verifies `src/stores/uiStore.ts` synchronizes `document.documentElement.lang`.
