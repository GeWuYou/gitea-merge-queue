# Architecture Overview

`gitea-merge-queue` follows a strict layered Go architecture paired with an embedded React console:

```text
cmd/mergequeue (explicit dependency assembly, zero init() magic)
  ├── internal/router   (Gin wiring, Admin Auth, /webhook, /metrics, Embedded SPA)
  ├── internal/handler  (Strict OpenAPI REST handlers: overview, analytics, queues, repos, policies, events)
  ├── internal/metrics  (Zero-dependency Prometheus / OpenMetrics v0.0.4 /metrics exporter)
  ├── internal/webhook  (HMAC-SHA256 Gitea webhook verifier, delivery recorder, & debounced signal)
  ├── internal/policy   (3-layer runtime policy + zero-HTTP EffectiveLocal fast path)
  └── internal/scheduler (Per-repo mutex + Pool Quota Strategy + Reconciler + Dual-Source CI Evaluator)
        ├── internal/domain   (Pure models, queue states, EjectCategory, timing helpers, priority ordering)
        ├── internal/forge    (ForgeClient port -> internal/forge/gitea REST v1 adapter)
        ├── internal/store    (Store port -> internal/store/sqlite WAL + embedded migrations 001/002)
        └── internal/resolver (Phase 2 ConflictResolver port -> NoopResolver default)
```

## State Machine

Each `(repo_full_name, base_branch)` pair allows at most **one** active head PR enforced both by an in-memory per-repository mutex and a SQLite partial unique index:

`QUEUED` / `WAITING_DEP` → `CHECKING_HEAD` → `UPDATING` (skipped if `merge_base == base.sha`) → `WAITING_CI` → `MERGING` → `MERGED` (or `EJECTED` on conflict/CI failure/timeout).

## Dual-Engine Reconciliation

1. **Webhook fast path**: Gitea sends `pull_request`, `pull_request_label`, `pull_request_sync`, `push`, `status`, and `workflow_run` events to `POST /webhook`. After HMAC-SHA256 verification, the handler enqueues a debounced per-repo wake signal and returns `202 Accepted` immediately.
2. **Background reconciler**: Periodically reconciles active repositories (`reconcile_active_sec`, default 15s) and discovers newly labeled PRs in idle repositories (`reconcile_idle_sec`, default 180s), guaranteeing recovery across restarts or missed webhooks.

## Telemetry, Analytics & Prometheus

Migration `002_metrics_and_telemetry.sql` extends SQLite with first-class value telemetry (including idempotent backfill for pre-002 terminal rows):

- **Per-Stage Timestamps**: `queue_items` records `enqueued_at` → `promoted_at` → `ci_started_at` → `completed_at`, enabling accurate `LeadTimeSec`, `WaitTimeSec`, `CITimeSec`, and P50/average latency metrics.
- **Automation & Guard Accounting**: Tracks `branch_update_count`, `merged_by_queue` (separating queue auto-merges from external manual merges), and structured `eject_category` (`ci_failed`, `conflict`, `ci_timeout`, `ci_missing`, `active_push`, `manual`, `update_failed`, `merge_rejected`, `other`).
- **Webhook Pulse**: `webhook_deliveries` records every webhook outcome (`accepted`, `ignored`, `invalid_signature`, `bad_request`) and is automatically pruned to a 30-day rolling window during the idle reconcile loop.
- **Zero-HTTP Read Path**: Both `GET /api/v1/analytics` and `GET /metrics` resolve repository state exclusively from SQLite and `policy.Manager.EffectiveLocal(...)`, never blocking on external Gitea API calls.

See [docs/observability-and-ui.md](docs/observability-and-ui.md) for the complete Prometheus metric catalog, ECharts dashboard design, and mobile/tablet responsive contract.
