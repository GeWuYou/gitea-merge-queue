# One-Click Self-Update Architecture & Security Guide

`mergerail` supports release discovery out of the box and optional one-click updates from the top-left version badge in the web console.

## Security Model

1. **Zero Docker privileges in the main container**: `mergerail` runs on `alpine:3.25` as unprivileged `nonroot` (`65532:65532`) and **never** mounts `/var/run/docker.sock`.
2. **Checksum-verified immutable release manifest**: Every automated release attaches `release-manifest.json` and `release-manifest.json.sha256` to GitHub Releases. The server verifies the SHA-256 checksum manifest (`release-manifest.json.sha256`), tag/version consistency, and exact OCI `sha256:` image digest over HTTPS before allowing an update (checksum manifest verification rather than detached cryptographic signing).
3. **Minimal-privilege optional Sidecar (`mergerail-updater`)**:
   - ~10 MB distroless Go binary with no shell and no arbitrary command API.
   - Listens strictly on the internal Docker network (never mapped to host ports).
   - Verifies both `Authorization: Bearer` and `X-MergeRail-Signature` (HMAC-SHA256) using a shared secret `MERGERAIL_UPDATE_EXECUTOR_TOKEN`.
   - Hard-locks the target container (`MERGERAIL_UPDATER_TARGET_CONTAINER`) and allowed image prefix (`MERGERAIL_UPDATER_ALLOWED_IMAGE`) + `@sha256:` digest.
   - Automatically negotiates the host Docker Engine API version via `GET /version` (compatible with Docker 24 through Docker 29+).
4. **Pre-update backup & automatic rollback**:
   - Before invoking the executor, the main server creates a WAL-consistent SQLite snapshot (`mergerail-pre-*.db`) via `VACUUM INTO` under `/data/backups/` (keeping the 5 most recent pre-update snapshots, isolated from manual `mergerail-backup-*.db` snapshots).
   - The updater clones the running container's exact mounts, env, ports, labels, and network aliases, renames the old container to `*-rollback-<ts>`, starts the new container, and polls `/api/v1/health` for the target version (up to 45 s).
   - If health verification fails, the updater immediately deletes the failed container, restores the rollback container's original name, restarts it, and records `rolled_back` in `/data/update/status.json`.
5. **Scoped post-update artifact cleanup**:
   - Enabled by default (`MERGERAIL_UPDATE_CLEANUP_ENABLED=true` on the server and `MERGERAIL_UPDATER_CLEANUP_DEFAULT=true` on the sidecar). Admins can toggle the default dynamically under **System Settings -> Updates & Notifications** or override it per update inside the **Update** dialog.
   - After the new container passes health verification, the updater removes the staged rollback container, any stopped orphan `<target>-rollback-<ts>` containers, and unused previous images matching `MERGERAIL_UPDATER_ALLOWED_IMAGE`.
   - Cleanup is strictly scoped and best-effort (bounded to 30 s): it never deletes the newly running image, never deletes images shared with foreign tags by ID, never touches unrelated host containers/images, skips in-use (`409`) images gracefully, and never fails or rolls back a healthy upgrade.
   - When disabled, the previous rollback container and image are retained for manual offline rollback and reported as skipped in `cleanup_summary`.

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
   > **Updating the sidecar itself**: One-click self-update replaces only the `mergerail` target container. To pick up newer `mergerail-updater` sidecar releases (such as post-update cleanup support), run `docker compose --profile self-update pull && docker compose --profile self-update up -d` on the host.
3. Optional cleanup defaults:
   - `MERGERAIL_UPDATE_CLEANUP_ENABLED=true` (server `.env`, seeds the initial System Settings toggle)
   - `MERGERAIL_UPDATER_CLEANUP_DEFAULT=true` (sidecar fallback if an apply payload omits `cleanup_old_artifacts`)

## Custom Webhook Mode

If you manage deployments with Portainer, ArgoCD, or a custom host script, set:
- `MERGERAIL_UPDATE_EXECUTOR_MODE=webhook`
- `MERGERAIL_UPDATE_EXECUTOR_URL=https://your-cd.internal/hooks/mergeraild-update`
- `MERGERAIL_UPDATE_EXECUTOR_TOKEN=<shared-hmac-secret>`

The server POSTs an HMAC-SHA256-signed JSON payload `{ operation_id, from_version, target_version, target_tag, image_ref, image_digest, backup_path, cleanup_old_artifacts }`.

## CLI Installation & Verified Self-Update (`mergerail`)

The standalone `mergerail` CLI & stdio MCP server is distributed as a static zero-dependency binary across `linux/amd64`, `linux/arm64`, `darwin/amd64`, `darwin/arm64`, and `windows/amd64`:

### Native One-Line Install
- **Linux / macOS / WSL2**:
  ```sh
  curl -fsSL https://raw.githubusercontent.com/GeWuYou/mergerail/main/scripts/install-cli.sh | sh
  ```
- **Windows (PowerShell)**:
  ```powershell
  irm https://raw.githubusercontent.com/GeWuYou/mergerail/main/scripts/install-cli.ps1 | iex
  ```
- **From local source checkout**:
  ```sh
  just install-cli
  ```

### Built-In Self-Update (`mergerail update`)
Once installed, upgrade or roll back in place with mandatory `SHA256SUMS.txt` (+ optional `release-manifest.json`) verification, pre-swap binary self-check, and atomic replacement:

```sh
mergerail update                     # Update to latest stable release (aliases: upgrade, self-update)
mergerail update --check [--json]    # Check without downloading or replacing
mergerail update --version v0.10.0   # Pin or roll back to a specific tag
mergerail update --channel beta      # Opt into prerelease tags
mergerail update --force             # Reinstall or replace a local dev build
```

- **Shell Completion**: `mergerail completion <bash|zsh|fish|powershell>` generates zero-dependency completion scripts.
- **Background Update Notice**: Interactive TTY commands check once every 24 hours (cached in `~/.config/mergerail/update-check.json`) and print a quiet notice to `stderr` when a newer release exists. It is automatically skipped for `mcp`, `--json`, CI, non-TTY `stderr`, and `dev` builds, and can be disabled anytime via `MERGERAIL_NO_UPDATE_NOTIFIER=1`.
