# Gitea Setup Guide

## 1. Create a Dedicated Bot Account & PAT

Using a dedicated account prevents Gitea's built-in `GITEA_TOKEN` recursion guard from suppressing CI runs after branch updates, and keeps audit trails clean:

```bash
docker exec -u git gitea gitea admin user create \
  --username merge-queue-bot \
  --fullname "Merge Queue Bot" \
  --email merge-queue-bot@noreply.localhost \
  --user-type Bot \
  --random-password \
  --must-change-password=false

docker exec -u git gitea gitea admin user generate-access-token \
  --username merge-queue-bot \
  --token-name merge-queue \
  --scopes "write:repository,write:issue,read:organization,read:user" \
  --raw
```

> **Permissions**: For multi-tenant teams, add `merge-queue-bot` as a Write collaborator or Org Team member on participating repositories. For solo self-hosted instances where zero-click onboarding of future repositories is preferred, you may grant `--admin` while enabling `block_admin_merge_override: true` on Branch Protection rules so branch checks can never be bypassed.

## 2. Allow Internal Docker Webhook Delivery

By default Gitea restricts outbound webhooks to public external hosts. When running `gitea-merge-queue` as a Docker sidecar on the Gitea network, add to `app.ini` and restart Gitea:

```ini
[webhook]
ALLOWED_HOST_LIST = gitea-merge-queue
```

## 3. Configure a Global System Webhook

In Gitea Admin Panel → **System Webhooks** (`/admin/hooks`), create one Gitea webhook:
- **Target URL**: `http://gitea-merge-queue:8090/webhook`
- **HTTP Method**: `POST`, **Content Type**: `application/json`
- **Secret**: matches `MQ_WEBHOOK_SECRET`
- **Events**: `pull_request`, `pull_request_label`, `pull_request_sync`, `push`, `status`, `workflow_run`

## 4. Recommended Branch Protection

On each participating repository's `main` branch:
- Enable status checks (`enable_status_check: true`) and select your required CI context(s).
- Enable **Block merge on outdated branch** (`block_on_outdated_branch: true`).
- Enable **Block admin merge override** (`block_admin_merge_override: true`).
- Add `concurrency: cancel-in-progress: true` on `pull_request` workflows so stale PR commits release runner slots immediately.
