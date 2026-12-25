# Architecture Overview

`mergerail` follows a strict layered Go architecture paired with an embedded React console:

```text
cmd/mergeraild (explicit dependency assembly, zero init() magic)
  ├── internal/router   (Gin wiring, Dual-Token Auth middleware, OAuth2 routes, GET /api/v1/stream SSE, /webhook, /metrics, Embedded SPA)
  ├── internal/auth     (HS256 Access JWT, rotating opaque Refresh sessions, Gitea OAuth2+PKCE, R1 11-capability RBAC, CSRF & rate limiter)
  ├── internal/realtime (In-process coalescing SSE topic broker + ObserveStore decorator for zero-coupling invalidation fanout)
  ├── internal/handler  (Strict OpenAPI REST handlers + SSE stream handler: overview, analytics, queues, repos, policies, events, auth, access, system_update, system_settings)
  ├── internal/settings (Thread-safe CAS runtime settings manager + live subscribers for slog.LevelVar, auth, updater, and notify)
  ├── internal/notify   (Bounded non-blocking async outbound webhook notifier with HMAC-SHA256 signing & test probe)
  ├── internal/metrics  (Zero-dependency Prometheus / OpenMetrics v0.0.4 /metrics exporter)
  ├── internal/webhook  (HMAC-SHA256 Gitea webhook verifier, delivery recorder, & debounced signal)
  ├── internal/policy   (3-layer runtime policy + zero-HTTP EffectiveLocal fast path)
  └── internal/scheduler (Per-repo mutex + Pool Quota Strategy + Serial/Batch Coordinator + Queued-PR CI Canceller + Dual-Source CI Evaluator)
        ├── internal/domain   (Pure models, queue/batch states, EjectCategory, timing helpers, priority ordering, system settings)
        ├── internal/forge    (ForgeClient port -> internal/forge/gitea REST v1 adapter)
        ├── internal/gitops   (Isolated local git batch builder with GIT_CONFIG_COUNT auth, core.hooksPath=/dev/null, & single-PR conflict ejection)
        ├── internal/store    (Store port -> internal/store/sqlite WAL + embedded migrations 001..012)
        └── internal/resolver (Phase 2 ConflictResolver port -> NoopResolver default)
```

## State Machine (Serial, Speculative Batching & Speculative Train)

Each `(repo_full_name, base_branch)` pair enforces ordered landing via both a per-repository mutex and SQLite partial unique indexes (`idx_queue_batches_active_pos` keyed by `(repo_full_name, base_branch, train_position)`):

- **Serial mode (default)**: `QUEUED` / `WAITING_DEP` → `CHECKING_HEAD` → `UPDATING` (skipped if `merge_base == base.sha`) → `WAITING_CI` → `MERGING` → `MERGED` (or `EJECTED` on conflict/CI failure/timeout).
- **Speculative Batching mode (`batch_enabled: true`)**:
  1. When 2..`batch_max_size` eligible `QUEUED` PRs target the same base branch (or after `batch_min_wait_sec` elapses for a single up-to-date PR; behind lone PRs cap wait at 10s), `internal/gitops.ExecBuilder` fetches `base` + `refs/pull/<N>/head` into an isolated cache dir (`/data/git-cache`), merges each PR sequentially onto `mq-batch-<id>` (`merge --no-ff` default or `squash`), **ejects only direct base-conflicting PRs** while **deferring inter-PR conflicts** cleanly in `QUEUED` (`batch_member_deferred`) without false ejection, and pushes `mq-batch-<id>`.
  2. Opens an ephemeral Batch PR (`mq-batch-<id>` → `base`, labeled `mq:batch`, ignored by normal enrollment) so Gitea Actions runs **one** `pull_request` CI pass for the entire batch.
  3. On green CI, merges the Batch PR via `fast-forward-only` (preserving exact tested SHAs and member `batch_id` history), deletes `mq-batch-<id>`, and closes member PRs via Gitea `autodetect_manual_merge` or `POST /pulls/{pr}/merge` (`do: "manually-merged"`, `merge_commit_id`).
  4. On CI failure/timeout, closes the Batch PR, deletes `mq-batch-<id>`, and falls back to `serial` (N ≤ 3) or `bisect` (N ≥ 4, halving batch size) to isolate the bad PR.
  5. **Safety degradation**: Automatically degrades to serial mode if branch protection enforces `required_approvals > 0` or the repository lacks `allow_fast_forward_only_merge` / `allow_manual_merge` (`autodetect_manual_merge`).
- **Speculative Train / Pipelining (`speculative_depth: 1..4`)**:
  - When `batch_enabled: true`, `merge_method: fast-forward-only`, `speculative_depth > 1`, and `autodetect_manual_merge` are active, trailing slots (`train_position >= 1`) speculatively branch from the predecessor's exact projected commit SHA (`refs/pull/<head>/head` or `refs/heads/mq-batch-<parent>`) and run CI in parallel within runner pool `max_active`.
  - Trailing slots never merge before slot 0. When slot 0 lands via `fast-forward-only` at the exact projected SHA, trailing slots promote (`train_promoted`, decrementing `train_position`) and merge with zero CI re-runs. If slot 0 fails, drifts, or aborts, descendants cascade-abort (`train_cascade_aborted`) and return cleanly to `QUEUED` without false blame or ejection.
- **Preempted Queued-PR CI Cancellation (`cancel_queued_pr_ci`)**: When an active head or active batch occupies `(repo, base_branch)`, optional policy switch cancels in-flight `pull_request` / `pull_request_sync` Actions runs for waiting `QUEUED`/`WAITING_DEP` PRs (recording `queued_pr_ci_cancelled`) so single-host runners stay focused on the active pipeline. Each cancellation pass lists Actions runs at most once per repository. It skips SHAs shared by multiple open queue items or an active candidate so a waiting PR cannot cancel another branch’s active checks.

Runner pools limit admissions across repositories in one scheduler process. A short local critical section checks the current pool and commits the serial promotion or `BUILDING` batch row before Git or Forge calls can start. The scheduler, console and metrics count distinct active repository branches, including a batch under construction. A lower quota applies to new admissions while existing work drains.

Dry-run records checks for a queued PR without acquiring a Runner pool slot. The observation shows when the live queue would need to update the branch or build a candidate. A previously sent merge remains tracked for readback and still holds its slot while its outcome is uncertain.

## Verified Fast-Forward and Recovery

The explicit `merge_method: fast-forward-only` policy first checks the target
commit against the original head's first-parent history. Named Gitea branch
checks must resolve to successful jobs on that PR and SHA before the queue can
reuse the original head. Behind or incompatible histories use the candidate
builder with one pinned member and `main` as first parent. This preserves the
target's first-parent history without pushing to the PR source branch.

The queue persists the merge intent, including the serial merge method, before calling Gitea. A transport error or
incomplete readback leaves the entry in `MERGING`. Reconciliation checks the PR
and target before any retry. A landed batch stays active while member PRs are
being reconciled. If the target moves and the PR still cannot confirm an
uncertain write, the queue holds the intent for reconciliation instead of
trying another merge against the new target.

The batch builder persists the candidate branch and commit before pushing. If pushing or opening the candidate PR was interrupted, reconciliation looks for the recorded identity before cleaning up and requeuing its members. An unavailable read or an identity mismatch keeps the batch visible for follow-up instead of releasing its slot on an assumption.

## Optional Forge PR status comment

Enable PR status comments dynamically without restart via `pr_status_comment_enabled` on the Global Policy or per-repository `RepoOverride` in `/policies`, or statically via `MERGERAIL_PR_STATUS_REPOS` (comma-separated exact `owner/repo` names; evaluated as `effective.pr_status_comment_enabled || env_repos.includes(repo)`). Only opted-in, managed repositories with a live, unpaused queue publish status. Use a dedicated Forge service account with permission to read and write PR comments.

MergeRail publishes one summary for a tracked PR. It updates the summary as the PR enters or leaves the queue, waits on dependencies or CI, builds a candidate, or awaits a Forge write confirmation. The summary contains fixed status text and relevant commit IDs. Existing ejection and batch-fallback comments keep their configured behavior.

Comment delivery runs outside merge scheduling. The worker coalesces updates, skips unchanged content and looks up the comment by both its marker and the authenticated bot account ID. It reuses the same comment across restarts. If a create response is lost, the running worker searches for the prior write and will not send a second create while its outcome remains unknown. Missed or failed comment delivery does not change queue decisions or branch protection.

The connector uses the shared issue-comment endpoints for [Gitea](https://docs.gitea.com/api/operations/issue-edit-comment/) and [Forgejo](https://try.next.forgejo.org/swagger.v1.json).

## Container Runtime

The runtime image uses `alpine:3.25` with `git`, `ca-certificates`, and `tzdata` running as **exact `nonroot` UID/GID `65532:65532`** (preserving full `/data` volume ownership compatibility with prior distroless images), recommended `mem_limit: 512m` for local git batch merges, and bounded Docker `json-file` log rotation (`max-size: 20m`, `max-file: 5`) in the provided Compose templates.

During the 6-hour maintenance cycle, MergeRail also keeps `/data/git-cache` and SQLite bounded without external host cron jobs:
- **Idle `git-cache` maintenance & 512 MiB cap**: Serially acquires each idle repository's mutex (skipping repositories with active heads or batches), detaches `HEAD` onto `refs/mq/base`, deletes stale `mq-batch-*` branches and `refs/mq/pr-*` refs, runs low-memory bounded `git gc --prune=now` when loose/pack thresholds are crossed, and LRU-evicts oldest idle caches if total `/data/git-cache` usage still exceeds `512 MiB`.
- **SQLite lifecycle & 512 MiB cap**: Prunes `webhook_deliveries`, `audit_events`, `security_audit_logs`, expired sessions/CLI auth requests, and FK-safe aged terminal `queue_items`/`queue_batches` (`max(audit_retention_days, 365)` days), enforces a `512 MiB` database size cap (preserving a 7-day safety floor and vacuuming reclaimed freelist pages), and runs `PRAGMA wal_checkpoint(PASSIVE)` plus `PRAGMA optimize`.

## Dual-Engine Reconciliation

1. **Webhook fast path**: Gitea sends `pull_request`, `pull_request_label`, `pull_request_sync`, `push`, `status`, and `workflow_run` events to `POST /webhook`. After HMAC-SHA256 verification, the handler enqueues a debounced per-repo wake signal and returns `202 Accepted` immediately.
2. **Background reconciler**: Periodically reconciles active repositories (`reconcile_active_sec`, default 15s) and discovers newly labeled PRs in idle repositories (`reconcile_idle_sec`, default 180s), guaranteeing recovery across restarts or missed webhooks.

## Telemetry, Analytics & Prometheus

Migration `002_metrics_and_telemetry.sql` extends SQLite with first-class value telemetry (including idempotent backfill for pre-002 terminal rows):

- **Per-Stage Timestamps**: `queue_items` records `enqueued_at` → `promoted_at` → `ci_started_at` → `completed_at`, enabling accurate `LeadTimeSec`, `WaitTimeSec`, `CITimeSec`, and P50/average latency metrics.
- **Automation & Guard Accounting**: Tracks `branch_update_count`, `merged_by_queue` (separating queue auto-merges from external manual merges), and structured `eject_category` (`ci_failed`, `conflict`, `ci_timeout`, `ci_missing`, `active_push`, `manual`, `update_failed`, `merge_rejected`, `other`).
- **Webhook Pulse & Rolling Retention**: `webhook_deliveries` records every webhook outcome (`accepted`, `ignored`, `invalid_signature`, `bad_request`). Both `webhook_deliveries` and `audit_events` are automatically pruned during the idle reconcile loop according to dynamic `webhook_retention_days` (default 30d) and `audit_retention_days` (default 90d) from `/settings`.
- **Zero-HTTP Read Path**: Both `GET /api/v1/analytics` and `GET /metrics` resolve repository state exclusively from SQLite and `policy.Manager.EffectiveLocal(...)`, never blocking on external Gitea API calls.

## Real-Time Invalidation Stream (`GET /api/v1/stream`)

To eliminate aggressive 5-second polling latency without duplicating full DTO payloads over a custom wire protocol, `mergeraild` exposes an authenticated Server-Sent Events (SSE) invalidation stream mounted directly on Gin right after `adminAuthMiddleware` (alongside `/webhook` and `/metrics`, outside `oapi-codegen` strict JSON response wrappers):

- **Coalesced Broker + Store Observer (`internal/realtime`)**: `realtime.ObserveStore` wraps `store.Store` at process startup so every successful queue, batch, audit event, webhook delivery, repository, policy, or system settings write automatically publishes the affected topic(s) (`overview`, `queues`, `events`, `analytics`, `repos`, `policies`, `settings`). Each subscriber coalesces bursts over a 120ms window into a single sorted `invalidate` frame without blocking writers (up to 64 concurrent subscribers).
- **Long-Lived Connection Hygiene**: `handler.Server.HandleStream` clears `http.Server.WriteTimeout` per SSE response via `http.NewResponseController(c.Writer).SetWriteDeadline(time.Time{})`, emits `X-Accel-Buffering: no`, sends an immediate `connected` frame plus 25-second `heartbeat` frames, and `main.go` closes the broker *before* `http.Server.Shutdown` so active streams terminate immediately during graceful restarts.

See [docs/observability-and-ui.md](./observability-and-ui.md) for the Prometheus metric catalog, ECharts dashboard design, and mobile/tablet responsive contract, and [docs/security-and-auth.md](./security-and-auth.md) for Dual-Token Auth, Gitea OAuth2, R1 RBAC, and reverse-proxy hardening.
