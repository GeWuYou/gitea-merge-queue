# Forge Setup Guide (Gitea & Forgejo)

MergeRail natively supports **Gitea** (`MERGERAIL_FORGE_TYPE=gitea`, default) and **Forgejo** (`MERGERAIL_FORGE_TYPE=forgejo`). Both `X-Forgejo-*` and `X-Gitea-*` webhook headers are verified automatically, and in-repo configuration is probed in order: `.mergerail.toml` → `.forgejo/merge-queue.toml` → `.gitea/merge-queue.toml`.

## 1. Create a Dedicated Bot Account & PAT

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

## 2. Allow Internal Docker Webhook Delivery

By default Gitea restricts outbound webhooks to public external hosts and checks **both** the hostname and resolved private IP. When running `mergerail` as a Docker sidecar on the Gitea network, add the container name and Docker bridge subnet (or `private`) to `app.ini` and restart Gitea:

```ini
[webhook]
ALLOWED_HOST_LIST = external,mergerail,172.21.0.0/16
```

## 3. Configure a Global System Webhook

In Gitea Admin Panel → **System Webhooks** (`/admin/hooks` — when creating via REST API pass `?type=system` and `"is_system_webhook": "true"` in `config` so Gitea does not create a Default Webhook), create one Gitea webhook:
- **Target URL**: `http://mergerail:8090/webhook`
- **HTTP Method**: `POST`, **Content Type**: `application/json`
- **Secret**: matches `MERGERAIL_WEBHOOK_SECRET`
- **Events**: `pull_request`, `pull_request_label`, `pull_request_sync`, `push`, `status`, `workflow_run`

## 4. Recommended Branch Protection

On each participating repository's `main` branch:
- Enable status checks (`enable_status_check: true`) and select your required CI context(s).
- Enable **Block merge on outdated branch** (`block_on_outdated_branch: true`).
- Enable **Block admin merge override** (`block_admin_merge_override: true`).
- Add `concurrency: cancel-in-progress: true` on `pull_request` workflows so stale PR commits release runner slots immediately.

## 5. Speculative Batching Prerequisites

To enable **Batch Mode** (`batch_enabled: true`) on a repository:
1. Ensure branch protection on the target branch has `required_approvals: 0` (ephemeral `mq-batch-<id>` PRs cannot self-approve; repositories with `required_approvals > 0` safely degrade to serial mode).
2. Enable three repository merge settings in Gitea (or click **Enable Batch Prerequisites** on the `/repos` page, which calls `PATCH /api/v1/repos/{owner}/{repo}` automatically):
   - `allow_fast_forward_only_merge: true`
   - `allow_manual_merge: true`
   - `autodetect_manual_merge: true`
3. Verify the bot PAT includes `write:repository` (for pushing/deleting `mq-batch-<id>` branches over HTTP with `GIT_CONFIG_COUNT` auth) and `write:issue` (for creating/closing batch PRs and `mq:batch` labels).

## 6. Optional Gitea OAuth2 Sign-In

To sign into the Merge Queue console with your Gitea account (Dual-Token + PKCE + R1 RBAC), register a confidential OAuth2 app in Gitea pointing to `https://<your-mq-domain>/api/v1/auth/oauth/forge/callback`. See [docs/security-and-auth.md](docs/security-and-auth.md) for full configuration and Nginx reverse-proxy templates.
