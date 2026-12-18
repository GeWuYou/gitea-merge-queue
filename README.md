# gitea-merge-queue

[中文文档](README.zh-CN.md)

A lightweight, self-hosted, dynamically tunable **Merge Queue** for **Gitea**, built with **Go** and an embedded **React** dashboard.

Designed for solo developers, multi-agent AI workflows, and self-hosted teams running limited-capacity Gitea Actions runners—and built to scale dynamically without restarts as your CI infrastructure grows.

## Highlights

- **Zero per-repo boilerplate**: Connect once via a Gitea System/Org Webhook (`/admin/hooks`). Any repository (existing or newly created) joins simply by labeling a PR `merge-queue`.
- **Strict Serial & Runner Pool Throttling**: At most 1 active head PR per repository (`CHECKING_HEAD → UPDATING → WAITING_CI → MERGING`), plus cross-repository **Runner Pools** (`max_active`) so multiple repositories sharing the same self-hosted runner never starve each other.
- **Hot-Reloadable Dynamic Policies**: Adjust Runner Pool concurrency, merge strategy, `dry_run`, timeouts, and per-repo overrides live via the embedded React console or REST API—zero container restart required.
- **Safe by Construction**:
  - Uses a dedicated Bot PAT (bypassing Gitea's `GITEA_TOKEN` recursion block cleanly).
  - Optimistic lock on merge (`head_commit_id`) + base-branch drift detection before every merge.
  - Dual-source CI verification (Branch Protection required contexts + Commit Status + Actions Runs) with anti-false-green timeouts.
  - Fast failure isolation: conflicts, failed/cancelled CI, missing checks, or timeouts eject the PR cleanly with a comment and immediately advance the next queued PR.
- **Priority & Dependency Ordering**: Supports priority labels (`priority/urgent`, `priority/high`, `priority/low`) without preempting in-flight CI, plus `Depends-On: #123` PR body ordering.
- **Superseded `main` CI Cancellation**: Optionally cancels redundant intermediate `push: main` CI runs while a queue still has waiting PRs, keeping only the final merged `main` run.
- **Single-Container, Zero-CGO**: One ~25 MB container embedding Go + pure-Go SQLite (WAL) + React SPA.

## Quick Start

### Docker Compose (Sidecar to Gitea)

```bash
cp .env.example .env
cp deployments/config.example.yaml config.yaml
# Edit .env with your Gitea URL, Bot PAT, Webhook Secret, and Admin Token
docker compose -f deployments/docker-compose.gitea-sidecar.yml up -d
```

Open `http://127.0.0.1:8090` (or forward via SSH: `ssh -L 8090:127.0.0.1:8090 user@host`).

### Local Development

Prerequisites: Go 1.26+, Bun 1.3+, Just (optional).

```bash
just setup
just check
just dev-backend   # :8090
just dev-web       # Vite dev server proxying /api -> :8090
```

## Documentation

- [Architecture Overview](docs/architecture.md)
- [Gitea Setup Guide (Bot PAT, `ALLOWED_HOST_LIST`, System Webhook, Branch Protection)](docs/gitea-setup.md)
- [Dynamic Runtime Tuning & Scaling](docs/dynamic-tuning.md)
- [Phase 2 Conflict Resolver Extension Contract](docs/conflict-resolver-spec.md)
- [OpenAPI 3.1 Contract](openapi/openapi.yaml)

## License

[MIT](LICENSE)
