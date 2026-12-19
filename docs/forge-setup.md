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

### Verify the first repository in dry-run

1. On **Repositories**, link the repository with **Start in Dry-Run mode** enabled.
   Open **Setup check** for the repository. You can also enter its full name to
   check a repository that is missing from the bot's list.
2. Confirm that MergeRail can read the repository, its default branch has a
   protection rule with named required checks, and the repository matches the
   intended Runner pool. If the rule cannot be read, verify the rule and the
   bot's permission to read branch protection in Forge.
3. Open a non-draft test PR that is up to date with the default branch. Enroll
   it using the repository's policy and let its CI run. If the repository uses
   label enrollment, apply its configured queue label.
4. In Forge, check the repository or system webhook delivery log for a delivery
   from that PR to MergeRail with a 2xx response. Refresh **Setup check** to see
   the last accepted delivery recorded for this repository and the rehearsal
   record with its PR number, commit, time, and audit link. Receipts older than
   24 hours are shown as past receipts. If the receipt is absent or old, trigger
   another delivery and check it in Forge. Use the Forge delivery log to confirm
   the current hook and test PR before enabling live merges. Queue observations
   can come from reconciliation, so confirm delivery separately.
5. After confirming delivery and the rehearsal, go to **Policies → Repository
   Overrides**, edit this repository, set `dry_run` to `false`, and save. Live
   candidates still need their own merge verification.

The repository list shows when its snapshot was loaded. Use **Refresh** to
request current settings while the page is open. Repository changes made from
the list also refresh it after they succeed.

## 5. Speculative Batching Prerequisites

To enable **Batch Mode** (`batch_enabled: true`) on a repository:
1. Ensure branch protection on the target branch has `required_approvals: 0` (ephemeral `mq-batch-<id>` PRs cannot self-approve; repositories with `required_approvals > 0` safely degrade to serial mode).
2. Enable three repository merge settings in Gitea (or click **Enable Batch Prerequisites** on the `/repos` page, which calls `PATCH /api/v1/repos/{owner}/{repo}` automatically):
   - `allow_fast_forward_only_merge: true`
   - `allow_manual_merge: true`
   - `autodetect_manual_merge: true`
3. Verify the bot PAT includes `write:repository` (for pushing/deleting `mq-batch-<id>` branches over HTTP with `GIT_CONFIG_COUNT` auth) and `write:issue` (for creating/closing batch PRs and `mq:batch` labels).

## 6. Verified Fast-Forward Pilot

On Gitea, set the repository queue policy to `merge_method: fast-forward-only` and
`batch_enabled: false` for a serial pilot. Enable fast-forward-only in Gitea.
Configure named required checks produced by direct `pull_request` Actions jobs
and enable `block_admin_merge_override`. A green commit status must link to a
successful job on the expected PR, workflow run, and commit. Protect ownership
of the required workflow with branch rules or trusted review.

Make the queue bot the only ordinary writer to the target branch. Gitea
validates `head_commit_id` and fast-forward ancestry, while the queue checks the
base immediately before requesting the write. Fence the queue and reconcile an
in-flight merge before authorizing an emergency writer.

When the target lies on the original PR head's first-parent chain, the queue can
reuse that head's CI. For other histories, it builds an ephemeral single-PR
candidate on the target. The fallback requires automatic detection of manually
merged PRs and compatible branch protection, as described in the batching setup.
The queue leaves the original source branch in place and waits for Gitea to
recognize the original PR after landing the candidate. Missing protection or CI
evidence leaves the merge blocked.

The queue closes an invalidated candidate PR and cancels its matching Actions
runs. It briefly retries the run lookup to allow delayed Gitea enqueueing or
temporary API errors. Follow up in Gitea if the service restarts mid-cleanup, the
API stays unavailable, or a run has aged out of the recent run listing.

If a merge response is interrupted, wait for MergeRail to reconcile the
original PR or temporary candidate against Gitea. Inspect the recorded PR,
target branch, and candidate SHA if the queue stays in `MERGING`. A changed
head, target, or policy can require operator investigation. Keep the queue
fenced during that investigation and restore connectivity and the original
policy for readback. Escalate a persistent mismatch with the PR and branch
evidence before authorizing another write.

## 7. Optional Gitea OAuth2 Sign-In

To sign into the Merge Queue console with your Gitea account (Dual-Token + PKCE + R1 RBAC), register a confidential OAuth2 app in Gitea pointing to `https://<your-mq-domain>/api/v1/auth/oauth/forge/callback`. See [docs/security-and-auth.md](docs/security-and-auth.md) for full configuration and Nginx reverse-proxy templates.
