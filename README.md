<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/logo-light.svg" />
    <img src="docs/assets/logo.png" alt="MergeRail Logo" width="112" height="112" />
  </picture>
  <h1>MergeRail</h1>
  <p>
    <strong>A lightweight, self-hosted, AI-native speculative Merge Queue for Gitea &amp; Forgejo — built for personal runners and high-velocity AI-agent PR workflows.</strong>
  </p>

  <p>
    <a href="https://github.com/GeWuYou/mergerail/releases"><img src="https://img.shields.io/github/v/release/GeWuYou/mergerail?style=flat-square&color=2563eb&label=Release" alt="Latest Release" /></a>
    <a href="https://github.com/GeWuYou/mergerail/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/GeWuYou/mergerail/ci.yml?branch=main&style=flat-square&label=CI" alt="CI Status" /></a>
    <a href="https://github.com/GeWuYou/mergerail/pkgs/container/mergerail"><img src="https://img.shields.io/badge/GHCR-multi--arch%20amd64%2Farm64-0ea5e9?style=flat-square&logo=docker&logoColor=white" alt="GHCR Multi-Arch" /></a>
    <a href="https://go.dev/"><img src="https://img.shields.io/badge/Go-1.24+-00add8?style=flat-square&logo=go&logoColor=white" alt="Go 1.24+" /></a>
    <a href="https://react.dev/"><img src="https://img.shields.io/badge/React-19%20%2B%20Tailwind%20v4-61dafb?style=flat-square&logo=react&logoColor=0e121d" alt="React 19" /></a>
    <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-16805a?style=flat-square" alt="MIT License" /></a>
  </p>

  <p>
    <strong>English</strong> ·
    <a href="README.zh-CN.md">简体中文</a> ·
    <a href="#quick-start">Quick Start</a> ·
    <a href="#pr-enrollment-modes">Enrollment Modes</a> ·
    <a href="#one-click-verified-self-update">Self-Update</a> ·
    <a href="#documentation">Docs</a>
  </p>
</div>

<br />

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/dashboard-dark.png" />
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/dashboard-light.png" />
    <img src="docs/assets/dashboard-light.png" alt="MergeRail Console" width="100%" />
  </picture>
</div>

---

## Why MergeRail?

Running parallel AI coding agents against a self-hosted Gitea instance produces bursts of pull requests — yet a personal or single-host CI runner cannot survive speculative merge trains that multiply builds simultaneously.

**MergeRail** ships as a single static Go binary (~15 MB, pure-Go SQLite WAL, embedded React 19 workbench) that orchestrates strict serial verification per repository and cross-repository **Runner Pools** so your runners stay fast, predictable, and never congested.

| Capability | What It Solves |
| :--- | :--- |
| **Runner Pool Concurrency Caps** | Group repositories sharing the same CI host under a shared `max_active` quota (default `1`) — hot-resizable anytime as hardware scales. |
| **Zero-Touch & Opt-In Enrollment** | Choose strict `label` opt-in (`merge-queue`) or `auto_ready` mode that automatically enqueues ready non-draft PRs with built-in anti-retry-loop protection. |
| **Smart Domino Progression** | Skips `/update` when a PR is already up-to-date, cancels superseded intermediate `main` CI runs when draining bursts, and immediately promotes the next PR. |
| **Anti-False-Green & Head Lock** | Enforces Gitea Branch Protection required checks, rejects empty-check merges after `ci_appear_timeout_sec`, and passes `head_commit_id` optimistic locking on merge. |
| **Priority & Stacked PR Dependencies** | Non-preemptive priority labels (`priority/urgent`, `priority/high`, `ci`) plus `Depends-On: #123` ordering for stacked agent branches. |
| **Value Dashboard, ECharts & Prometheus `/metrics`** | Quantify auto-merges, automated branch updates, guarded ejections, cancelled redundant `main` CI runs, lead/wait/CI durations, and webhook health via modular Apache ECharts SVG charts and a zero-dep OpenMetrics `/metrics` endpoint. |
| **Completed History, One-Click Retry & Mobile UI** | Dedicated `/queues` dual-tab workbench with stage timers, ETA estimates, one-click retry for ejected PRs, and full mobile/tablet responsive card layouts. |
| **Speculative Batching Mode (`Batching`)** | Pack 2–N queued PRs into one ephemeral `mq-batch-<id>` PR, eject only conflicting PRs locally, run **1 CI pass** instead of N, fast-forward merge to `main`, and auto-fallback to `serial` or `bisect` on failure. |
| **Preempted Queued-PR CI Cancellation** | Optional `cancel_queued_pr_ci` cancels in-flight `pull_request` workflows for waiting queued PRs while an active head or batch holds the runner slot. |
| **Dual-Token Auth, Gitea OAuth2 & R1 RBAC** | Short-lived in-memory HS256 Access JWT + rotating HttpOnly Refresh Token cookie with family reuse detection, Gitea OAuth2 + PKCE sign-in, `viewer`/`operator`/`admin` capability RBAC, and revocable scoped `mrk_...` Service API Tokens. |
| **One-Click Verified Self-Update** | Click the version pill / Check Updates button under the brand header to verify SHA-256 GitHub Release manifests, run a SQLite `VACUUM INTO` hot backup, upgrade via an optional sidecar, and auto-rollback on unhealthy boot. |

---

## Console Gallery

Modern dual-theme, fully responsive workbench (**Airy Light** & **Deep Slate Dark**) with 4 accent presets (*Cobalt Ops*, *Sakura Air*, *Astral Violet*, *Emerald CI*), Apache ECharts telemetry, mobile/tablet drawer & card-list layouts, `⌘K` command palette, and full Chinese / English i18n.

<table>
  <tr>
    <td width="50%">
      <img src="docs/assets/dashboard-light.png" alt="Dashboard Overview — Airy Light" />
      <p align="center"><sub><strong>Dashboard Overview (Airy Light)</strong> — 8-KPI value impact Bento, ECharts throughput trend, ejection breakdown, and live queue snapshot</sub></p>
    </td>
    <td width="50%">
      <img src="docs/assets/dashboard-dark.png" alt="Dashboard Overview — Deep Slate Dark" />
      <p align="center"><sub><strong>Dashboard Overview (Deep Slate)</strong> — Layered navy surfaces with theme-adaptive ECharts SVG telemetry</sub></p>
    </td>
  </tr>
  <tr>
    <td colspan="2">
      <img src="docs/assets/policies-light.png" alt="Dynamic Policies & Pools" />
      <p align="center"><sub><strong>Dynamic Policies &amp; Pools</strong> — CAS-versioned hot-reload for enrollment mode, hold labels, timeouts, pools, and per-repo overrides</sub></p>
    </td>
  </tr>
</table>

---

## How It Works

A single Gitea **System Webhook** wakes the scheduler within milliseconds, while a background reconciler guarantees eventual consistency even across restarts or missed webhooks.

```mermaid
flowchart LR
    PR["Eligible PR<br/>(label or auto_ready)"] --> Q["QUEUED<br/>(Priority + FIFO)"]
    PR -. "Depends-On open" .-> DEP["WAITING_DEP"]
    DEP --> Q
    Q -->|"Pool slot free"| CHK["CHECKING_HEAD"]
    CHK -->|"Behind base"| UPD["UPDATING<br/>(POST /pulls/update)"]
    CHK -->|"Up to date"| CI["WAITING_CI"]
    UPD --> CI
    UPD -. "Conflict" .-> EJ["EJECTED<br/>(+failed label & comment)"]
    CI -->|"Checks green"| MRG["MERGING<br/>(head_commit_id lock)"]
    CI -. "Failed / Timeout" .-> EJ
    MRG --> DONE["MERGED<br/>(Domino wake next PR)"]
```

### 3-Layer Hot-Reload Policy Hierarchy

Every setting resolves dynamically without restarting containers:

```text
Global Policy (SQLite / Web UI, CAS versioned)
  └── Optional In-Repo .gitea/merge-queue.toml
        └── Per-Repository Live Override (Web UI / API)
```

---

## PR Enrollment Modes

Configure `enrollment_mode` globally or per repository under **Policies & Pools** (takes effect immediately):

| Mode | When a PR Enters the Queue | Guards & Re-Enrollment |
| :--- | :--- | :--- |
| **`label`** *(default)* | PR carries the configured queue label (default `merge-queue`). | Skips Draft PRs and PRs carrying `hold_labels` or `paused` label. On ejection, removes `merge-queue` and adds `merge-queue:failed`. |
| **`auto_ready`** | Any open, non-draft PR targeting the repository's default branch enters automatically — ideal for autonomous AI-agent PRs. | Skips Draft PRs, `WIP:` / `[WIP]` / `Draft:` titles, `hold_labels` (`do-not-merge`, `wip`, `hold`), and non-default base branches (unless explicitly labeled `merge-queue`). After ejection, `merge-queue:failed` blocks retry loops on the same commit SHA and **automatically clears & re-enrolls** as soon as a new commit is pushed (or when the label is manually removed). |

---

## Quick Start

### 1. Prepare Environment & Compose

```bash
mkdir -p mergerail && cd mergerail
curl -fsSLO https://raw.githubusercontent.com/GeWuYou/mergerail/main/deployments/docker-compose.yml
curl -fsSLO https://raw.githubusercontent.com/GeWuYou/mergerail/main/deployments/config.example.yaml
```

Create a `.env` file (never commit secrets):

```dotenv
MERGERAIL_FORGE_URL=https://gitea.example.com
MERGERAIL_FORGE_TOKEN=<dedicated-merge-queue-bot-pat>
MERGERAIL_WEBHOOK_SECRET=<openssl-rand-hex-32>
MERGERAIL_ADMIN_TOKEN=<openssl-rand-hex-24>
```

### 2. Launch the Container

```bash
# Standard deployment (manual upgrades via docker compose pull)
docker compose up -d

# Or enable the verified one-click self-update sidecar (recommended)
MERGERAIL_UPDATE_EXECUTOR_TOKEN=$(openssl rand -hex 24) \
  docker compose --profile self-update up -d
```

Open `http://127.0.0.1:8090`, sign in with `MERGERAIL_ADMIN_TOKEN`, inspect your repositories under **Repositories**, and toggle **Dry-Run** off when ready.

### 3. Connect Gitea Once (All Repositories)

Create **one System Webhook** in Gitea Site Administration (`Site Admin → System Webhooks → Add Webhook`):

- **Target URL**: `http://mergerail:8090/webhook/gitea` (or your reverse-proxy HTTPS URL)
- **Secret**: `MERGERAIL_WEBHOOK_SECRET`
- **Events**: `Pull Request`, `Pull Request Label`, `Pull Request Sync`, `Push`, `Status` / `Workflow Run`

See [docs/forge-setup.md](docs/forge-setup.md) for dedicated bot account setup and recommended Branch Protection settings.

---

## One-Click Verified Self-Update

When deployed with `--profile self-update`, an isolated `mergerail-updater` sidecar handles upgrades cleanly while keeping the main queue container rootless (`nonroot`) and free of Docker socket privileges:

1. **Release Discovery**: Click the top-left version badge to fetch the latest GitHub Release and verify `release-manifest.json` against `release-manifest.json.sha256` (binding exact `vX.Y.Z` tag and immutable `ghcr.io/...@sha256:...` digest).
2. **Hot SQLite Backup**: Creates a WAL-consistent snapshot via `VACUUM INTO` under `/data/backups/` before touching containers.
3. **Graceful Swap & Health Gate**: Pulls the pinned digest, recreates the container preserving exact mounts/env/networks (pure-Go Docker Engine API with automatic version negotiation for Docker 24–29+), and probes `/api/v1/health`.
4. **Automatic Rollback**: Restores the previous image automatically if the new container fails health verification.

Read [docs/self-update.md](docs/self-update.md) for architecture and security details.

---

## Native CLI & MCP Server (`mergerail`)

Install the zero-dependency static binary directly (verifies `SHA256SUMS.txt`):

```sh
# Linux / macOS / WSL2
curl -fsSL https://raw.githubusercontent.com/GeWuYou/mergerail/main/scripts/install-cli.sh | sh

# Windows PowerShell
irm https://raw.githubusercontent.com/GeWuYou/mergerail/main/scripts/install-cli.ps1 | iex
```

Common workflows:

```sh
mergerail auth login --url "https://your-mergerail-host"   # Browser OAuth2 (PKCE) or --device
mergerail update --check                                   # Check / apply verified CLI updates (aliases: upgrade, self-update)
mergerail completion bash                                  # Shell completions: bash | zsh | fish | powershell
mergerail mcp                                              # Start stdio MCP server for AI agents
```

Set `MERGERAIL_NO_UPDATE_NOTIFIER=1` to disable the passive 24-hour interactive update notice.

---

## Automated SemVer Releases

Versions are calculated deterministically from Conventional Commits via [`scripts/calc_next_version.py`](scripts/calc_next_version.py) and [`git-cliff`](.github/cliff.toml):

- `BREAKING CHANGE` / `feat!:` → **major** bump (or **minor** while `0.x.y`)
- `feat:` → **minor** bump
- `fix:` / `perf:` / `refactor:` → **patch** bump
- Multi-arch GHCR images (`linux/amd64`, `linux/arm64`), static binaries, `SHA256SUMS.txt`, and `release-manifest.json` are published automatically by `.github/workflows/release.yml` → `publish.yml`.

---

## Documentation

| Document | Description |
| :--- | :--- |
| [docs/security-and-auth.md](docs/security-and-auth.md) | Dual-Token session lifecycle, Gitea OAuth2 + PKCE, R1 Capability RBAC, Service API Tokens, and hardened Nginx reverse proxy |
| [docs/forge-setup.md](docs/forge-setup.md) | Bot account, PAT scopes, Gitea System Webhook, Batch prerequisites, and Branch Protection checklist |
| [docs/architecture.md](docs/architecture.md) | State machine invariants, anti-false-green checks, telemetry schema, and SQLite WAL architecture |
| [docs/observability-and-ui.md](docs/observability-and-ui.md) | Prometheus `/metrics` catalog, Analytics APIs, ECharts conventions, and responsive UI contract |
| [docs/dynamic-tuning.md](docs/dynamic-tuning.md) | Runner Pools, 3-layer policy inheritance, and `.gitea/merge-queue.toml` reference |
| [docs/naming.md](docs/naming.md) | Reference prefix registry (`B-`/`A-`), candidate kinds, `.mergerail.toml` `[naming]` templates, presets, and AI/MCP/CLI controls |
| [docs/self-update.md](docs/self-update.md) | Signed release manifest verification, sidecar protocol, backup & rollback |
| [docs/conflict-resolver-spec.md](docs/conflict-resolver-spec.md) | `ConflictResolver` plugin interface for future AI / worktree auto-resolution |
| [openapi/openapi.yaml](openapi/openapi.yaml) | Single-source OpenAPI 3.0.3 contract (`oapi-codegen` + `openapi-typescript`) |

---

## Development

```bash
just setup                # Install Go modules, codegen tools, and Bun workspace deps
just generate-api         # Regenerate Go strict server and TypeScript types from OpenAPI
just check                # Run Go vet + race tests, TS typecheck + Vitest, and full build
just dev-backend          # Run Go backend locally on :8090
just dev-web              # Run Vite React dev server with API/webhook proxy
```

---

## License

Released under the [MIT License](LICENSE).
