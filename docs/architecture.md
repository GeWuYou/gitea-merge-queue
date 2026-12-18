# Architecture Overview

`gitea-merge-queue` follows a strict layered Go architecture paired with an embedded React console:

```text
cmd/mergequeue (explicit dependency assembly, zero init() magic)
  ├── internal/handler  (Gin REST API + Admin Auth + Embedded SPA)
  ├── internal/webhook  (HMAC-SHA256 Gitea webhook verifier & debounced signal)
  ├── internal/policy   (3-layer runtime policy: Global -> .gitea/merge-queue.toml -> Live DB Override)
  └── internal/scheduler (Per-repo mutex + Pool Quota Strategy + Reconciler + Dual-Source CI Evaluator)
        ├── internal/domain   (Pure models, queue states, validation, priority ordering)
        ├── internal/forge    (ForgeClient port -> internal/forge/gitea REST v1 adapter)
        ├── internal/store    (Store port -> internal/store/sqlite WAL + embedded migrations)
        └── internal/resolver (Phase 2 ConflictResolver port -> NoopResolver default)
```

## State Machine

Each `(repo_full_name, base_branch)` pair allows at most **one** active head PR enforced both by an in-memory per-repository mutex and a SQLite partial unique index:

`QUEUED` / `WAITING_DEP` → `CHECKING_HEAD` → `UPDATING` (skipped if `merge_base == base.sha`) → `WAITING_CI` → `MERGING` → `MERGED` (or `EJECTED` on conflict/CI failure/timeout).

## Dual-Engine Reconciliation

1. **Webhook fast path**: Gitea sends `pull_request`, `pull_request_label`, `pull_request_sync`, `push`, `status`, and `workflow_run` events to `POST /webhook`. After HMAC-SHA256 verification, the handler enqueues a debounced per-repo wake signal and returns `202 Accepted` immediately.
2. **Background reconciler**: Periodically reconciles active repositories (`reconcile_active_sec`, default 15s) and discovers newly labeled PRs in idle repositories (`reconcile_idle_sec`, default 180s), guaranteeing recovery across restarts or missed webhooks.
