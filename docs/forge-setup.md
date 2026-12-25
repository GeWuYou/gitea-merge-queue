# Forge Setup Guide (Gitea, Forgejo, GitHub & GitLab)

MergeRail supports four Forge providers configured via `MERGERAIL_FORGE_TYPE`:

| Provider | `MERGERAIL_FORGE_TYPE` | Example `MERGERAIL_FORGE_URL` | PR/MR Git Ref Format | Git HTTP Auth User |
| :--- | :--- | :--- | :--- | :--- |
| **Gitea** (default) | `gitea` | `https://gitea.example.com` | `refs/pull/%d/head` | `x-access-token` |
| **Forgejo** | `forgejo` | `https://codeberg.org` | `refs/pull/%d/head` | `x-access-token` |
| **GitHub / GHES** | `github` | `https://api.github.com` or `https://ghe.example.com/api/v3` | `refs/pull/%d/head` | `x-access-token` |
| **GitLab** | `gitlab` | `https://gitlab.com` or `https://gitlab.example.com` | `refs/merge-requests/%d/head` | `oauth2` |

In-repo configuration is probed in order: `.mergerail.toml` → `.forgejo/merge-queue.toml` → `.gitea/merge-queue.toml`.

## Feature Compatibility Matrix

| Capability | Gitea | Forgejo | GitHub | GitLab |
| :--- | :---: | :---: | :---: | :---: |
| Serial Merge Queue & CI Gating | Yes | Yes | Yes | Yes |
| PR/MR Reviews, Approvals & Changed Files | Yes | Yes | Yes | Yes |
| PR/MR Status Comments & `/mergerail` Slash Commands | Yes | Yes | Yes | Yes |
| Webhook Signature / Token Verification & DLQ Replay | Yes (HMAC-SHA256) | Yes (HMAC-SHA256) | Yes (HMAC-SHA256) | Yes (`X-Gitlab-Token`) |
| Verified Fast-Forward (`fast-forward-only`) | Yes | Yes | No | No |
| Speculative Batching & Speculative Trains | Yes | Yes | No | No |

> **Verified FF & Speculative Trains**: Gitea and Forgejo support `manually-merged` PR reconciliation and `fast-forward-only` verification required for speculative batches and trains. GitHub and GitLab adapters declare `SupportsVerifiedFF: false` and operate safely in serial merge mode (`merge`, `squash`, or `rebase`).

## Webhook Headers & Verification

All four providers deliver to the same endpoint (`POST /webhook`). MergeRail auto-detects the provider from inbound headers:

| Provider | Event Header | Delivery ID Header | Verification Header | Algorithm |
| :--- | :--- | :--- | :--- | :--- |
| **Gitea** | `X-Gitea-Event` | `X-Gitea-Delivery` | `X-Gitea-Signature` | HMAC-SHA256 hex digest |
| **Forgejo** | `X-Forgejo-Event` | `X-Forgejo-Delivery` | `X-Forgejo-Signature` | HMAC-SHA256 hex digest |
| **GitHub** | `X-GitHub-Event` | `X-GitHub-Delivery` | `X-Hub-Signature-256` | HMAC-SHA256 (`sha256=<hex>`) |
| **GitLab** | `X-Gitlab-Event` | `X-Gitlab-Event-UUID` | `X-Gitlab-Token` | Constant-time shared secret compare |

Configure `MERGERAIL_WEBHOOK_SECRET` with the same secret configured in your Forge webhook settings.

---

## 1. Gitea & Forgejo Setup

### Create a Dedicated Bot Account & PAT

Using a dedicated account prevents Gitea's built-in `GITEA_TOKEN` recursion guard from suppressing CI runs after branch updates, and keeps audit trails clean:

```bash
docker exec -u git gitea gitea admin user create \
  --username merge-queue-bot \
  --fullname "Merge Queue Bot" \
  --email merge-queue-bot@noreply.localhost \
  --user-type Bot

docker exec -u git gitea gitea admin user generate-access-token \
  --username merge-queue-bot \
  --token-name merge-queue \
  --scopes "write:repository,write:issue,read:organization,read:user" \
  --raw
```

> **Permissions**: In Gitea 28.x, `--user-type Bot` accounts are passwordless and cannot be site administrators. Grant `merge-queue-bot` **Admin** collaborator access on participating repositories (required by Gitea's `GET /branch_protections` API so `required_checks_mode: branch_protection` can read required status contexts). Combined with `block_admin_merge_override: true` and excluding the bot from `bypass_allowlist_usernames` on Branch Protection, the bot can read protection rules, update branches, and merge PRs cleanly without ever bypassing checks.

### Allow Internal Docker Webhook Delivery

By default Gitea restricts outbound webhooks to public external hosts and checks **both** the hostname and resolved private IP. When running `mergerail` as a Docker sidecar on the Gitea network, add the container name and Docker bridge subnet (or `private`) to `app.ini` and restart Gitea:

```ini
[webhook]
ALLOWED_HOST_LIST = external,mergerail,172.21.0.0/16
```

### Configure a Global System Webhook

In Gitea Admin Panel → **System Webhooks** (`/admin/hooks` — when creating via REST API pass `?type=system` and `"is_system_webhook": "true"` in `config` so Gitea does not create a Default Webhook), create one webhook:
- **Target URL**: `http://mergerail:8090/webhook`
- **HTTP Method**: `POST`, **Content Type**: `application/json`
- **Secret**: matches `MERGERAIL_WEBHOOK_SECRET`
- **Events**: `pull_request`, `pull_request_label`, `pull_request_sync`, `issue_comment`, `push`, `status`, `workflow_run`

### Speculative Batching Prerequisites (Gitea / Forgejo)

To enable **Batch Mode** (`batch_enabled: true`) on a repository:
1. Ensure branch protection on the target branch has `required_approvals: 0` (ephemeral `mq-batch-<id>` PRs cannot self-approve; repositories with `required_approvals > 0` safely degrade to serial mode).
2. Enable three repository merge settings in Gitea (or click **Enable Batch Prerequisites** on the `/repos` page, which calls `PATCH /api/v1/repos/{owner}/{repo}` automatically):
   - `allow_fast_forward_only_merge: true`
   - `allow_manual_merge: true`
   - `autodetect_manual_merge: true`
3. Verify the bot PAT includes `write:repository` (for pushing/deleting `mq-batch-<id>` branches over HTTP with `GIT_CONFIG_COUNT` auth) and `write:issue` (for creating/closing batch PRs and `mq:batch` labels).

### Verified Fast-Forward Pilot (Gitea / Forgejo)

On Gitea, set the repository queue policy to `merge_method: fast-forward-only` and `batch_enabled: false` for a serial pilot. Enable fast-forward-only in Gitea, configure named required checks produced by direct `pull_request` Actions jobs, and enable `block_admin_merge_override`. Make the queue bot the only ordinary writer to the target branch.

When the target lies on the original PR head's first-parent chain, the queue can reuse that head's CI. For other histories, it builds an ephemeral single-PR candidate on the target (requiring `autodetect_manual_merge: true` and compatible branch protection). If a merge response is interrupted, keep the queue fenced and wait for MergeRail to reconcile the recorded PR, target branch, and candidate SHA against Gitea before authorizing another write.

---

## 2. GitHub & GitHub Enterprise Server Setup

### Environment Variables

```bash
MERGERAIL_FORGE_TYPE=github
MERGERAIL_FORGE_URL=https://api.github.com          # or https://ghe.example.com/api/v3
MERGERAIL_FORGE_PUBLIC_URL=https://github.com       # or https://ghe.example.com
MERGERAIL_FORGE_TOKEN=ghp_...                       # or fine-grained PAT
MERGERAIL_WEBHOOK_SECRET=<strong-random-secret>
```

### Token Scopes

- **Classic PAT**: `repo`, `workflow`, `read:org` (and `admin:repo_hook` only if automating webhooks externally).
- **Fine-grained PAT** (recommended):
  - **Repository permissions**: Contents (`Read and write`), Pull requests (`Read and write`), Issues (`Read and write`), Checks (`Read-only`), Commit statuses (`Read-only`), Actions (`Read and write`), Administration (`Read-only`, required to read branch protection rules).

### Webhook Configuration

In Repository or Organization **Settings → Webhooks → Add webhook**:
- **Payload URL**: `https://<your-mergerail-domain>/webhook`
- **Content type**: `application/json`
- **Secret**: matches `MERGERAIL_WEBHOOK_SECRET` (verified via `X-Hub-Signature-256`)
- **Events**: `Pull requests`, `Issue comments`, `Pull request reviews`, `Check runs`, `Workflow runs`, `Statuses`, `Pushes`

---

## 3. GitLab Setup (GitLab.com & Self-Managed)

### Environment Variables

```bash
MERGERAIL_FORGE_TYPE=gitlab
MERGERAIL_FORGE_URL=https://gitlab.com              # or https://gitlab.example.com
MERGERAIL_FORGE_PUBLIC_URL=https://gitlab.com
MERGERAIL_FORGE_TOKEN=glpat-...
MERGERAIL_WEBHOOK_SECRET=<strong-random-secret>
```

### Token Scopes & Role

Create a Project/Group Access Token or dedicated bot user PAT with:
- **Scopes**: `api`, `read_repository`, `write_repository`
- **Project role**: **Maintainer** (required to read protected branches/approval rules and merge into protected target branches).

### Webhook Configuration

In Project or Group **Settings → Webhooks**:
- **URL**: `https://<your-mergerail-domain>/webhook`
- **Secret token**: matches `MERGERAIL_WEBHOOK_SECRET` (verified in constant time via `X-Gitlab-Token`)
- **Trigger events**: `Merge request events`, `Comments` (Note Hook), `Pipeline events`, `Push events`

---

## 4. Recommended Branch Protection & Dry-Run Verification

On each participating repository's default branch:
- Enable required status checks and select your required CI context(s).
- Enable **Block merge on outdated branch** / **Require branches to be up to date before merging**.
- Enable **Block admin merge override** / **Do not allow bypassing the above settings**.
- Configure CI concurrency cancellation on PR/MR pipelines so stale commits release runner slots immediately.

### Verify the First Repository in Dry-Run

1. On **Repositories**, link the repository with **Start in Dry-Run mode** enabled and open **Setup check**.
2. Confirm that MergeRail can read the repository, its default branch protection rule, and its required checks.
3. Open a non-draft test PR/MR up to date with the default branch, enroll it according to policy, and let CI run.
4. Confirm in your Forge webhook delivery log that MergeRail returned `2xx`, then refresh **Setup check** to confirm the recorded delivery and rehearsal receipt.
5. In **Policies → Repository Overrides**, set `dry_run` to `false` and save once delivery and rehearsal checks pass.

## 5. Optional OAuth2 Sign-In

To sign into the Merge Queue console with your Forge account (Dual-Token + PKCE + R1 RBAC), register a confidential OAuth2 app pointing to `https://<your-mq-domain>/api/v1/auth/oauth/forge/callback`. See [docs/security-and-auth.md](./security-and-auth.md) for full configuration and reverse-proxy templates.
