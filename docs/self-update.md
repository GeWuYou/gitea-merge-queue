# One-Click Self-Update Architecture & Security Guide

`mergerail` supports release discovery out of the box and optional one-click updates from the top-left version badge in the web console.

## Security Model

1. **Zero Docker privileges in the main container**: `mergerail` runs on `gcr.io/distroless/static-debian12:nonroot` and **never** mounts `/var/run/docker.sock`.
2. **Signed immutable release authority**: Every automated release attaches `release-manifest.json` and `release-manifest.json.sha256` to GitHub Releases. The server verifies the SHA-256 checksum, tag consistency, and exact OCI `sha256:` image digest before allowing an update.
3. **Minimal-privilege optional Sidecar (`mergerail-updater`)**:
   - ~10 MB distroless Go binary with no shell and no arbitrary command API.
   - Listens strictly on the internal Docker network (never mapped to host ports).
   - Verifies both `Authorization: Bearer` and `X-MergeRail-Signature` (HMAC-SHA256) using a shared secret `MERGERAIL_UPDATE_EXECUTOR_TOKEN`.
   - Hard-locks the target container (`MERGERAIL_UPDATER_TARGET_CONTAINER`) and allowed image prefix (`MERGERAIL_UPDATER_ALLOWED_IMAGE`) + `@sha256:` digest.
   - Automatically negotiates the host Docker Engine API version via `GET /version` (compatible with Docker 24 through Docker 29+).
4. **Pre-update backup & automatic rollback**:
   - Before invoking the executor, the main server creates a WAL-consistent SQLite snapshot via `VACUUM INTO` under `/data/backups/` (keeping the 5 most recent snapshots).
   - The updater clones the running container's exact mounts, env, ports, labels, and network aliases, renames the old container to `*-rollback-<ts>`, starts the new container, and polls `/api/v1/health` for the target version (up to 45 s).
   - If health verification fails, the updater immediately deletes the failed container, restores the rollback container's original name, restarts it, and records `rolled_back` in `/data/update/status.json`.

## Enabling One-Click Updates (Docker Compose)

1. Add two lines to your `0600` `.env` file:
   ```bash
   MERGERAIL_UPDATE_EXECUTOR_URL=http://mergerail-updater:8091/apply
   MERGERAIL_UPDATE_EXECUTOR_TOKEN=$(openssl rand -hex 32)
   ```
2. Start with the `self-update` profile:
   ```bash
   docker compose --profile self-update pull
   docker compose --profile self-update up -d
   ```

## Custom Webhook Mode

If you manage deployments with Portainer, ArgoCD, or a custom host script, set:
- `MERGERAIL_UPDATE_EXECUTOR_MODE=webhook`
- `MERGERAIL_UPDATE_EXECUTOR_URL=https://your-cd.internal/hooks/mergeraild-update`
- `MERGERAIL_UPDATE_EXECUTOR_TOKEN=<shared-hmac-secret>`

The server POSTs an HMAC-SHA256-signed JSON payload `{ operation_id, from_version, target_version, target_tag, image_ref, image_digest, backup_path }`.
